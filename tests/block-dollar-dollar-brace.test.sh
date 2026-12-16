#!/usr/bin/env bash
# Tests for the block-dollar-dollar-brace PreToolUse hook. The trigger text is
# built at runtime from pieces so this file never contains the literal
# sequence (it would stall the agent session that reads or runs this file).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT/plugins/agent-teams/hooks/scripts/block-dollar-dollar-brace.sh"
HOOKS_JSON="$ROOT/plugins/agent-teams/hooks/hooks.json"

export AGENT_TEAMS_HOME="$(mktemp -d)"
trap 'rm -rf "$AGENT_TEAMS_HOME"' EXIT

D='$'
OB='{'
CB='}'
TRIG="${D}${D}${OB}"

make_payload() {
  printf '%s' "$1" | jq -Rsc '{"tool_name":"Bash","session_id":"t","tool_input":{"command":.}}'
}

call() {
  out=$(printf '%s' "$1" | "$SCRIPT") && status=0 || status=$?
}

assert_deny() {
  local label="$1" command="$2"
  call "$(make_payload "$command")"
  [ "$status" -eq 0 ] || { echo "FAIL $label: exit $status"; exit 1; }
  echo "$out" | grep -q '"deny"' || { echo "FAIL $label: expected deny, got: $out"; exit 1; }
  echo "$out" | grep -q 'NOT run' || { echo "FAIL $label: message missing 'NOT run'"; exit 1; }
}

assert_allow() {
  local label="$1" command="$2"
  call "$(make_payload "$command")"
  [ "$status" -eq 0 ] || { echo "FAIL $label: exit $status"; exit 1; }
  [ -z "$out" ] || { echo "FAIL $label: expected silent allow, got: $out"; exit 1; }
}

NL=$'\n'

# Deny: the trigger shapes.
assert_deny "quoted-heredoc" "cat > /tmp/x <<'EOF'${NL}const a = ${TRIG}x${CB};${NL}EOF"
assert_deny "unquoted-heredoc" "cat > /tmp/x <<EOF${NL}echo ${TRIG}x${CB}${NL}EOF"
assert_deny "python-js-template" "python3 - <<'PY'${NL}s = \"\`${TRIG}name${CB}\`\"${NL}PY"
assert_deny "plain-echo" "echo ${TRIG}foo${CB}"
assert_deny "no-closing-brace" "echo ${TRIG}foo"

# Allow: harmless sequences.
assert_allow "single-dollar-brace" "echo ${D}${OB}HOME${CB}"
assert_allow "backticks" 'echo `date`'
assert_allow "dollar-paren" "echo ${D}(date)"
assert_allow "double-dollar-alone" "echo ${D}${D}"
assert_allow "double-dollar-letter" "echo ${D}${D}x ${D}${D}"
assert_allow "brace-without-dollars" "echo ${OB}a,b${CB}"

# Allow: non-Bash tool carrying the trigger.
call "$(jq -nc --arg c "${TRIG}" '{"tool_name":"Write","tool_input":{"content":$c}}')"
[ "$status" -eq 0 ] && [ -z "$out" ] || { echo "FAIL non-bash: $out"; exit 1; }

# Fail open on malformed JSON.
call 'not json at all'
[ "$status" -eq 0 ] && [ -z "$out" ] || { echo "FAIL malformed-json: status=$status out=$out"; exit 1; }
call ''
[ "$status" -eq 0 ] && [ -z "$out" ] || { echo "FAIL empty-stdin: status=$status out=$out"; exit 1; }

# Performance: 200KB command with the trigger at the very end.
big=$(head -c 200000 /dev/zero | tr '\0' 'a')
payload=$(make_payload "${big}${TRIG}")
start=$(date +%s%N)
call "$payload"
end=$(date +%s%N)
echo "$out" | grep -q '"deny"' || { echo "FAIL perf: expected deny on 200KB"; exit 1; }
elapsed_ms=$(( (end - start) / 1000000 ))
[ "$elapsed_ms" -lt 1000 ] || { echo "FAIL perf: ${elapsed_ms}ms >= 1000ms"; exit 1; }

# Wiring: registered under a PreToolUse Bash matcher, with no role gating
# (the command is the bare script path).
matched=$(jq -r '
  .hooks.PreToolUse[] | select(.matcher == "Bash") | .hooks[]
  | select(.command | test("block-dollar-dollar-brace\\.sh$")) | .command
' "$HOOKS_JSON")
[ -n "$matched" ] || { echo "FAIL wiring: not registered under PreToolUse Bash"; exit 1; }

echo "PASS"
