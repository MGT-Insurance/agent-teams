#!/usr/bin/env bash
# PermissionRequest hook: in an unattended session, deny every call that would
# open a permission dialog, and tell the model why.
#
# WHY: nobody is there to answer. A main session's dialog closes itself after
# 120 s, but a teammate's or background subagent's dialog never closes.
#
# PermissionRequest fires only when a dialog is about to open, so there is no
# list of bad commands and this hook can never approve anything.
#
# Unattended: CLAUDE_JOB_DIR (a local background session, including its
# subagents and teammates) or DSP_BEAD (a cloud Dispatcher run, which starts
# claude in tmux without --bg). With both unset it stays silent, so interactive
# sessions keep their dialogs.
#
# A payload that cannot be parsed is still denied. Missing jq exits 0 silently.
set -euo pipefail

# shellcheck source=plugins/agent-teams/hooks/scripts/lib/hook-debug-log.sh
ATH="${AGENT_TEAMS_HOME:-${HOME:-}/.agent-teams}"
. "$(dirname "$0")/lib/hook-debug-log.sh"

payload=$(cat 2>/dev/null || true)
HOOK_SESSION_ID=$(printf '%s' "$payload" | jq -r '.session_id // "unknown"' 2>/dev/null || echo "unknown")
export HOOK_SESSION_ID

hook_log_start "refuse-unattended-dialog.sh"

command -v jq >/dev/null 2>&1 || { HOOK_EXIT_REASON="missing-deps"; exit 0; }

[ -n "${CLAUDE_JOB_DIR:-}${DSP_BEAD:-}" ] || { HOOK_EXIT_REASON="attended"; exit 0; }

tool_name=$(printf '%s' "$payload" | jq -r '.tool_name // empty' 2>/dev/null || true)

case "$tool_name" in
  AskUserQuestion|ExitPlanMode)
    msg="REFUSED: this is a background session, so nobody can see this question or plan box. Do not retry. Ask in plain text instead: the lead of an initiative uses ateam gate, a teammate messages its lead, and any other session writes the question and ends its turn." ;;
  *)
    msg="REFUSED, and NOT run: this call would open a permission dialog, and this is a background session, so nobody can answer it. Do not retry it. If it deletes files, name each file by its full path, with no wildcard and no variable, or leave the old files and write to a new folder. If you cannot do it another way, tell your lead or your human in plain text." ;;
esac

HOOK_EXIT_REASON="deny"
hook_log_note "note" "denied-permission-dialog tool=${tool_name:-unknown}"

jq -n \
  --arg msg "$msg" \
  '{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":$msg}}}'

exit 0
