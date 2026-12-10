package verbs

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
)

var clockTestNow = time.Date(2026, 12, 10, 19, 42, 10, 0, time.UTC)

// clockEnv isolates the environment the clock line reads: HOME for the
// transcript lookup, the hung tunables, the cloud variables, and PATH.
func clockEnv(t *testing.T) (home string) {
	t.Helper()
	userHome := t.TempDir()
	t.Setenv("HOME", userHome)
	for _, k := range []string{envHungStuckThreshold, envHungWorkProductAlertThreshold, cloudBootStallEnv, "DSP_BEAD", "DSP_SUP"} {
		t.Setenv(k, "")
	}
	return t.TempDir()
}

func writeClockTranscript(t *testing.T, sid, first string) {
	t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), ".claude", "projects", "-some-slug")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"summary","summary":"no timestamp here"}` + "\n" +
		`{"type":"user","timestamp":"` + first + `"}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-10T19:40:00.000Z"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, sid+".jsonl"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeClockHungState(t *testing.T, home, body string) {
	t.Helper()
	dir := filepath.Join(home, stewardDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, hungStateFileName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHookScanClockLineNormal(t *testing.T) {
	home := clockEnv(t)
	writeClockTranscript(t, "sess-1", "2026-12-10T16:32:00.000Z")
	writeClockHungState(t, home, `{"at-1":{"stuck_since":"","wp_last_progress_at":"2026-12-10T19:28:00Z"}}`)

	got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "sess-1")
	want := "clock: now=2026-12-10T19:42Z session_elapsed=3h10m last_progress=14m stuck_after=2h progress_alert_after=4h"
	if got != want {
		t.Errorf("clock line:\n got %q\nwant %q", got, want)
	}
}

func TestHookScanClockLineUnknownFallbacks(t *testing.T) {
	home := clockEnv(t)
	// No hung-state file, no transcript, empty session id (steward form).
	got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "steward", "")
	want := "clock: now=2026-12-10T19:42Z session_elapsed=unknown last_progress=unknown stuck_after=2h progress_alert_after=4h"
	if got != want {
		t.Errorf("clock line:\n got %q\nwant %q", got, want)
	}

	// Corrupt hung-state and an id with no anchor also read as unknown.
	writeClockHungState(t, home, `{not json`)
	if got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "nosuch"); !strings.Contains(got, "last_progress=unknown") || !strings.Contains(got, "session_elapsed=unknown") {
		t.Errorf("corrupt state: %q", got)
	}
	writeClockHungState(t, home, `{"other":{"wp_last_progress_at":"2026-12-10T19:28:00Z"}}`)
	if got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", ""); !strings.Contains(got, "last_progress=unknown") {
		t.Errorf("no anchor for id: %q", got)
	}
	writeClockHungState(t, home, `{"at-1":{"stuck_since":"2026-12-10T10:00:00Z"}}`)
	if got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", ""); !strings.Contains(got, "last_progress=unknown") {
		t.Errorf("anchor without wp_last_progress_at: %q", got)
	}
}

func TestHookScanClockLineNonDefaultHungConfig(t *testing.T) {
	home := clockEnv(t)
	cfg := `{"stuck_threshold":"3h","workproduct_alert_threshold":"5h30m"}`
	if err := os.WriteFile(filepath.Join(home, hungConfigFileName), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "")
	if !strings.HasSuffix(got, "stuck_after=3h progress_alert_after=5h30m") {
		t.Errorf("file config not reflected: %q", got)
	}

	// The environment outranks the file, as in loadHungConfig.
	t.Setenv(envHungStuckThreshold, "45m")
	got = hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "")
	if !strings.HasSuffix(got, "stuck_after=45m progress_alert_after=5h30m") {
		t.Errorf("env override not reflected: %q", got)
	}
}

func TestHookScanClockLineCloudRun(t *testing.T) {
	home := clockEnv(t)
	t.Setenv("DSP_BEAD", "dsp-run1")
	t.Setenv("DSP_SUP", t.TempDir())

	got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "")
	if !strings.HasSuffix(got, " progress_alert_after=4h cloud_park_after=1h30m") {
		t.Errorf("cloud default stall: %q", got)
	}

	t.Setenv(cloudBootStallEnv, "45m")
	got = hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "")
	if !strings.HasSuffix(got, " cloud_park_after=45m") {
		t.Errorf("cloud env stall: %q", got)
	}

	t.Setenv(cloudBootStallEnv, "garbage")
	got = hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "")
	if !strings.HasSuffix(got, " cloud_park_after=1h30m") {
		t.Errorf("cloud invalid stall falls back to default: %q", got)
	}
}

func TestHookScanClockLineNonCloudRunHasNoCloudField(t *testing.T) {
	home := clockEnv(t)
	got := hookScanClockLine(&cli.Context{Home: home}, clockTestNow, "at-1", "")
	if strings.Contains(got, "cloud_park_after") {
		t.Errorf("non-cloud line carries a cloud field: %q", got)
	}
}

func TestFormatClockDuration(t *testing.T) {
	for _, tc := range []struct {
		in   time.Duration
		want string
	}{
		{0, "0m"},
		{-5 * time.Minute, "0m"},
		{29 * time.Second, "0m"},
		{31 * time.Second, "1m"},
		{14 * time.Minute, "14m"},
		{2 * time.Hour, "2h"},
		{90 * time.Minute, "1h30m"},
		{3*time.Hour + 10*time.Minute + 20*time.Second, "3h10m"},
		{30 * time.Hour, "30h"},
	} {
		if got := formatClockDuration(tc.in); got != tc.want {
			t.Errorf("formatClockDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestHookScanClockRunsNoSubprocess puts git and bd shims first on PATH and
// proves the clock path, including the full hook-scan fast path, runs
// neither. The fast path itself makes no bd call, so any marker is the clock's.
func TestHookScanClockRunsNoSubprocess(t *testing.T) {
	home := clockEnv(t)
	writeClockTranscript(t, "sess-1", "2026-12-10T16:32:00.000Z")

	shims := t.TempDir()
	marker := filepath.Join(shims, "ran")
	script := "#!/bin/sh\necho \"$0 $*\" >> " + marker + "\n"
	for _, name := range []string{"git", "bd"} {
		if err := os.WriteFile(filepath.Join(shims, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", shims+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx := &cli.Context{Home: home, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}
	writeHookScanCache(ctx, "sess-1", hookScanCacheEntry{ID: "at-1", CheckedAt: clockTestNow.Add(-time.Minute), Trusted: true})

	c := &hookScanKong{Path: "/some/path", SessionID: "sess-1", Now: func() time.Time { return clockTestNow }}
	if err := c.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := "id: at-1\nunread: 0\nclock: now=2026-12-10T19:42Z session_elapsed=3h10m last_progress=unknown stuck_after=2h progress_alert_after=4h\n"
	if got := ctx.Stdout.(*bytes.Buffer).String(); got != want {
		t.Errorf("hook-scan output:\n got %q\nwant %q", got, want)
	}
	if data, err := os.ReadFile(marker); err == nil {
		t.Errorf("a subprocess ran on the clock path: %s", data)
	}
}
