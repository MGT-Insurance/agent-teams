#!/bin/sh
set -eu

target="${PLUGIN_ROOT:?PLUGIN_ROOT is required}/bin/ateam"
link_dir="${HOME:?HOME is required}/.local/bin"
link="$link_dir/ateam"

# resolve_chain <symlink> -> sets RESOLVED (final path of the chain, dirname
# canonicalized) and CYCLIC=1 when the hop cap is hit. Hand-rolled: readlink -f
# is not portable to older macOS.
resolve_chain() {
    _src="$1"
    _hops=0
    CYCLIC=""
    while [ -h "$_src" ]; do
        _hops=$((_hops + 1))
        if [ "$_hops" -gt 40 ]; then
            CYCLIC=1
            break
        fi
        _t="$(readlink "$_src")"
        case "$_t" in
            /*) _src="$_t" ;;
            *) _src="$(dirname "$_src")/$_t" ;;
        esac
    done
    if _canon="$(cd "$(dirname "$_src")" 2>/dev/null && pwd -P)"; then
        RESOLVED="$_canon/$(basename "$_src")"
    else
        RESOLVED="$_src"
    fi
}

# version_gt <a> <b> -> 0 iff a is a strictly greater X.Y.Z than b. Any empty or
# non-numeric component returns 1 (relink wins on doubt).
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

read_version() {
    [ -f "$1" ] && tr -d ' \t\r\n' <"$1" 2>/dev/null || true
}

# Only the Codex-installed plugin may repoint the machine-wide link; a checkout
# or --plugin-dir copy must not hijack other sessions.
in_codex_cache() {
    _cfg="$(cd "${CODEX_HOME:-$HOME/.codex}" 2>/dev/null && pwd -P)" || return 1
    _root="$(cd "$PLUGIN_ROOT" 2>/dev/null && pwd -P)" || return 1
    case "$_root" in "$_cfg"/plugins/cache/*) return 0 ;; esac
    return 1
}

if [ -L "$link" ]; then
    resolve_chain "$link"
    # Cyclic chain: user error, leave untouched.
    [ -z "$CYCLIC" ] || exit 0
    # Only a link into a Codex cache install is ours to refresh; a link to a
    # dev checkout is never touched. Match both the canonical and the raw
    # CODEX_HOME spelling so a dangling link (unresolvable dirname) still matches.
    _raw="${CODEX_HOME:-$HOME/.codex}"
    _cfg="$(cd "$_raw" 2>/dev/null && pwd -P)" || _cfg="$_raw"
    _ours=""
    for _c in "$_cfg" "$_raw"; do
        case "$RESOLVED" in
            "$_c"/plugins/cache/*/agent-teams-codex/bin/ateam | "$_c"/plugins/cache/*/agent-teams-codex/*/bin/ateam) _ours=1 ;;
        esac
    done
    [ -n "$_ours" ] || exit 0
    own="$(cd "$PLUGIN_ROOT" 2>/dev/null && pwd -P)/bin/ateam"
    [ "$RESOLVED" != "$own" ] || exit 0
    [ -x "$target" ] || exit 0
    if [ -e "$RESOLVED" ]; then
        # Forward-only: a strictly newer install keeps the link.
        if version_gt "$(read_version "$(dirname "$RESOLVED")/ateam.version")" \
            "$(read_version "$PLUGIN_ROOT/bin/ateam.version")"; then
            exit 0
        fi
    fi
    in_codex_cache || exit 0
    ln -sfn "$target" "$link" || true
    exit 0
fi

# Any other occupied node belongs to the user.
if [ -e "$link" ]; then
    exit 0
fi

if [ ! -x "$target" ]; then
    printf 'agent-teams: bundled ateam wrapper is missing or not executable: %s\n' "$target" >&2
    exit 1
fi

mkdir -p "$link_dir"
ln -s "$target" "$link"
