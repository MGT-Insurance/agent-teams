package verbs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const dialogPane = "Do you want to proceed?\n 1. Yes\n 2. No\nClaude Code will automatically block this request in 100s"

// paneDiag makes the Diag seam answer tmux capture-pane with pane (or err) and
// fail every other probe, like the default hermetic seam.
func paneDiag(e *cbEnv, pane func() (string, error)) {
	e.common.Diag = func(_ context.Context, name string, args ...string) (string, error) {
		if name == "tmux" && len(args) > 0 && args[0] == "capture-pane" {
			return pane()
		}
		return "", errors.New("diag disabled in test")
	}
}

func TestCloudBootDialogHoldsWaitingLead(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 2
	paneDiag(e, func() (string, error) { return dialogPane, nil })
	// Ten waiting polls with a dialog never park; then the initiative closes.
	e.leadSeq("sid-1", "waiting")
	e.closeAt = 12
	if err := e.start(); err != nil {
		t.Fatalf("err = %v, want nil (closed, never parked)", err)
	}
	if !strings.Contains(e.ctx.Stderr.(interface{ String() string }).String(), "permission-dialog-hold") {
		t.Error("stderr missing permission-dialog-hold line")
	}
}

func TestCloudBootWaitingWithoutDialogParks(t *testing.T) {
	e := newCBEnv(t)
	paneDiag(e, func() (string, error) { return "just a prompt\n>", nil })
	e.leadSeq("sid-1", "waiting")
	wantExit(t, e.start(), cloudBootParkExit)
	if e.pollN != 3 {
		t.Errorf("polls = %d, want 3", e.pollN)
	}
}

func TestCloudBootPaneCaptureFailureFallsBack(t *testing.T) {
	e := newCBEnv(t)
	paneDiag(e, func() (string, error) { return "", errors.New("no tmux") })
	e.leadSeq("sid-1", "waiting")
	wantExit(t, e.start(), cloudBootParkExit)
	if e.pollN != 3 {
		t.Errorf("polls = %d, want 3", e.pollN)
	}
}

func TestCloudBootDialogHoldIsBounded(t *testing.T) {
	e := newCBEnv(t)
	e.common.Stall = 24 * time.Hour
	paneDiag(e, func() (string, error) { return dialogPane, nil })
	e.leadSeq("sid-1", "waiting")
	wantExit(t, e.start(), cloudBootParkExit)
	// Held for the 6 minute bound (360 one-second polls), then 3 idle polls park.
	if e.pollN < 360 || e.pollN > 370 {
		t.Errorf("polls = %d, want about 363 (6m hold + 3 idle polls)", e.pollN)
	}
}

func TestCloudBootDialogDoesNotAffectBusyOrShell(t *testing.T) {
	for _, st := range []string{"busy", "shell"} {
		e := newCBEnv(t)
		captures := 0
		paneDiag(e, func() (string, error) { captures++; return dialogPane, nil })
		e.leadSeq("sid-1", st)
		e.closeAt = 6
		if err := e.start(); err != nil {
			t.Fatalf("%s: err = %v, want nil", st, err)
		}
		if captures != 0 {
			t.Errorf("%s: pane captured %d times, want 0 (only waiting checks the pane)", st, captures)
		}
	}
}
