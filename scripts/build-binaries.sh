#!/usr/bin/env sh
# Build ateam for all four supported platforms, publish the same artifacts to
# both runtime plugins, and verify that their complete bin directories agree.
# Idempotent: safe to re-run after editing cmd/ateam.
#
# LOCAL-DEV TOOL. The outputs (plugins/*/bin/ateam-*) are gitignored and never
# committed; the release workflow (.github/workflows/release.yml) is the only
# publisher of binaries. The plugin wrapper also invokes this as its
# source-checkout fallback.
#
# Usage: build-binaries.sh [<os>/<arch> ...]
# With no args builds all four platforms; with args builds only those.
# The version stamp comes from bin/ateam.version (see docs/release-binaries.md).
set -eu

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
CLAUDE_OUT="$REPO_ROOT/plugins/agent-teams/bin"
CODEX_OUT="$REPO_ROOT/plugins/agent-teams-codex/bin"
VERSION="$(tr -d '[:space:]' < "$CLAUDE_OUT/ateam.version" 2>/dev/null || true)"
[ -n "$VERSION" ] || { echo "cannot read $CLAUDE_OUT/ateam.version" >&2; exit 1; }
mkdir -p "$CLAUDE_OUT" "$CODEX_OUT"

build() {
    os="$1"
    arch="$2"
    name="ateam-${os}-${arch}"
    dest="$CLAUDE_OUT/$name"
    printf 'building %s ...\n' "$name"
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
        go build -C "$REPO_ROOT" -trimpath -buildvcs=false -ldflags="-buildid= -X main.version=$VERSION" \
        -o "$dest" ./cmd/ateam
    chmod +x "$dest"
    cp -f "$dest" "$CODEX_OUT/$name"
    chmod +x "$CODEX_OUT/$name"
}

if [ "$#" -eq 0 ]; then
    set -- darwin/arm64 darwin/amd64 linux/amd64 linux/arm64
fi
TARGETS=""
for t in "$@"; do
    case "$t" in
        darwin/arm64|darwin/amd64|linux/amd64|linux/arm64) ;;
        *) echo "unsupported target: $t (want darwin or linux / arm64 or amd64)" >&2; exit 2 ;;
    esac
    build "${t%/*}" "${t#*/}"
    TARGETS="$TARGETS ateam-${t%/*}-${t#*/}"
done

cp -f "$CLAUDE_OUT/ateam" "$CODEX_OUT/ateam"
chmod +x "$CODEX_OUT/ateam"

for name in ateam ateam.version $TARGETS; do
    cmp "$CLAUDE_OUT/$name" "$CODEX_OUT/$name"
done

printf 'done — identical artifacts in:\n  %s\n  %s\n' "$CLAUDE_OUT" "$CODEX_OUT"
ls -la "$CLAUDE_OUT"/ateam-* "$CLAUDE_OUT/ateam.version"
