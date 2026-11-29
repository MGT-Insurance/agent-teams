#!/usr/bin/env sh
# Lockstep check for the release-binary contract (docs/release-binaries.md,
# item 10). Exits non-zero, naming the offending file, unless:
#   - both ateam.version files are identical,
#   - they equal the Claude plugin.json version and the marketplace
#     metadata.version,
#   - both wrappers are identical.
# Run from anywhere; ROOT may be overridden to check a scratch copy.
set -eu

ROOT="${ROOT:-$(cd "$(dirname "$0")/.." && pwd)}"
CLAUDE_BIN="plugins/agent-teams/bin"
CODEX_BIN="plugins/agent-teams-codex/bin"
PLUGIN_JSON="plugins/agent-teams/.claude-plugin/plugin.json"
MARKETPLACE=".claude-plugin/marketplace.json"

fail=0
bad() { echo "check-release-version: $*" >&2; fail=1; }

json_version() {
    sed -n 's/^[[:space:]]*"version":[[:space:]]*"\([^"]*\)".*/\1/p' "$ROOT/$1" | head -n 1
}

claude_v="$(cat "$ROOT/$CLAUDE_BIN/ateam.version" 2>/dev/null || true)"
codex_v="$(cat "$ROOT/$CODEX_BIN/ateam.version" 2>/dev/null || true)"
plugin_v="$(json_version "$PLUGIN_JSON")"
market_v="$(json_version "$MARKETPLACE")"

[ -n "$claude_v" ] || bad "$CLAUDE_BIN/ateam.version is missing or empty"
[ -n "$plugin_v" ] || bad "$PLUGIN_JSON has no readable version"
[ -n "$market_v" ] || bad "$MARKETPLACE has no readable metadata version"

if [ "$claude_v" != "$codex_v" ]; then
    bad "$CODEX_BIN/ateam.version ('$codex_v') != $CLAUDE_BIN/ateam.version ('$claude_v')"
fi
if [ "$claude_v" != "$plugin_v" ]; then
    bad "$CLAUDE_BIN/ateam.version ('$claude_v') != $PLUGIN_JSON version ('$plugin_v')"
fi
if [ "$claude_v" != "$market_v" ]; then
    bad "$CLAUDE_BIN/ateam.version ('$claude_v') != $MARKETPLACE metadata.version ('$market_v')"
fi

# ateam.version must be exactly one line "<MAJOR>.<MINOR>.<PATCH>\n".
for f in "$CLAUDE_BIN/ateam.version" "$CODEX_BIN/ateam.version"; do
    v="$(cat "$ROOT/$f" 2>/dev/null || true)"
    if ! printf '%s\n' "$v" | cmp -s - "$ROOT/$f" 2>/dev/null \
        || ! printf '%s' "$v" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
        bad "$f is not exactly one line '<MAJOR>.<MINOR>.<PATCH>' with a trailing newline"
    fi
done

if ! cmp -s "$ROOT/$CLAUDE_BIN/ateam" "$ROOT/$CODEX_BIN/ateam"; then
    bad "$CODEX_BIN/ateam differs from $CLAUDE_BIN/ateam"
fi

[ "$fail" -eq 0 ] || exit 1
echo "release versions in lockstep: $claude_v"
