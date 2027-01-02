// Stuck dialogs: a background session waiting on a dialog cannot go on by
// itself, so the relay reports each dialog once, to the steward or, when the
// steward cannot act, to the Briefings topic.
package verbs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/sentlog"
	"github.com/mgt-insurance/agent-teams/internal/sessionruntime"
	"github.com/mgt-insurance/agent-teams/internal/transport"
)

const (
	stuckDialogInterval = time.Minute
	// A main session's own dialog closes itself after 120 s, so waiting this
	// long never reports one.
	stuckDialogDelay = 2 * time.Minute
)

// stuckDialog is what is known of one session's open dialog.
type stuckDialog struct {
	Needs string    `json:"needs"`
	Since time.Time `json:"since"`
	Told  bool      `json:"told"`
}

type stuckDialogWatch struct {
	agents agentsJSONFunc
	now    func() time.Time
	needs  func(shortID string) string
	mail   hungWakeSendFunc
	post   func(ctx *cli.Context, text string) error

	path string
	seen map[string]stuckDialog // by full session id
}

// newStuckDialogWatch returns the production watch, with the state an earlier
// relay saved.
func newStuckDialogWatch(ctx *cli.Context, t transport.Transport) *stuckDialogWatch {
	w := &stuckDialogWatch{
		agents: defaultAgentsJSON,
		now:    time.Now,
		needs:  readJobNeeds,
		mail:   defaultHungWakeSend,
		post: func(ctx *cli.Context, text string) error {
			_, err := sendSharedTopic(ctx, StewardBriefingThreadPath(ctx), t, transport.OutboundMessage{
				InitiativeID: BriefingHandle,
				Title:        "Briefings",
				Body:         text,
				Sender:       sentlog.KindRelayHung,
			}, "ateam relay")
			return err
		},
		path: filepath.Join(StewardHome(ctx), "stuck-dialogs.json"),
	}
	w.load()
	return w
}

// startStuckDialogWatch runs a pass every stuckDialogInterval. The returned
// func stops it and waits for it.
func startStuckDialogWatch(ctx *cli.Context, t transport.Transport) func() {
	w := newStuckDialogWatch(ctx, t)
	stop, done := make(chan struct{}), make(chan struct{})
	ticker := time.NewTicker(stuckDialogInterval)
	go func() {
		defer close(done)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				w.pass(ctx)
			}
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

func (w *stuckDialogWatch) load() {
	data, err := os.ReadFile(w.path)
	if err != nil || json.Unmarshal(data, &w.seen) != nil || w.seen == nil {
		w.seen = map[string]stuckDialog{}
	}
}

func (w *stuckDialogWatch) save() error {
	data, err := json.Marshal(w.seen)
	if err != nil {
		return err
	}
	dir := filepath.Dir(w.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "stuck-dialogs-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), w.path)
}

func (w *stuckDialogWatch) pass(ctx *cli.Context) {
	sessions, err := w.agents()
	if err != nil {
		transport.Logf(ctx.Stderr, 0, "stuck dialogs: list sessions: %v", err)
		return
	}

	changed := false
	waiting := map[string]bool{}
	for _, s := range sessions {
		// Not State "blocked": that is also a turn that ended with a question.
		if s.Kind != "background" || s.Status != "waiting" {
			continue
		}
		waiting[s.SessionID] = true
		needs := w.needs(s.ID)
		d, ok := w.seen[s.SessionID]
		if !ok || d.Needs != needs {
			d = stuckDialog{Needs: needs, Since: w.now()}
			changed = true
		}
		if !d.Told && w.now().Sub(d.Since) >= stuckDialogDelay {
			if err := w.report(ctx, sessions, s, d); err != nil {
				transport.Logf(ctx.Stderr, 0, "stuck dialogs: report %s: %v", s.ID, err)
			} else {
				d.Told = true
				changed = true
			}
		}
		w.seen[s.SessionID] = d
	}
	for id := range w.seen {
		if !waiting[id] {
			delete(w.seen, id)
			changed = true
		}
	}

	if changed {
		if err := w.save(); err != nil {
			transport.Logf(ctx.Stderr, 0, "stuck dialogs: save state: %v", err)
		}
	}
}

// report mails the steward, and posts to Briefings when there is no steward
// that can read the mail.
func (w *stuckDialogWatch) report(ctx *cli.Context, sessions []agentSession, s agentSession, d stuckDialog) error {
	text := stuckDialogText(ctx, s, d, w.now())
	steward := findLiveStewardSession(sessions, StewardSessionDir(ctx))
	if steward != nil && steward.Status != "waiting" {
		err := w.mailSteward(ctx, text)
		if err == nil {
			return nil
		}
		transport.Logf(ctx.Stderr, 0, "stuck dialogs: mail the steward: %v", err)
	}
	return w.post(ctx, text)
}

func (w *stuckDialogWatch) mailSteward(ctx *cli.Context, text string) error {
	envelope, err := BuildStewardStuckDialogEnvelope(text)
	if err != nil {
		return err
	}
	file, err := writeEnvelopeToTemp(envelope)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	return w.mail(ctx, file)
}

func stuckDialogText(ctx *cli.Context, s agentSession, d stuckDialog, now time.Time) string {
	initiativeLine := "Initiative: none found"
	issues, err := listOpenIssues(ctx, false)
	if err != nil {
		transport.Logf(ctx.Stderr, 0, "stuck dialogs: find the initiative of %s: %v", s.ID, err)
	} else if iss, ok := matchInitiativeBySession(issues, sessionruntime.Claude, s.SessionID); ok {
		initiativeLine = fmt.Sprintf("Initiative: %s %s", iss.ID, iss.Title)
	}

	lines := []string{
		"A background session is stuck on a dialog and cannot go on by itself.",
		fmt.Sprintf("Session: %s (%s)", s.Name, s.ID),
		initiativeLine,
		fmt.Sprintf("Waiting since: %s, %d minutes", d.Since.Local().Format("15:04"), int(now.Sub(d.Since).Minutes())),
	}
	if d.Needs == "" {
		lines = append(lines, "What it asks is not recorded in the session file.")
	} else {
		lines = append(lines, "It asks:", "> "+d.Needs)
		if strings.HasSuffix(d.Needs, "…") {
			lines = append(lines, "(Claude Code cut this text at 800 characters.)")
		}
	}
	lines = append(lines, "Restarting clears it without running the command: claude respawn "+s.ID)
	return strings.Join(lines, "\n")
}

// readJobNeeds returns what Claude Code recorded the session's open dialog
// asks, or "" when it recorded nothing.
func readJobNeeds(shortID string) string {
	home, err := os.UserHomeDir()
	if err != nil || shortID == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(home, ".claude", "jobs", shortID, "state.json"))
	if err != nil {
		return ""
	}
	var state struct {
		Needs string `json:"needs"`
	}
	if json.Unmarshal(data, &state) != nil {
		return ""
	}
	return state.Needs
}
