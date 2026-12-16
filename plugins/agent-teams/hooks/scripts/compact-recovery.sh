#!/usr/bin/env bash
# SessionStart(source=compact) recovery for agent-teams.
# If cwd is the worktree of a registered OPEN initiative in the global
# workspace — or any subdirectory of one — re-inject that initiative's context.
# Silent no-op otherwise — never broadcasts machine-wide state (teammate
# sessions also fire hooks).
set -euo pipefail

ATH="${AGENT_TEAMS_HOME:-${HOME:-}/.agent-teams}"
ATEAM="${CLAUDE_PLUGIN_ROOT:-}/bin/ateam"

# Capture stdin once non-blocking — Claude Code passes {session_id, ...} on stdin;
# direct invocations have no stdin.
HOOK_STDIN=$(cat 2>/dev/null || true)
HOOK_SESSION_ID=$(printf '%s' "$HOOK_STDIN" | jq -r '.session_id // "unknown"' 2>/dev/null || echo "unknown")
export HOOK_SESSION_ID

# Extra arg for `ateam resolve-initiative`: pass the session id when known, so
# a launch-cwd-mismatched session (cwd doesn't match its registered worktree)
# still resolves via its durable session tie instead of going deaf
# (agent-teams-y814.8, at-1k234). "unknown" is the stdin-parse-failure
# sentinel above, not a real session id — omit it too, same as an empty id.
session_id_flag=""
if [ -n "$HOOK_SESSION_ID" ] && [ "$HOOK_SESSION_ID" != "unknown" ]; then
  session_id_flag="$HOOK_SESSION_ID"
fi

# shellcheck source=plugins/agent-teams/hooks/scripts/lib/hook-debug-log.sh
. "$(dirname "$0")/lib/hook-debug-log.sh"

# Log start BEFORE any guard check.
hook_log_start "compact-recovery.sh"

command -v jq >/dev/null 2>&1 || { HOOK_EXIT_REASON="missing-deps"; exit 0; }
{ [ -n "${CLAUDE_PLUGIN_ROOT:-}" ] && [ -x "$ATEAM" ]; } || { HOOK_EXIT_REASON="missing-deps"; exit 0; }
[ -d "$ATH/.beads" ] || { HOOK_EXIT_REASON="missing-deps"; exit 0; }

# ── Resolve initiative id for $PWD (the worktree root OR any subdir) ──────────
# `ateam resolve-initiative` owns the matching rule (internal/verbs/match.go);
# this script must not re-derive it. Ancestor semantics also fix the bug the
# old whole-line-equality jq had: recovery silently did nothing when the
# compacted session's cwd was any subdirectory of the registered worktree.
# --session-id (session_id_flag, computed above) is a durable fallback beside
# it, not a replacement.
match_id=$("$ATEAM" resolve-initiative "$PWD" ${session_id_flag:+--session-id "$session_id_flag"} 2>/dev/null || true)
if [ -z "$match_id" ]; then
  HOOK_EXIT_REASON="no-open-match"
  exit 0
fi

HOOK_INITIATIVE="$match_id"
export HOOK_INITIATIVE

hook_log_note "note" "initiative-resolved id=${match_id}"

# ── Local product owner (PO) branch (agent-teams-1tzh.5, doc.go section 9) ───
# A PO initiative carries "po-area:" and "charter:" field lines. Opt-in only:
# an initiative without both falls through to the unchanged DRI block below.
# list-json may emit a field as a scalar or a one-element list; take the first.
po_area=""; po_charter=""
po_fields=$("$ATEAM" list-json 2>/dev/null | jq -r --arg id "$match_id" \
  '.[] | select(.id==$id) | .fields | [(."po-area" // empty), (.charter // empty)]
   | map(if type=="array" then .[0] else . end) | select(length==2) | .[]' 2>/dev/null || true)
if [ -n "$po_fields" ]; then
  po_area=$(printf '%s\n' "$po_fields" | sed -n 1p)
  po_charter=$(printf '%s\n' "$po_fields" | sed -n 2p)
fi

echo "## agent-teams: initiative context (post-compaction recovery)"
"$ATEAM" show "$match_id" 2>/dev/null || true
if [ -n "$po_area" ] && [ -n "$po_charter" ]; then
  cat <<EOF

This session is the product owner (PO) for area ${po_area}, governed by the po skill.
Compaction may have DROPPED that skill from your context. Before any other
action, call the Skill tool with skill "agent-teams:po" (arguments:
${po_area} --charter ${po_charter}). Then run
\`ateam po startup ${po_area} --charter ${po_charter}\` and \`ateam mail inbox\`.
EOF
  HOOK_EXIT_REASON="ok-po"
  exit 0
fi
cat <<'EOF'

This session is the DRI for the initiative above, governed by the /dri skill.
Compaction may have DROPPED that skill from your context. Before any other
action, re-invoke it now: call the Skill tool with skill "agent-teams:dri"
(argument: this initiative's id). Then recover working state from this
initiative's notes, `ateam human-list` (parked gates), and the project repo's
beads (plan and discovery beads).
EOF

HOOK_EXIT_REASON="ok"
