package verbs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
)

type stuckFixture struct {
	t        *testing.T
	ctx      *cli.Context
	w        *stuckDialogWatch
	sessions []agentSession
	needs    string
	clock    time.Time
	mails    []string
	posts    []string

	agentsErr, mailErr, postErr error
}

const stuckNeeds = "approve Bash: rm -rf build"

func newStuckFixture(t *testing.T) *stuckFixture {
	t.Helper()
	home := t.TempDir()
	client := bd.NewClientWithExec(home, func(string, ...string) ([]byte, []byte, error) {
		return []byte(`[{"id":"at-abc","title":"Fix it","description":"session: sess-1\n"}]`), nil, nil
	})
	f := &stuckFixture{
		t:        t,
		ctx:      &cli.Context{Home: home, BD: client, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}},
		sessions: []agentSession{waitingSession()},
		needs:    stuckNeeds,
		clock:    time.Date(2027, 1, 2, 9, 0, 0, 0, time.Local),
	}
	f.restart()
	return f
}

// restart replaces the watch with a new one that loads the saved state.
func (f *stuckFixture) restart() {
	w := newStuckDialogWatch(f.ctx, nil)
	w.agents = func() ([]agentSession, error) { return f.sessions, f.agentsErr }
	w.now = func() time.Time { return f.clock }
	w.needs = func(string) string { return f.needs }
	w.mail = func(_ *cli.Context, file string) error {
		if f.mailErr != nil {
			return f.mailErr
		}
		data, err := os.ReadFile(file)
		if err != nil {
			f.t.Fatal(err)
		}
		f.mails = append(f.mails, string(data))
		return nil
	}
	w.post = func(_ *cli.Context, text string) error {
		if f.postErr != nil {
			return f.postErr
		}
		f.posts = append(f.posts, text)
		return nil
	}
	f.w = w
}

// after moves the clock and runs one pass.
func (f *stuckFixture) after(d time.Duration) {
	f.clock = f.clock.Add(d)
	f.w.pass(f.ctx)
}

func (f *stuckFixture) sent(mails, posts int) {
	f.t.Helper()
	if len(f.mails) != mails || len(f.posts) != posts {
		f.t.Fatalf("mails=%d posts=%d, want %d and %d", len(f.mails), len(f.posts), mails, posts)
	}
}

func waitingSession() agentSession {
	return agentSession{Kind: "background", Status: "waiting", Name: "dri-x", ID: "abcd1234", SessionID: "sess-1"}
}

func (f *stuckFixture) steward(status string) {
	pid := 1
	f.sessions = append(f.sessions, agentSession{
		CWD: StewardSessionDir(f.ctx), Kind: "background", Status: status, ID: "stew0000", SessionID: "sess-steward", PID: &pid,
	})
}

func TestStuckDialog_OneReportAfterTwoMinutes(t *testing.T) {
	f := newStuckFixture(t)
	f.after(0)
	f.after(time.Minute)
	f.sent(0, 0)
	f.after(time.Minute)
	f.sent(0, 1)
	want := "A background session is stuck on a dialog and cannot go on by itself.\n" +
		"Session: dri-x (abcd1234)\n" +
		"Initiative: at-abc Fix it\n" +
		"Waiting since: 09:00, 2 minutes\n" +
		"It asks:\n" +
		"> approve Bash: rm -rf build\n" +
		"Restarting clears it without running the command: claude respawn abcd1234"
	if f.posts[0] != want {
		t.Errorf("report =\n%s\nwant\n%s", f.posts[0], want)
	}
	f.after(time.Minute)
	f.restart()
	f.after(time.Minute)
	f.sent(0, 1)
}

func TestStuckDialog_ReportedAgainForANewDialog(t *testing.T) {
	f := newStuckFixture(t)
	f.after(0)
	f.after(2 * time.Minute)

	f.needs = "answer: which one?"
	f.after(time.Minute)
	f.sent(0, 1)
	f.after(2 * time.Minute)
	f.sent(0, 2)

	f.sessions[0].Status = "busy"
	f.after(time.Minute)
	f.sessions[0].Status = "waiting"
	f.after(time.Minute)
	f.after(2 * time.Minute)
	f.sent(0, 3)
}

func TestStuckDialog_UnreadableNeedsIsNotANewDialog(t *testing.T) {
	f := newStuckFixture(t)
	f.after(0)
	f.after(2 * time.Minute)
	f.needs = ""
	f.after(time.Minute)
	f.needs = stuckNeeds
	f.after(time.Minute)
	f.after(2 * time.Minute)
	f.sent(0, 1)
}

func TestStuckDialog_OnlyWaitingBackgroundSessions(t *testing.T) {
	f := newStuckFixture(t)
	idle, interactive := waitingSession(), waitingSession()
	idle.Status, idle.State = "idle", "blocked"
	interactive.Kind, interactive.SessionID = "interactive", "sess-2"
	f.sessions = []agentSession{idle, interactive}
	f.after(0)
	f.after(time.Hour)
	f.sent(0, 0)
}

func TestStuckDialog_Routes(t *testing.T) {
	for name, tc := range map[string]struct {
		steward      string // status; "" means no steward
		mailErr      error
		mails, posts int
	}{
		"live steward":    {steward: "idle", mails: 1},
		"no steward":      {posts: 1},
		"steward waiting": {steward: "waiting", posts: 2}, // itself stuck too
		"mail fails":      {steward: "idle", mailErr: errors.New("no"), posts: 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newStuckFixture(t)
			f.mailErr = tc.mailErr
			if tc.steward != "" {
				f.steward(tc.steward)
			}
			f.after(0)
			f.after(2 * time.Minute)
			f.sent(tc.mails, tc.posts)
			if tc.mails == 1 && !strings.HasPrefix(f.mails[0], "<<<steward-stuck-dialog>>>\nA background session") {
				t.Errorf("mail = %q", f.mails[0])
			}
		})
	}
}

func TestStuckDialog_RetriesUntilASendSucceeds(t *testing.T) {
	f := newStuckFixture(t)
	f.steward("idle")
	f.mailErr, f.postErr = errors.New("no"), errors.New("no")
	f.after(0)
	f.after(2 * time.Minute)
	f.sent(0, 0)
	f.postErr = nil
	f.after(time.Minute)
	f.sent(0, 1)
}

func TestStuckDialog_AgentsErrorKeepsState(t *testing.T) {
	f := newStuckFixture(t)
	f.after(0)
	f.agentsErr = errors.New("no")
	f.after(2 * time.Minute)
	f.sent(0, 0)
	f.agentsErr = nil
	f.after(0)
	f.sent(0, 1)
}

func TestStuckDialog_ReportText(t *testing.T) {
	for needs, want := range map[string]string{
		"":                   "\nWhat it asks is not recorded in the session file.\nRestarting",
		"answer: which one?": "\n> answer: which one?\nRestarting",
		"a\nb\r\nc\rd":       "\n> a\n> b\n> c\n> d\nRestarting",
		"approve Bash: ech…": "\n> approve Bash: ech…\n(Claude Code cut this text at 800 characters.)\nRestarting",
	} {
		f := newStuckFixture(t)
		f.needs = needs
		f.after(0)
		f.after(2 * time.Minute)
		f.sent(0, 1)
		if !strings.Contains(f.posts[0], want) {
			t.Errorf("needs %q: report =\n%s", needs, f.posts[0])
		}
	}
}

func TestReadJobNeeds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := readJobNeeds("abcd1234"); got != "" {
		t.Errorf("no file: %q", got)
	}
	dir := filepath.Join(home, ".claude", "jobs", "abcd1234")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"needs":"approve plan"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readJobNeeds("abcd1234"); got != "approve plan" {
		t.Errorf("needs = %q", got)
	}
}
