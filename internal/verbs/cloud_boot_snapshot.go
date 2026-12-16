package verbs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/cost"
)

const (
	// cloudBootSnapPaneLines is how many trailing pane lines the snapshot keeps.
	cloudBootSnapPaneLines = 40
	// cloudBootSnapPaneBytes bounds the pane capture, keeping its tail.
	cloudBootSnapPaneBytes = 4096
	// cloudBootSnapSessionBytes bounds the raw session file.
	cloudBootSnapSessionBytes = 2048
	// cloudBootSnapAgentsBytes bounds the raw `claude agents --json` capture.
	cloudBootSnapAgentsBytes = 4096
	// cloudBootSnapRecordTypes is how many trailing transcript record types are listed.
	cloudBootSnapRecordTypes = 3
	// cloudBootSnapBusyWindow is how recently a subagent transcript must have
	// been written to count as busy.
	cloudBootSnapBusyWindow = 2 * time.Minute
)

// cloudParkFS is the file access seam for the park snapshot. A nil field falls
// back to the real filesystem.
type cloudParkFS struct {
	ReadFile func(path string) ([]byte, error)
	Glob     func(pattern string) ([]string, error)
	ModTime  func(path string) (time.Time, error)
	HomeDir  func() (string, error)
}

func (f cloudParkFS) withDefaults() cloudParkFS {
	if f.ReadFile == nil {
		f.ReadFile = os.ReadFile
	}
	if f.Glob == nil {
		f.Glob = filepath.Glob
	}
	if f.ModTime == nil {
		f.ModTime = func(p string) (time.Time, error) {
			fi, err := os.Stat(p)
			if err != nil {
				return time.Time{}, err
			}
			return fi.ModTime(), nil
		}
	}
	if f.HomeDir == nil {
		f.HomeDir = os.UserHomeDir
	}
	return f
}

// snapTail returns s limited to its last max bytes.
func snapTail(s string, max int) string {
	if len(s) > max {
		return "..." + s[len(s)-max:]
	}
	return s
}

// logParkSnapshot writes one "cloud-boot: park-snapshot" block to stderr that
// records what the session shows at the moment cloud-boot parks it. It runs
// just before tmux kill-session. Every probe is bounded and fail-soft: an
// error becomes a line in the block, and nothing here can fail the park.
func (c *cloudBootCommon) logParkSnapshot(ctx *cli.Context, reason, leadStatus string, pid *int, sid, cwd string) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(ctx.Stderr, "cloud-boot: park-snapshot: aborted: %v\n", r)
		}
	}()
	fs := c.ParkFS.withDefaults()
	run := c.Diag
	if run == nil {
		run = runDiagBounded
	}
	bctx := context.Background()
	var b strings.Builder
	fmt.Fprintf(&b, "cloud-boot: park-snapshot reason=%s lead_status=%s session=%s\n", reason, leadStatus, sid)

	home, herr := fs.HomeDir()
	if herr != nil {
		fmt.Fprintf(&b, "home: unavailable: %v\n", herr)
	}

	// Lead session file.
	switch {
	case pid == nil:
		b.WriteString("session file: lead pid unknown\n")
	case herr == nil:
		p := filepath.Join(home, ".claude", "sessions", strconv.Itoa(*pid)+".json")
		raw, err := fs.ReadFile(p)
		if err != nil {
			fmt.Fprintf(&b, "session file %s: %v\n", p, err)
		} else {
			var m struct {
				Status          string          `json:"status"`
				StatusUpdatedAt json.RawMessage `json:"statusUpdatedAt"`
			}
			_ = json.Unmarshal(raw, &m)
			fmt.Fprintf(&b, "lead status=%s statusUpdatedAt=%s\n", m.Status, strings.TrimSpace(string(m.StatusUpdatedAt)))
			fmt.Fprintf(&b, "session file %s: %s\n", p, snapTail(strings.TrimSpace(string(raw)), cloudBootSnapSessionBytes))
		}
	}

	// tmux pane.
	if out, err := run(bctx, "tmux", "capture-pane", "-p", "-t", cloudBootTmuxName); err != nil {
		fmt.Fprintf(&b, "pane: capture failed: %v\n", err)
	} else {
		pane := snapTail(lastLines(strings.TrimSpace(out), cloudBootSnapPaneLines), cloudBootSnapPaneBytes)
		fmt.Fprintf(&b, "pane (last %d lines):\n%s\n", cloudBootSnapPaneLines, pane)
	}

	// Raw agents listing, to compare with the session file's status.
	if out, err := run(bctx, "claude", "agents", "--json"); err != nil {
		fmt.Fprintf(&b, "claude agents --json: failed: %v\n", err)
	} else {
		fmt.Fprintf(&b, "claude agents --json: %s\n", snapTail(strings.TrimSpace(out), cloudBootSnapAgentsBytes))
	}

	// Lead process args.
	if pid == nil {
		b.WriteString("lead args: pid unknown\n")
	} else if out, err := run(bctx, "ps", "-o", "args=", "-p", strconv.Itoa(*pid)); err != nil {
		fmt.Fprintf(&b, "lead args: ps failed: %v\n", err)
	} else {
		fmt.Fprintf(&b, "lead args: %s\n", strings.TrimSpace(out))
	}

	// claude version.
	if out, err := run(bctx, "claude", "--version"); err != nil {
		fmt.Fprintf(&b, "claude version: failed: %v\n", err)
	} else {
		fmt.Fprintf(&b, "claude version: %s\n", strings.TrimSpace(out))
	}

	// Transcripts.
	if herr == nil {
		dir := filepath.Join(home, ".claude", "projects", cost.SlugifyCWD(cwd))
		lp := filepath.Join(dir, sid+".jsonl")
		if raw, err := fs.ReadFile(lp); err != nil {
			fmt.Fprintf(&b, "lead transcript %s: %v\n", lp, err)
		} else {
			fmt.Fprintf(&b, "lead transcript last record types: %s\n", strings.Join(lastRecordTypes(raw, cloudBootSnapRecordTypes), ","))
		}
		subs, err := fs.Glob(filepath.Join(dir, sid, "subagents", "*.jsonl"))
		if err != nil {
			fmt.Fprintf(&b, "subagent transcripts: glob failed: %v\n", err)
		} else {
			busy, now := 0, c.Now()
			for _, p := range subs {
				if mt, err := fs.ModTime(p); err == nil && now.Sub(mt) <= cloudBootSnapBusyWindow {
					busy++
				}
			}
			fmt.Fprintf(&b, "subagent transcripts: total=%d busy=%d (written within %s)\n", len(subs), busy, cloudBootSnapBusyWindow)
		}
	}
	fmt.Fprint(ctx.Stderr, b.String())
}

// lastRecordTypes returns the "type" of the last n non-empty JSONL records in
// raw, oldest first. Unparseable records show as "?".
func lastRecordTypes(raw []byte, n int) []string {
	var types []string
	lines := bytes.Split(raw, []byte("\n"))
	for i := len(lines) - 1; i >= 0 && len(types) < n; i-- {
		if len(bytes.TrimSpace(lines[i])) == 0 {
			continue
		}
		var rec struct {
			Type string `json:"type"`
		}
		t := "?"
		if json.Unmarshal(lines[i], &rec) == nil && rec.Type != "" {
			t = rec.Type
		}
		types = append([]string{t}, types...)
	}
	if len(types) == 0 {
		return []string{"none"}
	}
	return types
}
