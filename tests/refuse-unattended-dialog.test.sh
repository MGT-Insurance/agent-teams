#!/usr/bin/env bash
# Tests for the refuse-unattended-dialog PermissionRequest hook. Every call sets
# its own CLAUDE_JOB_DIR / DSP_BEAD, because an agent running this test already
# has CLAUDE_JOB_DIR in its environment.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SCRIPT="$ROOT/plugins/agent-teams/hooks/scripts/refuse-unattended-dialog.sh"
HOOKS_JSON="$ROOT/plugins/agent-teams/hooks/hooks.json"

export AGENT_TEAMS_HOME="$(mktemp -d)"
trap 'rm -rf "$AGENT_TEAMS_HOME"' EXIT

make_payload() {
  jq -nc --arg t "$1" '{"tool_name":$t,"session_id":"t","tool_input":{}}'
}

# call <payload> [VAR=value ...]
call() {
  local payload="$1"
  shift
  out=$(printf '%s' "$payload" | env -u CLAUDE_JOB_DIR -u DSP_BEAD "$@" "$SCRIPT") && status=0 || status=$?
}

assert_deny() {
  local label="$1" want="$2" payload="$3"
  shift 3
  call "$payload" "$@"
  [ "$status" -eq 0 ] || { echo "FAIL $label: exit $status"; exit 1; }
  echo "$out" | jq -e --arg w "$want" '
    .hookSpecificOutput.hookEventName == "PermissionRequest"
    and .hookSpecificOutput.decision.behavior == "deny"
    and (.hookSpecificOutput.decision.message | startswith($w))
  ' >/dev/null || { echo "FAIL $label: expected deny '$want', got: $out"; exit 1; }
  case "$out" in *allow*) echo "FAIL $label: output contains allow"; exit 1 ;; esac
}

assert_silent() {
  local label="$1" payload="$2"
  call "$payload"
  [ "$status" -eq 0 ] || { echo "FAIL $label: exit $status"; exit 1; }
  [ -z "$out" ] || { echo "FAIL $label: expected no output, got: $out"; exit 1; }
}

GENERAL='REFUSED, and NOT run:'
QUESTION='REFUSED: this is a background session'
JOB="CLAUDE_JOB_DIR=$AGENT_TEAMS_HOME/job"

assert_deny "job-bash" "$GENERAL" "$(make_payload Bash)" "$JOB"
assert_deny "job-mcp" "$GENERAL" "$(make_payload mcp__server__tool)" "$JOB"
assert_deny "job-bad-json" "$GENERAL" 'not json at all' "$JOB"
assert_deny "job-empty-stdin" "$GENERAL" '' "$JOB"
assert_deny "job-question" "$QUESTION" "$(make_payload AskUserQuestion)" "$JOB"
assert_deny "job-plan" "$QUESTION" "$(make_payload ExitPlanMode)" "$JOB"
assert_deny "cloud-bash" "$GENERAL" "$(make_payload Bash)" DSP_BEAD=bead-1

assert_silent "attended-bash" "$(make_payload Bash)"
assert_silent "attended-question" "$(make_payload AskUserQuestion)"

# Wiring: registered under PermissionRequest with no matcher (every tool).
matched=$(jq -r '
  .hooks.PermissionRequest[] | select(has("matcher") | not) | .hooks[]
  | select(.command | test("refuse-unattended-dialog\\.sh$")) | .command
' "$HOOKS_JSON")
[ -n "$matched" ] || { echo "FAIL wiring: not registered under PermissionRequest"; exit 1; }

echo "PASS"
