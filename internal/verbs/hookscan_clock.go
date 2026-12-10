// hookscan_clock.go renders the clock line that `ateam hook-scan` prints right
// after its unread line. It reads files only: no git, no bd, no network. A
// missing or unreadable source prints "unknown" for that field and never
// fails or delays hook-scan.
package verbs

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
)

// hookScanClockSessionScanBytes bounds how much of a transcript's head the
// session-start lookup reads.
const hookScanClockSessionScanBytes = 64 * 1024

// hookScanClockLine returns the frozen clock line, without a trailing
// newline. The format is:
//
//	clock: now=<UTC RFC3339 to the minute> session_elapsed=<dur|unknown> last_progress=<dur|unknown> stuck_after=<dur> progress_alert_after=<dur>[ cloud_park_after=<dur>]
//
// Durations use a compact form rounded to the minute: "0m", "14m", "2h",
// "3h10m", "1h30m". Fields, in order:
//
//   - now: the injected clock, in UTC, as 2006-01-02T15:04Z.
//   - session_elapsed: now minus the timestamp of the first record in the
//     session transcript, found at ~/.claude/projects/*/<sessionID>.jsonl.
//     "unknown" when sessionID is empty (the steward form) or the transcript
//     is missing, unreadable, or holds no timestamp in its first
//     hookScanClockSessionScanBytes bytes.
//   - last_progress: now minus the wp_last_progress_at anchor that the relay's
//     hung tick persists for initiative id in <home>/steward/hung-state.json.
//     "unknown" when the file, the id's anchor, or the value is missing or
//     unparsable.
//   - stuck_after, progress_alert_after: the resolved stuck threshold and
//     work-product alert threshold (environment, then hung-config.json, then
//     the compiled default). They are resolved from files and the environment
//     without writing the package-level tunables, so the call is safe beside
//     the relay's goroutine in tests.
//   - cloud_park_after: present only on a Dispatcher run (DSP_BEAD set). It is
//     the stall duration after which cloud-boot parks the run: the value of
//     ATEAM_CLOUD_BOOT_STALL when it holds a positive duration, otherwise the
//     cloud-boot default. An explicit --stall flag on cloud-boot is not
//     visible here.
//
// A negative duration (an anchor or transcript stamped in the future) prints
// as "0m".
func hookScanClockLine(ctx *cli.Context, now time.Time, id, sessionID string) string {
	var b strings.Builder
	b.WriteString("clock: now=")
	b.WriteString(now.UTC().Format("2006-01-02T15:04Z"))

	b.WriteString(" session_elapsed=")
	if start, ok := hookScanSessionStart(sessionID); ok {
		b.WriteString(formatClockDuration(now.Sub(start)))
	} else {
		b.WriteString("unknown")
	}

	b.WriteString(" last_progress=")
	if at, ok := hookScanLastProgress(ctx, id); ok {
		b.WriteString(formatClockDuration(now.Sub(at)))
	} else {
		b.WriteString("unknown")
	}

	file := readHungConfigFile(io.Discard, ctx.Home)
	stuck := resolveHungDuration(io.Discard, envHungStuckThreshold, "stuck_threshold", file.StuckThreshold, defaultHungStuckThreshold)
	alert := resolveHungDuration(io.Discard, envHungWorkProductAlertThreshold, "workproduct_alert_threshold", file.WorkProductAlertThreshold, defaultHungWorkProductAlertThreshold)
	fmt.Fprintf(&b, " stuck_after=%s progress_alert_after=%s", formatClockDuration(stuck), formatClockDuration(alert))

	if _, _, ok := dispatcherRun(); ok {
		fmt.Fprintf(&b, " cloud_park_after=%s", formatClockDuration(resolveCloudBootStall(os.Getenv(cloudBootStallEnv))))
	}
	return b.String()
}

// formatClockDuration renders d rounded to the nearest minute as "14m", "2h",
// or "3h10m". Negative values render as "0m".
func formatClockDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	mins := int(d.Round(time.Minute) / time.Minute)
	h, m := mins/60, mins%60
	switch {
	case h == 0:
		return fmt.Sprintf("%dm", m)
	case m == 0:
		return fmt.Sprintf("%dh", h)
	default:
		return fmt.Sprintf("%dh%dm", h, m)
	}
}

// hookScanLastProgress returns the work-product progress anchor for id from
// the hung tick's state file.
func hookScanLastProgress(ctx *cli.Context, id string) (time.Time, bool) {
	if id == "" || ctx.Home == "" {
		return time.Time{}, false
	}
	anchor, ok := loadHungState(hungStatePath(ctx))[id]
	if !ok {
		return time.Time{}, false
	}
	return parseTimeOK(anchor.WorkProductLastProgressAt)
}

// hookScanSessionStart returns the timestamp of the first timestamped record
// in the transcript of sessionID.
func hookScanSessionStart(sessionID string) (time.Time, bool) {
	if !hookScanCacheKeyRe.MatchString(sessionID) {
		return time.Time{}, false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return time.Time{}, false
	}
	matches, err := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", sessionID+".jsonl"))
	if err != nil || len(matches) == 0 {
		return time.Time{}, false
	}
	f, err := os.Open(matches[0])
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	sc := bufio.NewScanner(io.LimitReader(f, hookScanClockSessionScanBytes))
	sc.Buffer(make([]byte, 0, 4096), hookScanClockSessionScanBytes)
	for sc.Scan() {
		var rec struct {
			Timestamp string `json:"timestamp"`
		}
		if json.Unmarshal(sc.Bytes(), &rec) != nil || rec.Timestamp == "" {
			continue
		}
		if ts, err := time.Parse(time.RFC3339Nano, rec.Timestamp); err == nil {
			return ts, true
		}
	}
	return time.Time{}, false
}
