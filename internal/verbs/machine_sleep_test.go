package verbs

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/testenv"
)

// TestMain guarantees no test in this package ever shells out to the real
// `pmset -g log` (machine_sleep.go's production default for machineSleepLog).
// agent-teams-bq9y.2 put sleptBetween on every STUCK/DEAD/work-product
// elapsed-time path, so any hung_scan/hung_tick test exercising those
// without its own override would otherwise depend on THIS machine's actual
// sleep history — non-deterministic, and able to silently flip a
// fabricated [since,now] test window's classification if it happens to
// overlap a real recent sleep (and slow: a real pmset log can run to tens of
// thousands of lines). Tests that specifically want to exercise sleep
// discounting still can, via setMachineSleepLog or a direct assignment
// (restored via t.Cleanup/defer) — this only replaces the otherwise-real
// default every other test silently inherited.
//
// It also strips the inherited DSP_* variables: inside a cloud Dispatcher run
// they are set, and verbs called in-process would append fixture ops to that
// run's real outbox. Tests that need a DSP_* value use t.Setenv.
func TestMain(m *testing.M) {
	testenv.UnsetDispatcherEnv()
	machineSleepLog = func() (string, error) { return "", nil }
	cleanup := ensureStubClaudeOnPath()
	code := m.Run()
	cleanup()
	os.Exit(code)
}

// ensureStubClaudeOnPath puts a no-op "claude" executable on PATH when none is
// installed, so the reap and preflight dependency guard
// (exec.LookPath("claude")) passes on a clean CI runner. A real claude on PATH
// is left alone. Returns a cleanup func that removes the stub directory.
func ensureStubClaudeOnPath() func() {
	if _, err := exec.LookPath("claude"); err == nil {
		return func() {}
	}
	dir, err := os.MkdirTemp("", "ateam-stub-claude-")
	if err != nil {
		return func() {}
	}
	stub := filepath.Join(dir, "claude")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		os.RemoveAll(dir)
		return func() {}
	}
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() { os.RemoveAll(dir) }
}

// canned pmset -g log excerpts, shaped exactly like real samples from this
// machine (agent-teams-bq9y.1 bead notes): tab-delimited "date time zone
// KIND<TAB>message" lines. Timestamps carry a numeric zone offset.
const pmsetTwoSleeps = "" +
	"2026-08-23 22:29:56 -0500 Sleep               \tEntering Sleep state due to 'Maintenance Sleep':TCPKeepAlive=active\n" +
	"2026-08-23 22:45:50 -0500 DarkWake            \tDarkWake from Deep Idle [CDNPB]\n" +
	"2026-08-23 22:46:35 -0500 Sleep               \tEntering Sleep state due to 'Maintenance Sleep'\n" +
	"2026-08-23 23:02:10 -0500 Wake                \tDarkWake to FullWake from Deep Idle [CDNVAP] : due to Notification\n"

// includes a non-transition "Wake Requests" line between a Sleep and its
// closing DarkWake — must not be mistaken for the closing Wake event.
const pmsetWithWakeRequests = "" +
	"2026-08-23 10:00:00 -0500 Sleep               \tEntering Sleep state due to 'Maintenance Sleep'\n" +
	"2026-08-23 10:00:03 -0500 Wake Requests       \t[*process=dasd request=SleepService deltaSecs=949]\n" +
	"2026-08-23 10:15:00 -0500 DarkWake            \tDarkWake from Deep Idle [CDNP]\n"

// two "Sleep" lines with NO intervening Wake/DarkWake — a real pmset pattern
// (a retried/re-entered sleep). The first must win; the 10:00:30 line must not
// overwrite the 10:00:00 start.
const pmsetDoubleSleep = "" +
	"2026-08-23 10:00:00 -0500 Sleep \tEntering Sleep state\n" +
	"2026-08-23 10:00:30 -0500 Sleep \tEntering Sleep state (retry, no wake between)\n" +
	"2026-08-23 10:15:00 -0500 Wake \tFullWake\n"

func mustParse(t *testing.T, layout, value string) time.Time {
	t.Helper()
	tm, err := time.Parse(layout, value)
	if err != nil {
		t.Fatalf("parse %q: %v", value, err)
	}
	return tm
}

func TestSleptBetween(t *testing.T) {
	const layout = "2006-01-02 15:04:05 -0700"

	tests := []struct {
		name        string
		log         string
		start, end  string
		wantSeconds float64
	}{
		{
			name:        "multiple sleeps fully inside window",
			log:         pmsetTwoSleeps,
			start:       "2026-08-23 22:00:00 -0500",
			end:         "2026-08-23 23:30:00 -0500",
			wantSeconds: (15*60 + 54) + (15*60 + 35), // 22:29:56-22:45:50 + 22:46:35-23:02:10
		},
		{
			name:        "window straddles the left edge of a sleep interval",
			log:         pmsetTwoSleeps,
			start:       "2026-08-23 22:40:00 -0500",
			end:         "2026-08-23 22:46:00 -0500",
			wantSeconds: 5*60 + 50, // clipped: 22:40:00-22:45:50 only; window ends before the next sleep starts (22:46:35)
		},
		{
			name:        "window straddles the right edge of a sleep interval",
			log:         pmsetTwoSleeps,
			start:       "2026-08-23 22:50:00 -0500",
			end:         "2026-08-23 22:55:00 -0500",
			wantSeconds: 5 * 60, // clipped: 22:50:00-22:55:00, all inside the second sleep
		},
		{
			name:        "fully awake window before any sleep",
			log:         pmsetTwoSleeps,
			start:       "2026-08-23 20:00:00 -0500",
			end:         "2026-08-23 21:00:00 -0500",
			wantSeconds: 0,
		},
		{
			name:        "empty pmset text",
			log:         "",
			start:       "2026-08-23 20:00:00 -0500",
			end:         "2026-08-23 21:00:00 -0500",
			wantSeconds: 0,
		},
		{
			name:        "garbled pmset text",
			log:         "not a pmset log\nrandom garbage\n\t\tmore garbage\n",
			start:       "2026-08-23 20:00:00 -0500",
			end:         "2026-08-23 21:00:00 -0500",
			wantSeconds: 0,
		},
		{
			name:        "Wake Requests line does not close the interval early",
			log:         pmsetWithWakeRequests,
			start:       "2026-08-23 09:00:00 -0500",
			end:         "2026-08-23 11:00:00 -0500",
			wantSeconds: 15 * 60, // 10:00:00-10:15:00, closed by DarkWake not Wake Requests
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			restore := setMachineSleepLog(t, tc.log)
			defer restore()

			start := mustParse(t, layout, tc.start)
			end := mustParse(t, layout, tc.end)

			got := sleptBetween(start, end)
			want := time.Duration(tc.wantSeconds) * time.Second
			if got != want {
				t.Errorf("sleptBetween(%s, %s) = %s, want %s", tc.start, tc.end, got, want)
			}
		})
	}
}

// TestSleptBetween_BackToBackSleep verifies consecutive "Sleep" lines with no
// intervening Wake/DarkWake keep the EARLIEST start rather than the later one
// overwriting it — otherwise the gap between them is dropped and sleep is
// undercounted (biasing toward a false "still hung").
func TestSleptBetween_BackToBackSleep(t *testing.T) {
	const layout = "2006-01-02 15:04:05 -0700"
	restore := setMachineSleepLog(t, pmsetDoubleSleep)
	defer restore()

	start := mustParse(t, layout, "2026-08-23 09:00:00 -0500")
	end := mustParse(t, layout, "2026-08-23 11:00:00 -0500")
	// 10:00:00 (first Sleep) -> 10:15:00 (Wake) = 15m. If the 10:00:30 retry
	// overwrote the start it would be 870s, not 900s.
	if got, want := sleptBetween(start, end), 15*time.Minute; got != want {
		t.Errorf("sleptBetween back-to-back Sleep = %s, want %s", got, want)
	}
}

// TestSleptBetween_SourceError proves the fail-safe path: any error from the
// injected source seam yields zero, never a propagated error or panic.
func TestSleptBetween_SourceError(t *testing.T) {
	prev := machineSleepLog
	machineSleepLog = func() (string, error) { return "", errors.New("pmset: command not found") }
	defer func() { machineSleepLog = prev }()

	start := time.Now().Add(-time.Hour)
	end := time.Now()
	if got := sleptBetween(start, end); got != 0 {
		t.Errorf("sleptBetween with source error = %s, want 0", got)
	}
}

// TestSleptBetween_DegenerateWindow proves end<=start returns 0 without
// touching the source seam at all.
func TestSleptBetween_DegenerateWindow(t *testing.T) {
	prev := machineSleepLog
	called := false
	machineSleepLog = func() (string, error) {
		called = true
		return "", nil
	}
	defer func() { machineSleepLog = prev }()

	now := time.Now()
	if got := sleptBetween(now, now); got != 0 {
		t.Errorf("sleptBetween(now, now) = %s, want 0", got)
	}
	if got := sleptBetween(now, now.Add(-time.Minute)); got != 0 {
		t.Errorf("sleptBetween(now, earlier) = %s, want 0", got)
	}
	if called {
		t.Error("sleptBetween should short-circuit on a degenerate window without calling the source seam")
	}
}

// setMachineSleepLog swaps the package-var source seam for the duration of a
// subtest and returns a restore func.
func setMachineSleepLog(t *testing.T, text string) func() {
	t.Helper()
	prev := machineSleepLog
	machineSleepLog = func() (string, error) { return text, nil }
	return func() { machineSleepLog = prev }
}

// fakeSleepIntervalLog renders a minimal pmset -g log excerpt containing
// exactly one Sleep/Wake pair spanning [start, end) — shaped like the real
// tab-delimited "date time zone KIND<TAB>message" lines parsePmsetSleepLog
// expects (see pmsetTwoSleeps above for a fuller real-sample excerpt).
// Shared by hung_scan_test.go / hung_workproduct_test.go's machine-sleep
// disambiguation tests (agent-teams-bq9y.2) so each builds its own covering
// window without duplicating the format details.
func fakeSleepIntervalLog(start, end time.Time) string {
	return start.Format(pmsetTimestampLayout) + " Sleep\tsimulated sleep\n" +
		end.Format(pmsetTimestampLayout) + " Wake\tsimulated wake\n"
}
