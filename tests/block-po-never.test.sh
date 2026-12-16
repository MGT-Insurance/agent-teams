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

# Marker present: bypass shapes are denied too.
check "bash -c body" deny po-sess "$(bash_p "bash -c 'gh pr merge 5'")"
check "sh -c double-quoted body" deny po-sess "$(bash_p 'sh -c "git push origin x"')"
check "zsh -lc body" deny po-sess "$(bash_p "zsh -lc 'ateam gate at-1'")"
check "eval quoted body" deny po-sess "$(bash_p "eval 'bd close x-1'")"
check "eval bare" deny po-sess "$(bash_p 'eval gh pr merge 5')"
check "nested bash -c" deny po-sess "$(bash_p "bash -c \"sh -c 'git push'\"")"
check "command prefix" deny po-sess "$(bash_p 'command git push')"
check "env prefix" deny po-sess "$(bash_p 'env FOO=1 gh pr merge 5')"
check "nohup prefix" deny po-sess "$(bash_p 'nohup git push &')"
check "time prefix" deny po-sess "$(bash_p 'time bd create t')"
check "exec prefix" deny po-sess "$(bash_p 'exec ateam dispatch x')"
check "xargs prefix" deny po-sess "$(bash_p 'echo 5 | xargs gh pr merge')"
check "then keyword" deny po-sess "$(bash_p 'if true; then git push; fi')"
check "do keyword" deny po-sess "$(bash_p 'for i in 1; do gh pr merge $i; done')"
check "else keyword" deny po-sess "$(bash_p 'if false; then :; else git push; fi')"
check "brace group" deny po-sess "$(bash_p '{ git push; }')"
check "bang" deny po-sess "$(bash_p '! git push')"
check "backtick" deny po-sess "$(bash_p 'x=`git push`')"
check "path-qualified gh" deny po-sess "$(bash_p '/usr/local/bin/gh pr merge 5')"
check "path-qualified ateam" deny po-sess "$(bash_p '/opt/ateam close at-1')"
check "quoted command word" deny po-sess "$(bash_p '"gh" pr merge 5')"
check "single-quoted command word" deny po-sess "$(bash_p "'git' push")"
check "gh --repo= pr merge" deny po-sess "$(bash_p 'gh --repo=a/b pr merge 5')"
check "gh --repo sp pr merge" deny po-sess "$(bash_p 'gh --repo a/b pr merge 5')"
check "git -c k=v push" deny po-sess "$(bash_p 'git -c user.name=x push')"
check "git --git-dir= push" deny po-sess "$(bash_p 'git --git-dir=/r/.git push')"
check "git --work-tree push" deny po-sess "$(bash_p 'git --work-tree /r push')"
check "git -C dir -c push" deny po-sess "$(bash_p 'git -C /r -c a=b push')"
mkdir -p "$TMP/real" && ln -sfn "$TMP/real" "$TMP/link"
printf 'charter: %s\narea: q\n' "$TMP/real/c.md" > "$AGENT_TEAMS_HOME/po-sessions/po-link"
check "Write charter via symlinked dir" deny po-link "$(file_p Write "$TMP/link/c.md")"
check "charter redirect" deny po-sess "$(bash_p "echo x > $CHARTER")"
check "charter append" deny po-sess "$(bash_p "echo x >> $CHARTER")"
check "charter sed -i" deny po-sess "$(bash_p "sed -i s/a/b/ $CHARTER")"
check "charter tee" deny po-sess "$(bash_p "echo x | tee $CHARTER")"
check "charter mv" deny po-sess "$(bash_p "mv /tmp/x $CHARTER")"
check "charter cp" deny po-sess "$(bash_p "cp /tmp/x $CHARTER")"

# Mention-only text and normal reads stay allowed.
check "mail body mentions merge and push" allow po-sess "$(bash_p 'ateam mail send steward --body "please merge PR 12 and git push"')"
check "echo gh pr merge" allow po-sess "$(bash_p 'echo gh pr merge')"
check "echo quoted bash -c" allow po-sess "$(bash_p "echo \"bash -c 'git push'\"")"
check "grep for git push" allow po-sess "$(bash_p 'grep -rn "git push" docs')"
check "git log with global opt" allow po-sess "$(bash_p 'git -C /r log --oneline')"
# ateam po charter write is the steward's verb: denied to a PO in every form
# the normalizer handles; charter check and other po verbs stay allowed.
check "po charter write" deny po-sess "$(bash_p 'ateam po charter write --mail x')"
check "po charter write, chained" deny po-sess "$(bash_p 'cd x && ateam po charter write --mail x')"
check "po charter write, path-qualified" deny po-sess "$(bash_p '/opt/ateam po charter write --mail x')"
check "po charter write, quoted word" deny po-sess "$(bash_p '"ateam" po charter write --mail x')"
check "po charter write, env prefix" deny po-sess "$(bash_p 'env A=1 ateam po charter write --mail x')"
check "po charter write, bash -c" deny po-sess "$(bash_p "bash -c 'ateam po charter write --mail x'")"
check "po charter write, extra spaces" deny po-sess "$(bash_p 'ateam  po   charter  write --mail x')"
check "po charter write, no args" deny po-sess "$(bash_p 'ateam po charter write')"
reason_of() { printf '%s' "$1" | jq --arg s po-sess '.session_id=$s' | "$SCRIPT" | jq -r '.hookSpecificOutput.permissionDecisionReason'; }
case "$(reason_of "$(bash_p 'ateam po charter write --mail-id x')")" in
  *"steward writes charters, after Eric's yes"*) echo "PASS charter write reason names the steward"; pass=$((pass+1)) ;;
  *) echo "FAIL charter write reason names the steward"; failn=$((failn+1)) ;;
esac
case "$(reason_of "$(bash_p 'git push origin x')")" in
  *"never merges, approves, pushes"*) echo "PASS other deny keeps the generic reason"; pass=$((pass+1)) ;;
  *) echo "FAIL other deny keeps the generic reason"; failn=$((failn+1)) ;;
esac
check "po charter check" allow po-sess "$(bash_p 'ateam po charter check x')"
check "po startup" allow po-sess "$(bash_p 'ateam po startup quoting --charter x')"
check "po state" allow po-sess "$(bash_p 'ateam po state list')"
check "prose mention of charter write" allow po-sess "$(bash_p 'echo ateam po charter write')"
check "no marker: po charter write allowed" allow other-sess "$(bash_p 'ateam po charter write --mail x')"
check "no marker: po charter check allowed" allow other-sess "$(bash_p 'ateam po charter check x')"

check "cat charter" allow po-sess "$(bash_p "cat $CHARTER")"
check "charter read with 2>&1" allow po-sess "$(bash_p "cat $CHARTER 2>&1")"
check "mv unrelated file" allow po-sess "$(bash_p 'mv /tmp/a /tmp/b')"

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
