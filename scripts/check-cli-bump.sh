#!/usr/bin/env sh
# PR guard: fails when CLI source changed against <base-ref> but
# plugins/agent-teams/bin/ateam.version did not. Releases are keyed by
# version and immutable, so an unbumped CLI change never ships.
# Usage: check-cli-bump.sh <base-ref>   (run inside the repo; needs history
# back to the merge-base). Watched paths are what compiles into ateam:
# cmd/, internal/ (incl. internal/verbs/embedded + codex_agents), go.mod,
# go.sum. promptsrc/ is not listed: it only reaches the binary through the
# generated internal/verbs/codex_agents, which internal/ already covers.
set -eu

BASE_REF="${1:?usage: check-cli-bump.sh <base-ref>}"
VERSION_FILE="plugins/agent-teams/bin/ateam.version"

base="$(git merge-base "$BASE_REF" HEAD)"
changed="$(git diff --name-only "$base" HEAD -- cmd internal go.mod go.sum)"
[ -n "$changed" ] || { echo "no CLI source changes since $BASE_REF; nothing to bump"; exit 0; }

old="$(git show "$base:$VERSION_FILE" 2>/dev/null || true)"
new="$(git show "HEAD:$VERSION_FILE" 2>/dev/null || true)"
if [ "$old" = "$new" ]; then
    echo "CLI changed: bump the version per docs/plugin-versioning.md" >&2
    echo "$VERSION_FILE is still '$new'; changed CLI paths:" >&2
    echo "$changed" | sed 's/^/  /' >&2
    exit 1
fi
echo "CLI changed and version bumped: '$old' -> '$new'"
