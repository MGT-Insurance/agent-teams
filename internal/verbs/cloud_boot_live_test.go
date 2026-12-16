package verbs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCloudBootBusyHelperNeverParks(t *testing.T) {
	e := newCBEnv(t)
	e.common.Live = func(string, string, time.Time) (cloudLive, error) { return cloudLive{HelpersBusy: 1}, nil }
	e.leadSeq("sid-1", "waiting")
	e.closeAt = 30
	if err := e.start(); err != nil {
		t.Fatalf("err = %v, want nil (closed, never parked)", err)
	}
	if !strings.Contains(e.stderr(), "helpers_busy=1") {
		t.Errorf("poll line missing helpers_busy=1:\n%s", e.stderr())
	}
}

func TestCloudBootRecentActivityNeverParks(t *testing.T) {
	e := newCBEnv(t)
	e.common.Stall = 24 * time.Hour
	e.common.Live = func(string, string, time.Time) (cloudLive, error) {
		return cloudLive{NewestWrite: e.common.Now().Add(-100 * time.Second)}, nil
	}
	e.leadSeq("sid-1", "waiting")
	e.closeAt = 30
	if err := e.start(); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if !strings.Contains(e.stderr(), "recent_activity_age=1m40s") {
		t.Errorf("poll line missing recent_activity_age:\n%s", e.stderr())
	}
}

func TestCloudBootParksThreePollsAfterQuiet(t *testing.T) {
	e := newCBEnv(t)
	e.common.Stall = 24 * time.Hour
	var quietAt time.Time
	e.common.Live = func(string, string, time.Time) (cloudLive, error) {
		now := e.common.Now()
		if now.Before(quietAt) {
			return cloudLive{HelpersBusy: 1, NewestWrite: now}, nil
		}
		// Quiet: last write was exactly at quietAt.
		return cloudLive{NewestWrite: quietAt}, nil
	}
	quietAt = e.common.Now().Add(10 * time.Second)
	e.leadSeq("sid-1", "waiting")
	wantExit(t, e.start(), cloudBootParkExit)
	// Writes stop at t=10s; 120s of recency, then 3 idle polls: poll 133.
	if e.pollN < 130 || e.pollN > 136 {
		t.Errorf("polls = %d, want about 133", e.pollN)
	}
}

func TestCloudBootLiveSeamErrorFailsSoft(t *testing.T) {
	e := newCBEnv(t)
	e.common.Live = func(string, string, time.Time) (cloudLive, error) { return cloudLive{}, errors.New("boom") }
	e.leadSeq("sid-1", "waiting")
	wantExit(t, e.start(), cloudBootParkExit)
	if e.pollN != 3 {
		t.Errorf("polls = %d, want 3", e.pollN)
	}
	if !strings.Contains(e.stderr(), "live-work read: boom") {
		t.Error("stderr missing live-work error line")
	}
}

func TestCloudBootStallParkStillFiresWithLiveHelper(t *testing.T) {
	e := newCBEnv(t)
	e.common.Stall = 10 * time.Minute
	e.common.Live = func(string, string, time.Time) (cloudLive, error) { return cloudLive{HelpersBusy: 1}, nil }
	e.common.Activity = func(string, string) cloudActivity { return cloudActivity{} }
	e.leadSeq("sid-1", "waiting")
	wantExit(t, e.start(), cloudBootParkExit)
	if !strings.Contains(e.stderr(), "reason=stall-park") {
		t.Errorf("want stall-park exit:\n%s", e.stderr())
	}
}

// --- default reader against real files ---

func writeLiveFile(t *testing.T, path, body string, mtime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

const (
	recEndTurn = `{"type":"assistant","message":{"stop_reason":"end_turn","content":[{"type":"text","text":"done"}]}}` + "\n"
	recToolUse = `{"type":"assistant","message":{"stop_reason":"tool_use","content":[{"type":"tool_use"}]}}` + "\n"
	recUser    = `{"type":"user","message":{"content":"hi"}}` + "\n"
	recAPIReq  = `{"type":"api-request","x":1}` + "\n"
	recQueue   = `{"type":"queue-operation"}` + "\n"
)

func TestTranscriptEndsMidTurn(t *testing.T) {
	big := strings.Repeat("x", cloudBootTranscriptTailBytes+10)
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"end_turn", recUser + recEndTurn, false},
		{"tool_use", recUser + recToolUse, true},
		{"last is user", recEndTurn + recUser, true},
		{"non-message after end_turn", recEndTurn + recAPIReq + recQueue, false},
		{"non-message after tool_use", recToolUse + recQueue, true},
		{"malformed last line skipped", recEndTurn + "{not json\n", false},
		{"oversized last record", recEndTurn + `{"type":"assistant","message":{"content":"` + big + `"}}` + "\n", true},
		{"empty", "", false},
		{"only non-message", recAPIReq, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "agent-1.jsonl")
			writeLiveFile(t, p, tc.body, time.Now())
			if got := transcriptEndsMidTurn(p); got != tc.want {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	if transcriptEndsMidTurn(filepath.Join(t.TempDir(), "missing.jsonl")) {
		t.Error("missing file counted as busy")
	}
}

func TestDefaultCloudLiveHelpers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd, sid := "/work/run", "sid-9"
	files := cloudActivityFiles(cwd, sid)
	subs := filepath.Dir(files.Lead)
	subs = filepath.Join(subs, sid, "subagents")
	start := time.Now()
	writeLiveFile(t, filepath.Join(subs, "agent-new.jsonl"), recUser+recToolUse, start.Add(time.Second))
	writeLiveFile(t, filepath.Join(subs, "agent-done.jsonl"), recUser+recEndTurn, start.Add(time.Second))
	writeLiveFile(t, filepath.Join(subs, "agent-old.jsonl"), recUser+recToolUse, start.Add(-time.Hour))
	writeLiveFile(t, filepath.Join(subs, "agent-new.meta.json"), "{}", start.Add(time.Second))

	live, err := defaultCloudLive(cwd, sid, start)
	if err != nil {
		t.Fatal(err)
	}
	if live.HelpersBusy != 1 {
		t.Errorf("HelpersBusy = %d, want 1 (only the post-start mid-turn helper)", live.HelpersBusy)
	}
	if live.NewestWrite.Before(start) {
		t.Errorf("NewestWrite = %v, want >= start", live.NewestWrite)
	}
}
