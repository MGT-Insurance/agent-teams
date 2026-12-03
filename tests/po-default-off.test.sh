#!/usr/bin/env bash
# Default-off witness, shell side (agent-teams-1tzh.15; contract internal/po/doc.go
# section 9 item 10). The Go side is internal/verbs/po_default_off_test.go
# (go test -run PODefaultOff). Here:
#   - the PO fence hook allows a PO-never command when no PO session marker
#     exists (no po-sessions dir, and a dir with no marker for this session);
#   - the DRI and dispatch-dri skills and their promptsrc sources are byte-identical
#     to the base ref;
#   - compact-recovery for a non-PO initiative is byte-identical to main:
#     already proven by tests/compact-recovery-po.test.sh case 1, not repeated.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
HOOK="$ROOT/plugins/agent-teams/hooks/scripts/block-po-never.sh"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
fail=0
bad() { echo "FAIL $1"; fail=1; }

payload='{"session_id":"dri-sess","tool_name":"Bash","tool_input":{"command":"gh pr merge 5 --squash"}}'

# 1. No po-sessions dir at all.
out=$(printf '%s' "$payload" | AGENT_TEAMS_HOME="$T/none" "$HOOK"); st=$?
[ "$st" -eq 0 ] && [ -z "$out" ] || bad "fence, no po-sessions dir: status=$st out=$out"

# 2. A po-sessions dir exists (a PO runs on this machine) but not for this session.
mkdir -p "$T/ath/po-sessions"
printf 'charter: /c.md\n' > "$T/ath/po-sessions/some-po-session"
out=$(printf '%s' "$payload" | AGENT_TEAMS_HOME="$T/ath" "$HOOK"); st=$?
[ "$st" -eq 0 ] && [ -z "$out" ] || bad "fence, DRI session beside a PO: status=$st out=$out"

# 3. Control: the same command from the PO's own session is denied (the check above is not vacuous).
out=$(printf '%s' "$payload" | jq '.session_id="some-po-session"' | AGENT_TEAMS_HOME="$T/ath" "$HOOK")
[ "$(printf '%s' "$out" | jq -r '.hookSpecificOutput.permissionDecision // empty')" = deny ] || bad "fence control: PO session not denied"

# 4. DRI / dispatch-dri skills untouched.
BASE_REF="${BASE_REF:-origin/main}"
git -C "$ROOT" rev-parse --verify -q "$BASE_REF" >/dev/null || BASE_REF=main
git -C "$ROOT" diff --quiet "$BASE_REF" -- \
  plugins/agent-teams/skills/dri plugins/agent-teams/skills/dispatch-dri \
  promptsrc/agent-teams/skills/dri promptsrc/agent-teams/skills/dispatch-dri \
  || bad "dri/dispatch-dri skill or promptsrc differs from $BASE_REF"

[ "$fail" -eq 0 ] && echo "PASS" || exit 1
