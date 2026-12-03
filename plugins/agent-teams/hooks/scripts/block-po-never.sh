#!/usr/bin/env bash
# PreToolUse hook: the product-owner fence. Denies the PO never-list (merge,
# approve, push, gate/close/dispatch, bd writes, the DRI skills, rewriting the
# charter) for a session that `ateam po startup` marked as a PO.
#
# OPT-IN ONLY: the session marker $ATH/po-sessions/<session_id> is the sole
# trigger. No marker means exit 0 with no output before any ateam/bd call, so
# every non-PO session (every DRI, cloud runs included) is untouched. Fails
# open on any doubt (no jq, unparseable payload, odd session id).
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

deny=0
case "$tool_name" in
  Bash)
    command=$(printf '%s' "$payload" | jq -r '.tool_input.command // empty' 2>/dev/null || true)
    [ -n "$command" ] || exit 0
    # A command word: start of string or after a separator, optionally behind
    # sudo/env assignments. Keeps prose inside a --body from matching.
    cw='(^|[;&|(]|'$'\n'')[[:space:]]*([A-Za-z_][A-Za-z0-9_]*=[^[:space:]]*[[:space:]]+)*(sudo[[:space:]]+)?'
    ghp="${cw}gh([[:space:]]+(-R|--repo)[[:space:]]+[^[:space:]]+)?[[:space:]]+"
    is() { [[ "$command" =~ $1 ]]; }
    if is "${ghp}pr[[:space:]]+merge([[:space:]]|\$)"; then deny=1
    elif is "${ghp}pr[[:space:]]+review([[:space:]]|\$)" &&
         is '(^|[[:space:]])(--approve|-a|--request-changes|-r)([[:space:]=]|$)'; then deny=1
    elif is "${ghp}api([[:space:]]|\$)" &&
         { is '/merge([^A-Za-z0-9_-]|$)' || is 'event=(APPROVE|REQUEST_CHANGES)' || is '"event"[[:space:]]*:[[:space:]]*"(APPROVE|REQUEST_CHANGES)"'; }; then deny=1
    elif is "${cw}git[[:space:]]+(-C[[:space:]]+[^[:space:]]+[[:space:]]+)?push([[:space:]]|\$)"; then deny=1
    elif is "${cw}ateam[[:space:]]+(gate|clear-gate|close|dispatch|resume|reopen|handoff)([[:space:]]|\$)"; then deny=1
    elif is "${cw}bd[[:space:]]+(-C[[:space:]]+[^[:space:]]+[[:space:]]+)?(create|update|close)([[:space:]]|\$)"; then deny=1
    fi
    ;;
  Skill)
    skill=$(printf '%s' "$payload" | jq -r '.tool_input.skill // empty' 2>/dev/null || true)
    case "$skill" in
      agent-teams:dri|agent-teams:dispatch-dri|agent-teams:steward) deny=1 ;;
    esac
    ;;
  Write|Edit|MultiEdit)
    fp=$(printf '%s' "$payload" | jq -r '.tool_input.file_path // empty' 2>/dev/null || true)
    charter=$(sed -n 's/^charter:[[:space:]]*//p' "$ATH/po-sessions/$sid" 2>/dev/null | head -n 1)
    [ -n "$fp" ] && [ -n "$charter" ] && [ "$fp" = "$charter" ] && deny=1
    ;;
esac

[ "$deny" -eq 1 ] || exit 0

jq -n --arg msg "po fence: a PO never merges, approves, pushes, gates, closes or dispatches (skills/po/SKILL.md, What you may write). Nothing ran." \
  '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":$msg}}'
exit 0
