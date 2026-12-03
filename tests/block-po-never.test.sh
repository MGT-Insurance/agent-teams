#!/usr/bin/env bash
# Tests for the block-po-never PreToolUse hook: the PO fence is opt-in via the
# session marker $ATH/po-sessions/<session_id>; without it the hook is inert.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT/plugins/agent-teams/hooks/scripts/block-po-never.sh"
HOOKS_JSON="$ROOT/plugins/agent-teams/hooks/hooks.json"

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
export AGENT_TEAMS_HOME="$TMP/ath"
mkdir -p "$AGENT_TEAMS_HOME/po-sessions"
CHARTER="$TMP/charter.md"
printf 'charter: %s\narea: quoting\n' "$CHARTER" > "$AGENT_TEAMS_HOME/po-sessions/po-sess"

pass=0; failn=0
check() { # name want(deny|allow) sid payload
  local name="$1" want="$2" sid="$3" payload="$4" out status
  out=$(printf '%s' "$payload" | jq --arg s "$sid" '.session_id=$s' | "$SCRIPT") && status=0 || status=$?
  local got=allow
  [ "$(printf '%s' "$out" | jq -r '.hookSpecificOutput.permissionDecision // empty' 2>/dev/null)" = deny ] && got=deny
  if [ "$status" -ne 0 ]; then echo "FAIL $name: exit $status"; failn=$((failn+1)); return; fi
  if [ "$got" != "$want" ]; then echo "FAIL $name: got $got, want $want"; failn=$((failn+1)); return; fi
  if [ "$want" = allow ] && [ -n "$out" ]; then echo "FAIL $name: allow must print nothing, got: $out"; failn=$((failn+1)); return; fi
  echo "PASS $name"; pass=$((pass+1))
}
bash_p() { jq -nc --arg c "$1" '{tool_name:"Bash",tool_input:{command:$c}}'; }
skill_p() { jq -nc --arg s "$1" '{tool_name:"Skill",tool_input:{skill:$s}}'; }
file_p() { jq -nc --arg t "$1" --arg f "$2" '{tool_name:$t,tool_input:{file_path:$f}}'; }

# Marker absent: nothing is fenced.
check "no marker: gh pr merge allowed" allow other-sess "$(bash_p 'gh pr merge 5 --squash')"
check "no marker: git push allowed" allow other-sess "$(bash_p 'git push origin x')"
check "no marker: skill dri allowed" allow other-sess "$(skill_p agent-teams:dri)"
check "no marker: charter write allowed" allow other-sess "$(file_p Write "$CHARTER")"
check "bad session id fails open" allow '../po-sess' "$(bash_p 'gh pr merge 5')"

# Marker present: the never-list is denied.
check "gh pr merge" deny po-sess "$(bash_p 'gh pr merge 5 --squash')"
check "gh -R pr merge, chained" deny po-sess "$(bash_p 'cd x && gh -R o/r pr merge 5')"
check "gh pr review --approve" deny po-sess "$(bash_p 'gh pr review 5 --approve')"
check "gh pr review -r" deny po-sess "$(bash_p 'gh pr review 5 -r --body x')"
check "gh api merge" deny po-sess "$(bash_p 'gh api -X PUT repos/o/r/pulls/5/merge')"
check "gh api event=APPROVE" deny po-sess "$(bash_p 'gh api repos/o/r/pulls/5/reviews -f event=APPROVE')"
check "git push" deny po-sess "$(bash_p 'git push origin x')"
check "git -C push" deny po-sess "$(bash_p 'git -C /a push')"
check "ateam gate" deny po-sess "$(bash_p 'ateam gate at-1 --reason x')"
check "ateam dispatch" deny po-sess "$(bash_p 'ateam dispatch foo')"
check "bd close" deny po-sess "$(bash_p 'bd -C /r close x-1')"
check "bd create" deny po-sess "$(bash_p 'bd create t')"
check "Skill dri" deny po-sess "$(skill_p agent-teams:dri)"
check "Skill dispatch-dri" deny po-sess "$(skill_p agent-teams:dispatch-dri)"
check "Skill steward" deny po-sess "$(skill_p agent-teams:steward)"
check "Write charter" deny po-sess "$(file_p Write "$CHARTER")"
check "Edit charter" deny po-sess "$(file_p Edit "$CHARTER")"

# Marker present: ordinary PO work is allowed.
check "gh pr view" allow po-sess "$(bash_p 'gh pr view 5')"
check "gh pr review --comment" allow po-sess "$(bash_p 'gh pr review 5 --comment --body-file x')"
check "gh pr comment --body-file" allow po-sess "$(bash_p 'gh pr comment 5 --body-file x')"
check "gh pr comment prose mentioning git push" allow po-sess "$(bash_p 'gh pr comment 5 --body "do not git push here"')"
check "ateam mail send steward" allow po-sess "$(bash_p 'ateam mail send steward --sender po-quoting')"
check "ateam po state set" allow po-sess "$(bash_p 'ateam po state set quoting view')"
check "bd show" allow po-sess "$(bash_p 'bd show x-1')"
check "git status" allow po-sess "$(bash_p 'git status')"
check "Skill po" allow po-sess "$(skill_p agent-teams:po)"
check "Write other file" allow po-sess "$(file_p Write "$TMP/other.md")"

# No po-sessions dir at all (a machine with no PO): exit 0 before jq runs.
# A stub jq on PATH fails the case if the hook ever reaches it.
NOPO="$TMP/nopo"; mkdir -p "$NOPO/bin"
printf '#!/bin/sh\ntouch "%s/jq-ran"\nexit 0\n' "$NOPO" > "$NOPO/bin/jq"; chmod +x "$NOPO/bin/jq"
out=$(bash_p 'gh pr merge 5 --squash' | AGENT_TEAMS_HOME="$NOPO/ath" PATH="$NOPO/bin:$PATH" "$SCRIPT"); status=$?
if [ "$status" -eq 0 ] && [ -z "$out" ] && [ ! -e "$NOPO/jq-ran" ]; then echo "PASS no po-sessions dir: exit 0 before jq"; pass=$((pass+1)); else echo "FAIL no po-sessions dir (status $status, out $out, jq ran: $([ -e "$NOPO/jq-ran" ] && echo yes || echo no))"; failn=$((failn+1)); fi

# hook is registered
jq -e '.hooks.PreToolUse[] | select(.matcher=="Bash|Skill|Write|Edit|MultiEdit") | .hooks[] | select(.command|endswith("block-po-never.sh"))' "$HOOKS_JSON" >/dev/null \
  && { echo "PASS registered in hooks.json"; pass=$((pass+1)); } || { echo "FAIL not registered in hooks.json"; failn=$((failn+1)); }

echo "$pass passed, $failn failed"
[ "$failn" -eq 0 ]
