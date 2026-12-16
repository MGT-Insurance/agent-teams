#!/usr/bin/env bash
# PreToolUse hook: deny a Bash call whose command text contains two dollar
# signs immediately followed by an open brace.
#
# WHY (root cause, proven live): Claude Code raises a "can't rule out a
# dangerous removal" permission dialog for a Bash command containing that
# exact three-character sequence, anywhere in the text (heredoc bodies and
# plain echo included). bypassPermissions does NOT suppress the dialog: the
# command never starts, the session reads "waiting", and an unattended run
# parks. Agents must not be able to produce or run that call at all.
#
# Scope: every agent-teams context (lead, subagents, teammates, steward, PO;
# local and cloud). There is deliberately NO role or initiative gating: plugin
# hooks fire for every session and the dialog stalls them all alike.
#
# NOT blocked (verified harmless): single dollar-brace, backticks, dollar-paren,
# two dollar signs alone, two dollar signs then a letter.
#
# The trigger sequence is assembled from pieces below so this file never
# contains the literal text either.
#
# FAIL-OPEN: missing jq, malformed JSON, or any parse trouble exits 0 silently.
set -euo pipefail

# shellcheck source=plugins/agent-teams/hooks/scripts/lib/hook-debug-log.sh
ATH="${AGENT_TEAMS_HOME:-${HOME:-}/.agent-teams}"
. "$(dirname "$0")/lib/hook-debug-log.sh"

payload=$(cat 2>/dev/null || true)
HOOK_SESSION_ID=$(printf '%s' "$payload" | jq -r '.session_id // "unknown"' 2>/dev/null || echo "unknown")
export HOOK_SESSION_ID

hook_log_start "block-dollar-dollar-brace.sh"

command -v jq >/dev/null 2>&1 || { HOOK_EXIT_REASON="missing-deps"; exit 0; }

tool_name=$(printf '%s' "$payload" | jq -r '.tool_name // empty' 2>/dev/null || true)
[ "$tool_name" = "Bash" ] || { HOOK_EXIT_REASON="not-bash"; exit 0; }

command=$(printf '%s' "$payload" | jq -r '.tool_input.command // empty' 2>/dev/null || true)
[ -n "$command" ] || { HOOK_EXIT_REASON="no-command"; exit 0; }

dollar='$'
open_brace='{'
trigger="${dollar}${dollar}${open_brace}"

case "$command" in
  *"$trigger"*) ;;
  *) HOOK_EXIT_REASON="allow"; exit 0 ;;
esac

HOOK_EXIT_REASON="deny"
hook_log_note "note" "denied-dollar-dollar-brace command-bytes=${#command}"

msg="BLOCKED: this command text trips a Claude Code safety dialog that stalls unattended runs. Write file contents with the Write tool (or Edit), or rewrite the command so the two dollar signs are not followed by an open brace. The command was NOT run."

jq -n \
  --arg msg "$msg" \
  '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":$msg}}'

exit 0
