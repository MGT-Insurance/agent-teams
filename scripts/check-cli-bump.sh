#!/usr/bin/env sh
# PR guard: fails when CLI source changed against <base-ref> but
# plugins/agent-teams/bin/ateam.version did not. Releases are keyed by
# version and immutable, so an unbumped CLI change never ships.
# Usage: check-cli-bump.sh <base-ref>   (run inside the repo; needs history
# back to the merge-base). Watched paths are what compiles into ateam:
# cmd/, internal/ (incl. internal/verbs/embedded + codex_agents), go.mod,
# go.sum, and plugins/agent-teams/templates (go:embed'd global-prime.md,
# imported by internal/verbs). *_test.go files are excluded. The new version
# must be strictly greater (numeric X.Y.Z) than the base. promptsrc/ is not listed: it only reaches the binary through the
# generated internal/verbs/codex_agents, which internal/ already covers.
set -eu

# version_gt <a> <b> -> 0 iff a is a strictly greater numeric X.Y.Z than b.
version_gt() {
    [ -n "$1" ] && [ -n "$2" ] || return 1
    _a="$1"
    _b="$2"
    while [ -n "$_a" ] || [ -n "$_b" ]; do
        _x="${_a%%.*}"
        _y="${_b%%.*}"
        case "$_a" in *.*) _a="${_a#*.}" ;; *) _a="" ;; esac
        case "$_b" in *.*) _b="${_b#*.}" ;; *) _b="" ;; esac
        : "${_x:=0}" "${_y:=0}"
        case "$_x$_y" in *[!0-9]*) return 1 ;; esac
        [ "$_x" -gt "$_y" ] && return 0
        [ "$_x" -lt "$_y" ] && return 1
    done
    return 1
}

BASE_REF="${1:?usage: check-cli-bump.sh <base-ref>}"
VERSION_FILE="plugins/agent-teams/bin/ateam.version"

base="$(git merge-base "$BASE_REF" HEAD)"
changed="$(git diff --name-only "$base" HEAD -- cmd internal go.mod go.sum plugins/agent-teams/templates ':(exclude)*_test.go')"
[ -n "$changed" ] || { echo "no CLI source changes since $BASE_REF; nothing to bump"; exit 0; }

old="$(git show "$base:$VERSION_FILE" 2>/dev/null || true)"
new="$(git show "HEAD:$VERSION_FILE" 2>/dev/null || true)"
if [ "$old" = "$new" ]; then
    echo "CLI changed: bump the version per docs/plugin-versioning.md" >&2
    echo "$VERSION_FILE is still '$new'; changed CLI paths:" >&2
    echo "$changed" | sed 's/^/  /' >&2
    exit 1
fi
if ! version_gt "$new" "$old"; then
    echo "CLI changed: bump the version per docs/plugin-versioning.md" >&2
    echo "$VERSION_FILE must increase strictly: '$old' -> '$new' is not an increase" >&2
    exit 1
fi
echo "CLI changed and version bumped: '$old' -> '$new'"
