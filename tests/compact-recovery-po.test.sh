#!/usr/bin/env bash
# PO branch of the compact-recovery hook (agent-teams-1tzh.5, doc.go section 9).
# Drives the real ateam built from this tree. Asserts:
#   - a po-area initiative gets the PO recovery block (no DRI text);
#   - a normal initiative's output is byte-identical to main's script (opt-in).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REL=plugins/agent-teams/hooks/scripts/compact-recovery.sh
SCRIPT="$ROOT/$REL"
T=$(mktemp -d); trap 'rm -rf "$T"' EXIT

PLATFORM_OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
case "$(uname -m)" in
    x86_64) PLATFORM_ARCH=amd64 ;;
    aarch64|arm64) PLATFORM_ARCH=arm64 ;;
    *) PLATFORM_ARCH="$(uname -m)" ;;
esac
export CLAUDE_PLUGIN_ROOT="$T/plugin-root"
mkdir -p "$CLAUDE_PLUGIN_ROOT/bin"
go build -C "$ROOT" -o "$CLAUDE_PLUGIN_ROOT/bin/ateam-${PLATFORM_OS}-${PLATFORM_ARCH}" ./cmd/ateam
cp "$ROOT/plugins/agent-teams/bin/ateam" "$CLAUDE_PLUGIN_ROOT/bin/ateam"
chmod +x "$CLAUDE_PLUGIN_ROOT/bin/"*

# Baseline: the hook (with its lib/) as of the merge-base with origin/main, so a
# stale local main cannot skew it. Override with BASE_REF. Extracted into this
# test's own temp dir: nothing is ever written under plugins/.
if [ -z "${BASE_REF:-}" ]; then
    BASE_REF="$(git -C "$ROOT" merge-base HEAD origin/main 2>/dev/null || git -C "$ROOT" merge-base HEAD main)"
fi
mkdir -p "$T/base-scripts"
git -C "$ROOT" archive "$BASE_REF" plugins/agent-teams/hooks/scripts | tar -x -C "$T/base-scripts"
BASE="$T/base-scripts/$REL"

export AGENT_TEAMS_HOME="$T/ws"
mkdir -p "$AGENT_TEAMS_HOME" "$T/wt" "$T/po-home"
touch "$T/wt/.agent-teams" "$T/po-home/.agent-teams"
git -C "$AGENT_TEAMS_HOME" init -q
(cd "$AGENT_TEAMS_HOME" && bd init --prefix at --non-interactive >/dev/null)

mk() { bd -C "$AGENT_TEAMS_HOME" create --title="$1" --type=task --priority=2 --body-file="$2" >/dev/null; }

# Case 1: normal DRI initiative -> byte-identical to main's output.
printf 'problem: p\nrepo: %s\nworktree: %s\nbranch: feat/x\nteam: t\nmode: interactive\n' "$T/wt" "$T/wt" > "$T/dri.md"
mk "Normal DRI initiative" "$T/dri.md"
new=$(cd "$T/wt" && "$SCRIPT" </dev/null; echo x)
old=$(cd "$T/wt" && "$BASE" </dev/null; echo x)
[ "$new" = "$old" ] || { echo "FAIL case1: non-PO output differs from main"; diff <(printf '%s' "$old") <(printf '%s' "$new") || true; exit 1; }
printf '%s' "$new" | grep -q 'agent-teams:dri' || { echo "FAIL case1: expected DRI text"; exit 1; }

# Case 2: PO initiative -> PO block, no DRI text.
printf 'problem: po\nworktree: %s\npo-area: payments\ncharter: /abs/charter.md\nmode: bg\n' "$T/po-home" > "$T/po.md"
mk "PO: payments" "$T/po.md"
out=$(cd "$T/po-home" && "$SCRIPT" </dev/null)
printf '%s' "$out" | grep -q 'agent-teams:po' || { echo "FAIL case2: no po skill reinvoke"; echo "$out"; exit 1; }
printf '%s' "$out" | grep -q 'ateam po startup payments --charter /abs/charter.md' || { echo "FAIL case2: no startup command"; exit 1; }
printf '%s' "$out" | grep -q 'ateam mail inbox' || { echo "FAIL case2: no mail inbox"; exit 1; }
printf '%s' "$out" | grep -qE 'DRI|agent-teams:dri|/dri' && { echo "FAIL case2: DRI text in PO block"; exit 1; }

# Case 3: po-area without charter is not a PO (matches initiative.PO) -> DRI block.
printf 'problem: x\nrepo: %s\nworktree: %s/half\nbranch: b\nteam: t\nmode: interactive\npo-area: half\n' "$T/wt" "$T/wt" > "$T/half.md"
mkdir -p "$T/wt/half"
mk "Half PO" "$T/half.md"
out=$(cd "$T/wt/half" && "$SCRIPT" </dev/null)
printf '%s' "$out" | grep -q 'agent-teams:dri' || { echo "FAIL case3: po-area alone should stay DRI"; exit 1; }

echo "PASS"
