#!/usr/bin/env bash
# Offline tests for the bin/ateam wrapper's fetch/verify/fallback behavior
# (docs/release-binaries.md, item 8). Releases are faked as file:// dirs
# holding go-built binaries stamped via -ldflags -X main.version. The wrapper
# itself runs under /bin/sh and, where present, dash.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WRAPPER_SRC="${WRAPPER_SRC:-$ROOT/plugins/agent-teams/bin/ateam}"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
fail() { echo "FAIL $1"; exit 1; }

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in x86_64) ARCH=amd64 ;; aarch64|arm64) ARCH=arm64 ;; *) ARCH="$(uname -m)" ;; esac
NAME="ateam-$OS-$ARCH"
NEW=9.9.9
OLD=9.8.0

sha() { if command -v sha256sum >/dev/null; then sha256sum "$1" | awk '{print $1}'; else shasum -a 256 "$1" | awk '{print $1}'; fi; }
build() { # <version> <out>
  go build -C "$ROOT" -trimpath -buildvcs=false -ldflags "-X main.version=$1" -o "$2" ./cmd/ateam
}
build $NEW "$T/bin-new"
build $OLD "$T/bin-old"

# mkrel <dir>: publish v$NEW into <dir> with a correct SHA256SUMS.
mkrel() {
  mkdir -p "$1/v$NEW"
  cp "$T/bin-new" "$1/v$NEW/$NAME"
  printf '%s  %s\n' "$(sha "$T/bin-new")" "$NAME" > "$1/v$NEW/SHA256SUMS"
}
# mkplug <name>: a plugin bin dir with wrapper + ateam.version; echoes the dir.
mkplug() {
  d="$T/$1/plugins/agent-teams/bin"; mkdir -p "$d"
  cp "$WRAPPER_SRC" "$d/ateam"; chmod +x "$d/ateam"
  echo $NEW > "$d/ateam.version"
  echo "$d"
}

run_all() { # <shell>
  SH="$1"; echo "== wrapper under $SH"
  rm -rf "$T/c"; mkdir -p "$T/c"; cd "$T/c"
  REL="$T/c/rel"; mkrel "$REL"
  export ATEAM_RELEASE_URL="file://$REL"

  # 1. missing binary -> fetched, exec'd, prints V
  d=$(mkplug c1)
  out=$("$SH" "$d/ateam" --version 2>"$T/err") || fail "case1: exit non-zero: $(cat "$T/err")"
  [ "$out" = "$NEW" ] || fail "case1: got '$out' want $NEW"
  [ "$("$d/$NAME" --version)" = "$NEW" ] || fail "case1: target not installed"
  ls "$d" | grep -q '^\.ateam-fetch' && fail "case1: temp dir left behind"
  echo "ok 1 fetch missing"

  # 2. stale binary -> replaced
  d=$(mkplug c2); cp "$T/bin-old" "$d/$NAME"
  out=$("$SH" "$d/ateam" --version 2>/dev/null) || fail "case2: exit non-zero"
  [ "$out" = "$NEW" ] || fail "case2: got '$out' want $NEW (stale binary exec'd)"
  [ "$("$d/$NAME" --version)" = "$NEW" ] || fail "case2: stale binary not replaced"
  echo "ok 2 stale replaced"

  # 3. checksum mismatch -> non-zero, target untouched, error names checksum
  bad="$T/c/relbad"; mkrel "$bad"
  printf '%064d  %s\n' 0 "$NAME" > "$bad/v$NEW/SHA256SUMS"
  d=$(mkplug c3); cp "$T/bin-old" "$d/$NAME"
  rc=0; ATEAM_RELEASE_URL="file://$bad" "$SH" "$d/ateam" --version >"$T/o" 2>"$T/err" || rc=$?
  [ "$rc" -ne 0 ] || fail "case3: exit 0 on checksum mismatch"
  grep -qi checksum "$T/err" || fail "case3: error does not name checksum: $(cat "$T/err")"
  cmp -s "$d/$NAME" "$T/bin-old" || fail "case3: target modified"
  [ ! -s "$T/o" ] || fail "case3: stdout not empty: $(cat "$T/o")"
  d=$(mkplug c3b)
  ATEAM_RELEASE_URL="file://$bad" "$SH" "$d/ateam" --version >/dev/null 2>&1 && fail "case3b: exit 0"
  [ ! -e "$d/$NAME" ] || fail "case3b: bad binary installed"
  echo "ok 3 checksum mismatch"

  # 4. 404, no source checkout -> non-zero, names V and URL
  d=$(mkplug c4)
  rc=0; ATEAM_RELEASE_URL="file://$T/c/nowhere" "$SH" "$d/ateam" --version >"$T/o" 2>"$T/err" || rc=$?
  [ "$rc" -ne 0 ] || fail "case4: exit 0"
  grep -q "$NEW" "$T/err" && grep -q "file://$T/c/nowhere/v$NEW" "$T/err" \
    || fail "case4: error lacks version/URL: $(cat "$T/err")"
  [ ! -s "$T/o" ] || fail "case4: stdout not empty"
  echo "ok 4 404"

  # 5. no ateam.version -> legacy exec, no curl attempted
  d=$(mkplug c5); rm "$d/ateam.version"; cp "$T/bin-old" "$d/$NAME"
  mkdir -p "$T/c/stub"; printf '#!/bin/sh\ntouch "%s/curl-called"\nexit 1\n' "$T/c" > "$T/c/stub/curl"; chmod +x "$T/c/stub/curl"
  out=$(PATH="$T/c/stub:$PATH" "$SH" "$d/ateam" --version 2>/dev/null) || fail "case5: exit non-zero"
  [ "$out" = "$OLD" ] || fail "case5: got '$out' want legacy $OLD"
  [ ! -e "$T/c/curl-called" ] || fail "case5: curl was invoked"
  echo "ok 5 legacy"

  # 6. stdout of a fetching run == the binary's own stdout only
  d=$(mkplug c6)
  "$SH" "$d/ateam" --version >"$T/o" 2>/dev/null || fail "case6: exit non-zero"
  "$T/bin-new" --version > "$T/direct"
  cmp -s "$T/o" "$T/direct" || fail "case6: fetch-run stdout differs from binary's: $(cat "$T/o")"
  echo "ok 6 stdout clean (fetch)"

  # 7. two concurrent first runs both succeed
  d=$(mkplug c7)
  "$SH" "$d/ateam" --version >"$T/o1" 2>"$T/e1" & p1=$!
  "$SH" "$d/ateam" --version >"$T/o2" 2>"$T/e2" & p2=$!
  wait $p1 || fail "case7: run 1 failed: $(cat "$T/e1")"
  wait $p2 || fail "case7: run 2 failed: $(cat "$T/e2")"
  [ "$(cat "$T/o1")" = "$NEW" ] && [ "$(cat "$T/o2")" = "$NEW" ] || fail "case7: wrong output"
  echo "ok 7 concurrent"

  # 9. malformed SHA256SUMS -> fetch failure (fallback eligible), not "unsupported"
  mal="$T/c/relmal"; mkrel "$mal"; echo "<html>not a checksum file</html>" > "$mal/v$NEW/SHA256SUMS"
  d=$(mkplug c9)
  rc=0; ATEAM_RELEASE_URL="file://$mal" "$SH" "$d/ateam" --version >"$T/o" 2>"$T/err" || rc=$?
  [ "$rc" -ne 0 ] || fail "case9: exit 0"
  grep -q "SHA256SUMS malformed" "$T/err" || fail "case9: reason missing: $(cat "$T/err")"
  grep -q "unsupported platform" "$T/err" && fail "case9: reported unsupported platform"
  # valid file lacking this platform -> unsupported
  printf '%064d  %s\n' 1 ateam-plan9-mips > "$mal/v$NEW/SHA256SUMS"
  rc=0; ATEAM_RELEASE_URL="file://$mal" "$SH" "$d/ateam" --version >"$T/o" 2>"$T/err" || rc=$?
  grep -q "unsupported platform" "$T/err" || fail "case9b: expected unsupported: $(cat "$T/err")"
  echo "ok 9 malformed SHA256SUMS"

  # 10. real HTTP 404 and 500 reasons via a local server
  if command -v python3 >/dev/null; then
    mkdir -p "$T/c/www"; port=$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')
    python3 -m http.server "$port" --bind 127.0.0.1 --directory "$T/c/www" >/dev/null 2>&1 & srv=$!
    for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 19 20; do
      curl -s -o /dev/null "http://127.0.0.1:$port/" && break; sleep 0.25
    done
    d=$(mkplug c10)
    rc=0; ATEAM_RELEASE_URL="http://127.0.0.1:$port" "$SH" "$d/ateam" --version >"$T/o" 2>"$T/err" || rc=$?
    kill "$srv" 2>/dev/null || true; wait "$srv" 2>/dev/null || true
    [ "$rc" -ne 0 ] || fail "case10: exit 0"
    grep -q "HTTP 404" "$T/err" || fail "case10: reason lacks HTTP 404: $(cat "$T/err")"
    echo "ok 10 HTTP 404 reason"
  else
    echo "skip 10 (no python3)"
  fi

  # 8. source-checkout layout, go on PATH, release missing -> builds, prints V,
  #    stdout is only the binary's (build-binaries.sh chatter must not leak).
  command -v go >/dev/null || { echo "skip 8 (no go)"; return; }
  repo="$T/c/repo"; rm -rf "$repo"; mkdir -p "$repo"
  (cd "$ROOT" && git ls-files | grep -v '^dashboard/' | grep -v '^plugins/.*/bin/ateam-' \
    | while read -r f; do [ -e "$f" ] && echo "$f"; done | tar -cf - -T -) | tar -xf - -C "$repo"
  echo $NEW > "$repo/plugins/agent-teams/bin/ateam.version"
  echo $NEW > "$repo/plugins/agent-teams-codex/bin/ateam.version"
  cp "$WRAPPER_SRC" "$repo/plugins/agent-teams/bin/ateam"
  rm -f "$repo"/plugins/*/bin/ateam-*
  rc=0; ATEAM_RELEASE_URL="file://$T/c/nowhere" "$SH" "$repo/plugins/agent-teams/bin/ateam" --version >"$T/o" 2>"$T/err" || rc=$?
  [ "$rc" -eq 0 ] || fail "case8: exit $rc: $(cat "$T/err")"
  [ "$(cat "$T/o")" = "$NEW" ] || fail "case8: stdout not exactly the binary's: '$(cat "$T/o")'"
  [ "$("$repo/plugins/agent-teams/bin/$NAME" --version)" = "$NEW" ] || fail "case8: scratch binary not built"
  echo "ok 8 source fallback"
}

run_all /bin/sh
if command -v dash >/dev/null 2>&1; then run_all "$(command -v dash)"; fi
echo PASS
