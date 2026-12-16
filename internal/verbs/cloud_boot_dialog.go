package verbs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
)

// cloudBootDialogHoldMax bounds how long one continuous permission dialog
// holds the idle park. Claude Code auto-blocks such a dialog after about two
// minutes, so a dialog still showing after this long is not the usual case and
// the normal park rules (idle count, stall park) take over again.
const cloudBootDialogHoldMax = 6 * time.Minute

// cloudBootDialogMarkers are substrings of the pane text that identify a
// Claude Code permission dialog.
var cloudBootDialogMarkers = []string{
	"Do you want to proceed?",
	"automatically block this request",
}

// permissionDialogShowing reports whether the lead's tmux pane shows a
// permission dialog. It captures through the Diag seam and is fail-soft: a
// capture error reads as "no dialog", so the old idle behaviour applies.
// It never sends keystrokes: a safety dialog is never auto-answered.
func (c *cloudBootCommon) permissionDialogShowing() bool {
	run := c.Diag
	if run == nil {
		run = runDiagBounded
	}
	out, err := run(context.Background(), "tmux", "capture-pane", "-p", "-t", cloudBootTmuxName)
	if err != nil {
		return false
	}
	for _, m := range cloudBootDialogMarkers {
		if strings.Contains(out, m) {
			return true
		}
	}
	return false
}

// dialogHold tracks one continuous permission dialog across polls.
type dialogHold struct {
	since time.Time // zero when no dialog was showing on the last check
}

// holds reports whether a waiting lead should be held out of the idle count
// this poll. Call it only for a lead whose status is "waiting".
func (h *dialogHold) holds(ctx *cli.Context, c *cloudBootCommon, now time.Time) bool {
	if !c.permissionDialogShowing() {
		h.since = time.Time{}
		return false
	}
	if h.since.IsZero() {
		h.since = now
	}
	held := now.Sub(h.since)
	if held > cloudBootDialogHoldMax {
		fmt.Fprintf(ctx.Stderr, "cloud-boot: permission-dialog-hold released after %s (bound %s)\n",
			held.Round(time.Second), cloudBootDialogHoldMax)
		return false
	}
	fmt.Fprintf(ctx.Stderr, "cloud-boot: permission-dialog-hold held=%s\n", held.Round(time.Second))
	return true
}

// reset clears the tracked dialog (the lead is no longer waiting).
func (h *dialogHold) reset() { h.since = time.Time{} }
