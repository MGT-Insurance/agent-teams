package cost

import (
	"os"
	"path/filepath"
	"testing"
)

func writeSessionFixture(t *testing.T) (projectDir, sessionID string) {
	t.Helper()
	projectDir = t.TempDir()
	sessionID = "aaaabbbb-0000-1111-2222-333344445555"
	if err := os.MkdirAll(filepath.Join(projectDir, sessionID, "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	main := `{"type":"assistant","timestamp":"2026-06-30T15:00:00.000Z","message":{"id":"m1","role":"assistant","model":"claude-opus-4-7","usage":{"input_tokens":10,"output_tokens":20},"content":[{"type":"tool_use"}]}}
{"type":"assistant","timestamp":"2026-06-30T15:00:00.000Z","message":{"id":"m1","role":"assistant","model":"claude-opus-4-7","usage":{"input_tokens":10,"output_tokens":20},"content":[{"type":"tool_use"}]}}
`
	sub := `{"type":"assistant","timestamp":"2026-06-30T15:10:00.000Z","message":{"id":"m2","role":"assistant","model":"claude-opus-4-7","usage":{"input_tokens":1,"output_tokens":2},"content":[{"type":"text"}]}}
`
	if err := os.WriteFile(filepath.Join(projectDir, sessionID+".jsonl"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectDir, sessionID, "subagents", "agent-x.jsonl"), []byte(sub), 0o644); err != nil {
		t.Fatal(err)
	}
	return projectDir, sessionID
}

func TestCollectSessionUsage(t *testing.T) {
	projectDir, id := writeSessionFixture(t)
	acc := map[string]*TokenUsage{}
	if err := CollectSessionUsage(projectDir, id, acc, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	u := acc["claude-opus-4-7"]
	if u == nil || u.InputTokens != 11 || u.OutputTokens != 22 {
		t.Fatalf("usage = %+v, want input 11 output 22 (duplicate m1 line counted once)", u)
	}
}

func TestScanSessionTimeline(t *testing.T) {
	projectDir, id := writeSessionFixture(t)
	var tl Timeline
	if err := ScanSessionTimeline(projectDir, id, &tl, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if tl.NTurns != 2 || tl.ToolCallCount != 1 {
		t.Fatalf("turns=%d tools=%d, want 2 and 1", tl.NTurns, tl.ToolCallCount)
	}
	if got := tl.End.Sub(tl.Start).Minutes(); got != 10 {
		t.Fatalf("span = %v min, want 10", got)
	}
}
