package verbs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func snapFS(now time.Time) cloudParkFS {
	return cloudParkFS{
		HomeDir: func() (string, error) { return "/home/x", nil },
		ReadFile: func(p string) ([]byte, error) {
			switch {
			case strings.HasSuffix(p, "/sessions/1.json"):
				return []byte(`{"pid":1,"status":"waiting","statusUpdatedAt":1700000000123}`), nil
			case strings.HasSuffix(p, "sid-1.jsonl"):
				return []byte("{\"type\":\"user\"}\n{\"type\":\"assistant\"}\n\n{\"type\":\"system\"}\nnot json\n"), nil
			}
			return nil, errors.New("no such file")
		},
		Glob: func(string) ([]string, error) { return []string{"/a.jsonl", "/b.jsonl", "/c.jsonl"}, nil },
		ModTime: func(p string) (time.Time, error) {
			if p == "/a.jsonl" {
				return now.Add(-time.Hour), nil
			}
			return now.Add(-10 * time.Second), nil
		},
	}
}

func TestCloudBootParkSnapshotIdlePark(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 2
	e.common.ParkFS = snapFS(e.common.Now())
	e.common.Diag = func(_ context.Context, name string, args ...string) (string, error) {
		switch name {
		case "tmux":
			return "line1\nline2 prompt\n", nil
		case "ps":
			return "claude --resume sid-1\n", nil
		case "claude":
			if len(args) > 0 && args[0] == "agents" {
				return `[{"sessionId":"sid-1","status":"waiting"}]`, nil
			}
			return "9.9.9 (Claude Code)\n", nil
		}
		return "", errors.New("unexpected " + name)
	}
	e.leadSeq("sid-1", "waiting", "waiting", "waiting")
	wantExit(t, e.start(), cloudBootParkExit)
	log := e.stderr()
	for _, want := range []string{
		"cloud-boot: park-snapshot reason=idle-park lead_status=waiting",
		"statusUpdatedAt=1700000000123",
		`session file /home/x/.claude/sessions/1.json: {"pid":1`,
		"line2 prompt",
		"lead args: claude --resume sid-1",
		"claude version: 9.9.9",
		`claude agents --json: [{"sessionId":"sid-1","status":"waiting"}]`,
		"last record types: assistant,system,?",
		"total=3 busy=2",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("snapshot missing %q:\n%s", want, log)
		}
	}
	if n := strings.Count(log, "park-snapshot reason=idle-park"); n != 1 {
		t.Errorf("idle-park snapshot blocks = %d, want 1", n)
	}
	// Snapshot precedes the exit line.
	if strings.LastIndex(log, "park-snapshot") > strings.Index(log, "cloud-boot: exit ") {
		t.Errorf("snapshot logged after exit line")
	}
}

func TestCloudBootParkSnapshotFailSoft(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 2
	e.common.ParkFS = cloudParkFS{
		HomeDir:  func() (string, error) { return "/h", nil },
		ReadFile: func(string) ([]byte, error) { return nil, errors.New("read boom") },
		Glob:     func(string) ([]string, error) { return nil, errors.New("glob boom") },
	}
	// default test Diag errors for every command.
	e.leadSeq("sid-1", "idle", "idle", "idle")
	wantExit(t, e.start(), cloudBootParkExit)
	log := e.stderr()
	for _, want := range []string{"park-snapshot reason=idle-park", "read boom", "pane: capture failed", "ps failed", "claude version: failed", "claude agents --json: failed", "glob boom"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q:\n%s", want, log)
		}
	}
	if e.calls("kill-session") != 1 {
		t.Errorf("kill-session calls = %d, want 1", e.calls("kill-session"))
	}
}

func TestCloudBootParkSnapshotPanicDoesNotBlockPark(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 2
	e.common.ParkFS = cloudParkFS{HomeDir: func() (string, error) { panic("kaboom") }}
	e.leadSeq("sid-1", "idle", "idle", "idle")
	wantExit(t, e.start(), cloudBootParkExit)
	if !strings.Contains(e.stderr(), "park-snapshot: aborted: kaboom") || e.calls("kill-session") != 1 {
		t.Errorf("log:\n%s", e.stderr())
	}
}

func TestCloudBootParkSnapshotBoundsPane(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 2
	e.common.Diag = func(_ context.Context, name string, _ ...string) (string, error) {
		if name == "tmux" {
			return strings.Repeat("x", 3000) + "\n" + strings.Repeat("y", 3000), nil
		}
		return "", errors.New("n/a")
	}
	e.leadSeq("sid-1", "idle", "idle", "idle")
	wantExit(t, e.start(), cloudBootParkExit)
	if strings.Contains(e.stderr(), strings.Repeat("x", 3000)) || !strings.Contains(e.stderr(), strings.Repeat("y", 3000)) {
		t.Errorf("pane not tail-bounded")
	}
}

func TestCloudBootParkSnapshotStallPark(t *testing.T) {
	e := newCBEnv(t)
	e.common.Poll = time.Minute
	e.common.Stall = 90 * time.Minute
	e.common.Activity = func(string, string) cloudActivity {
		return cloudActivity{Transcript: e.common.Now().Add(-5 * time.Hour)}
	}
	e.closeAt = 200
	e.leadSeq("sid-1", "busy")
	wantExit(t, e.start(), cloudBootParkExit)
	if !strings.Contains(e.stderr(), "park-snapshot reason=stall-park lead_status=busy") {
		t.Errorf("missing stall snapshot:\n%s", e.stderr())
	}
}

func firstNonBusyCount(e *cbEnv) int {
	return strings.Count(e.stderr(), "park-snapshot reason=first-non-busy")
}

func TestCloudBootFirstNonBusySnapshotOnceOnIdle(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 100
	e.common.ParkFS = snapFS(e.common.Now())
	e.leadSeq("sid-1", "busy", "shell", "idle", "waiting", "idle")
	e.closeAt = 7
	_ = e.start()
	if n := firstNonBusyCount(e); n != 1 {
		t.Errorf("first-non-busy blocks = %d, want 1:\n%s", n, e.stderr())
	}
	if !strings.Contains(e.stderr(), "reason=first-non-busy lead_status=idle") {
		t.Errorf("snapshot should fire on first idle poll:\n%s", e.stderr())
	}
}

func TestCloudBootFirstNonBusySnapshotSkipsBusyAndShell(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 100
	e.leadSeq("sid-1", "busy", "shell", "busy")
	e.closeAt = 5
	_ = e.start()
	if n := firstNonBusyCount(e); n != 0 {
		t.Errorf("first-non-busy blocks = %d, want 0", n)
	}
}

func TestCloudBootFirstNonBusySnapshotFailSoft(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 100
	e.common.ParkFS = cloudParkFS{HomeDir: func() (string, error) { panic("kaboom") }}
	e.leadSeq("sid-1", "idle", "idle")
	e.closeAt = 4
	if err := e.start(); err != nil {
		t.Errorf("start failed after snapshot panic: %v", err)
	}
	if !strings.Contains(e.stderr(), "park-snapshot: aborted: kaboom") || firstNonBusyCount(e) != 0 {
		t.Errorf("log:\n%s", e.stderr())
	}
}
