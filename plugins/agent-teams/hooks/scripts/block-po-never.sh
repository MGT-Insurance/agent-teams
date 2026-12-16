#!/usr/bin/env bash
# PreToolUse hook: the product-owner fence. Denies the PO never-list (merge,
# approve, push, gate/close/dispatch, bd writes, the DRI skills, rewriting the
# charter, including `ateam po charter write`, which only the steward runs) for a session that `ateam po startup` marked as a PO.
#
# OPT-IN ONLY: the session marker $ATH/po-sessions/<session_id> is the sole
# trigger. No marker means exit 0 with no output before any ateam/bd call, so
# every non-PO session (every DRI, cloud runs included) is untouched. Fails
# open on any doubt (no jq, unparseable payload, odd session id).
#
# Known limit: matching is by command position, not a shell parse, and
# collapse() only unwraps space-free quotes, so a double-quoted --body
# containing "; git push" is ALLOWED; plain mentions inside a body are allowed.
set -uo pipefail

ATH="${AGENT_TEAMS_HOME:-${HOME:-}/.agent-teams}"

# One stat for every machine and session with no PO: exit before reading the
# payload or spawning jq.
[ -d "$ATH/po-sessions" ] || exit 0

command -v jq >/dev/null 2>&1 || exit 0
payload=$(cat)

sid=$(printf '%s' "$payload" | jq -r '.session_id // empty' 2>/dev/null || true)
[[ "$sid" =~ ^[A-Za-z0-9_-]{1,128}$ ]] || exit 0
[ -f "$ATH/po-sessions/$sid" ] || exit 0

tool_name=$(printf '%s' "$payload" | jq -r '.tool_name // empty' 2>/dev/null || true)

# --- Bash normalization -----------------------------------------------------
# One step, not a shell parser: collapse quotes wrapped around a single word
# ("gh" -> gh), pull the body out of bash/sh/zsh -c and eval '...', and run
# the same pattern set over the command and every extracted body.
# A command word: after a separator (or then/do/else/{/!), behind any chain of
# env assignments and wrappers (sudo, env, command, nohup, time, exec, xargs,
# eval), optionally path-qualified. Prose inside a --body never matches.
sep='(^|[;&|(`]|'$'\n'')[[:space:]]*((then|do|else|elif|\{|!)[[:space:]]+)?'
wrap='(([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*|(sudo|command|env|nohup|time|exec|xargs|eval)([[:space:]]+-[^[:space:]]*)*)[[:space:]]+)*'
cw="${sep}${wrap}([^[:space:]]*/)?"
end='([[:space:];&|)`]|$)'
ghp="${cw}gh([[:space:]]+((-R|--repo)([[:space:]]+|=)[^[:space:]]+))?[[:space:]]+"
gitp="${cw}git([[:space:]]+(-[cC][[:space:]]+[^[:space:]]+|--(git-dir|work-tree|namespace|exec-path)([[:space:]]+|=)[^[:space:]]+|-[pP]|--[a-z-]+))*[[:space:]]+"

collapse() { printf '%s' "$1" | sed -E "s/\"([^\" ;&|]*)\"/\1/g; s/'([^' ;&|]*)'/\1/g" 2>/dev/null || printf '%s' "$1"; }

# Append the bodies of `<shell> -c '...'` / `"..."` and `eval '...'` / `"..."`
# found in $1 to the global array bodies.
extract_bodies() {
  local rest="$1" q re
  for q in "'" '"'; do
    for re in "${cw}(bash|sh|zsh|dash)([[:space:]]+-[A-Za-z]+)*[[:space:]]+-[A-Za-z]*c[[:space:]]+${q}([^${q}]*)${q}" \
              "${cw}eval[[:space:]]+${q}([^${q}]*)${q}"; do
      rest="$1"
      while [[ "$rest" =~ $re ]]; do
        bodies+=("$(collapse "${BASH_REMATCH[${#BASH_REMATCH[@]}-1]}")")
        rest="${rest#*"${BASH_REMATCH[0]}"}"
      done
    done
  done
}

denied_cmd() { # $1 = one command string
  local c="$1"
  is() { [[ "$c" =~ $1 ]]; }
  if is "${ghp}pr[[:space:]]+merge${end}"; then return 0
  elif is "${ghp}pr[[:space:]]+review${end}" &&
       is '(^|[[:space:]])(--approve|-a|--request-changes|-r)([[:space:]=]|$)'; then return 0
  elif is "${ghp}api${end}" &&
       { is '/merge([^A-Za-z0-9_-]|$)' || is 'event=(APPROVE|REQUEST_CHANGES)' || is '"event"[[:space:]]*:[[:space:]]*"(APPROVE|REQUEST_CHANGES)"'; }; then return 0
  elif is "${gitp}push${end}"; then return 0
  elif is "${cw}ateam[[:space:]]+(gate|clear-gate|close|dispatch|resume|reopen|handoff)${end}"; then return 0
  elif is "${cw}ateam[[:space:]]+po[[:space:]]+charter[[:space:]]+write${end}"; then reason="po fence: the steward writes charters, after Eric's yes; mail it a kind: po-charter (skills/po/SKILL.md). Nothing ran."; return 0
  elif is "${cw}bd[[:space:]]+(-C[[:space:]]+[^[:space:]]+[[:space:]]+)?(create|update|close)${end}"; then return 0
  fi
  return 1
}

# The charter may only be rewritten by a human: a Bash command that names it
# together with a write verb is denied (any form of its path).
charter_write() { # $1 = command, $2 = charter, $3 = charter realpath
  local c="$1" p
  for p in "$2" "$3"; do
    [ -n "$p" ] && [[ "$c" == *"$p"* ]] || continue
    [[ "$c" =~ (^|[^0-9\&])\>\>?[[:space:]]*[\"\']?"$p" ]] && return 0
    [[ "$c" =~ (^|[^A-Za-z0-9_./-])(tee|mv|cp)[[:space:]] ]] && return 0
    [[ "$c" =~ (^|[^A-Za-z0-9_./-])sed[[:space:]]+(-[A-Za-z]*i|--in-place) ]] && return 0
  done
  return 1
}

realpath_of() {
  realpath "$1" 2>/dev/null && return 0
  local d b
  d=$(cd "$(dirname "$1")" 2>/dev/null && pwd -P) || return 1
  b=$(basename "$1"); printf '%s/%s\n' "$d" "$b"
}

charter=$(sed -n 's/^charter:[[:space:]]*//p' "$ATH/po-sessions/$sid" 2>/dev/null | head -n 1)
charter_rp=""; [ -n "$charter" ] && charter_rp=$(realpath_of "$charter" 2>/dev/null || true)

deny=0
reason="po fence: a PO never merges, approves, pushes, gates, closes or dispatches (skills/po/SKILL.md, What you may write). Nothing ran."
case "$tool_name" in
  Bash)
    command=$(printf '%s' "$payload" | jq -r '.tool_input.command // empty' 2>/dev/null || true)
    [ -n "$command" ] || exit 0
    command=$(collapse "$command")
    bodies=()
    extract_bodies "$command"
    for b in "${bodies[@]+"${bodies[@]}"}"; do extract_bodies "$b"; done
    for c in "$command" "${bodies[@]+"${bodies[@]}"}"; do
      denied_cmd "$c" && { deny=1; break; }
    done
    [ "$deny" -eq 1 ] || { charter_write "$command" "$charter" "$charter_rp" && deny=1; }
    ;;
  Skill)
    skill=$(printf '%s' "$payload" | jq -r '.tool_input.skill // empty' 2>/dev/null || true)
    case "$skill" in
      agent-teams:dri|agent-teams:dispatch-dri|agent-teams:steward) deny=1 ;;
    esac
    ;;
  Write|Edit|MultiEdit)
    fp=$(printf '%s' "$payload" | jq -r '.tool_input.file_path // empty' 2>/dev/null || true)
    if [ -n "$fp" ] && [ -n "$charter" ]; then
      fp_rp=$(realpath_of "$fp" 2>/dev/null || true)
      { [ "$fp" = "$charter" ] || { [ -n "$fp_rp" ] && { [ "$fp_rp" = "$charter" ] || [ "$fp_rp" = "$charter_rp" ]; }; }; } && deny=1
    fi
    ;;
esac

[ "$deny" -eq 1 ] || exit 0

jq -n --arg msg "$reason" \
  '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":$msg}}'
exit 0
