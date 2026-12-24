package verbs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
)

// cbEnv is a fake Dispatcher VM: env vars, a hosted workspace, a fake bd, and
// recording tmux/agents seams.
type cbEnv struct {
	t        *testing.T
	ctx      *cli.Context
	common   cloudBootCommon
	cwd      string
	sup      string
	pluginDr string
	desc     string
	status   string
	showN    int
	closeAt  int               // close the initiative at this show call (0 = never)
	showErr  func(n int) error // fails the nth bd show when non-nil
	updates  []string
	notes    []string // bd notes written on the initiative
	tmux     [][]string
	polls    []func() []agentSession
	pollN    int
	labels   []string // labels on the fake initiative
	setupLog []string // bd calls made by hosted-home setup, joined by spaces
}

// seedHostedSetup marks the fake hosted home as already set up: journal and
// prime caps in config.yaml, and PRIME.md present.
func seedHostedSetup(t *testing.T, home string) {
	t.Helper()
	cfg := "events-journal: true\nprime:\n    max-memories: 1\n    max-memory-chars: 1\n"
	if err := os.WriteFile(filepath.Join(home, ".beads", "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".beads", "PRIME.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newCBEnv(t *testing.T) *cbEnv {
	t.Helper()
	e := &cbEnv{t: t, cwd: t.TempDir(), sup: t.TempDir(), pluginDr: t.TempDir(), status: "open"}
	if err := os.MkdirAll(filepath.Join(e.pluginDr, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(e.pluginDr, ".claude-plugin", "plugin.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".beads", "metadata.json"),
		[]byte(`{"dolt_mode":"server","dolt_server_host":"db.example.com"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	seedHostedSetup(t, home)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("DSP_BEAD", "dsp-run1")
	t.Setenv("DSP_SUP", e.sup)
	t.Setenv("AGENT_TEAMS_HOST_FOLLOW", "off")
	t.Setenv("DSP_META_INITIATIVE", "at-ab12")

	exec := func(name string, args ...string) ([]byte, []byte, error) {
		if len(args) >= 2 && args[0] == "-C" {
			args = args[2:]
		}
		switch args[0] {
		case "config", "remember", "--readonly", "memories":
			e.setupLog = append(e.setupLog, strings.Join(args, " "))
			if args[0] == "--readonly" || args[0] == "memories" {
				body, _ := json.Marshal(map[string]string{primeCapSentinelKey: primeCapSentinelBody})
				return body, nil, nil
			}
			return nil, nil, nil
		case "show":
			e.showN++
			if e.showErr != nil {
				if err := e.showErr(e.showN); err != nil {
					return nil, nil, err
				}
			}
			st := e.status
			if e.closeAt != 0 && e.showN >= e.closeAt {
				st = "closed"
			}
			raw, _ := json.Marshal([]bd.Issue{{ID: "at-ab12", Status: st, Description: e.desc, Labels: e.labels, Notes: strings.Join(e.notes, "\n")}})
			return raw, nil, nil
		case "update":
			body, err := os.ReadFile(strings.TrimPrefix(args[2], "--body-file="))
			if err != nil {
				t.Fatal(err)
			}
			e.desc = string(body)
			e.updates = append(e.updates, e.desc)
			return nil, nil, nil
		case "note":
			body, err := os.ReadFile(strings.TrimPrefix(args[2], "--file="))
			if err != nil {
				t.Fatal(err)
			}
			e.notes = append(e.notes, strings.TrimSpace(string(body)))
			return nil, nil, nil
		}
		t.Fatalf("unexpected bd call %v", args)
		return nil, nil, nil
	}
	var out, errb bytes.Buffer
	e.ctx = &cli.Context{Home: home, BD: bd.NewClientWithExec(t.TempDir(), exec), Stdout: &out, Stderr: &errb}
	// A fake clock that Sleep advances, so drain waits finish instantly.
	clk := &fakeClock{base: time.Unix(1_700_000_000, 0)}
	e.common = cloudBootCommon{
		PluginDir: e.pluginDr,
		Poll:      time.Second,
		IdlePolls: 3,
		Tmux:      func(args ...string) error { e.tmux = append(e.tmux, args); return nil },
		Sleep:     clk.advance,
		Now:       clk.Now,
		NewID:     func() string { return "sid-1" },
		LookPath:  func(f string) (string, error) { return "/bin/" + f, nil },
		Getwd:     func() (string, error) { return e.cwd, nil },
		// Hermetic by default: no test touches a real git repo unless it opts in.
		Git: func(context.Context, string, ...string) (string, error) {
			return "", errors.New("git disabled in test")
		},
		// Hermetic by default: no test runs the real free or dmesg.
		Diag: func(_ context.Context, name string, args ...string) (string, error) {
			return "", errors.New("diag disabled in test")
		},
		// Hermetic by default: no live-work evidence.
		Live: func(string, string, time.Time) (cloudLive, error) { return cloudLive{}, nil },
		Agents: func() ([]agentSession, error) {
			i := e.pollN
			if i >= len(e.polls) {
				i = len(e.polls) - 1
			}
			e.pollN++
			return e.polls[i](), nil
		},
	}
	return e
}

func lead(sid, status string) agentSession {
	pid := 1
	return agentSession{SessionID: sid, Status: status, PID: &pid}
}

// leadSeq returns one poll per status, all listing only the lead.
func (e *cbEnv) leadSeq(sid string, statuses ...string) {
	for _, st := range statuses {
		e.polls = append(e.polls, func() []agentSession { return []agentSession{lead(sid, st)} })
	}
}

func (e *cbEnv) start() error  { return (&cloudBootStartKong{e.common}).Run(e.ctx) }
func (e *cbEnv) resume() error { return (&cloudBootResumeKong{e.common}).Run(e.ctx) }

func (e *cbEnv) calls(sub string) int {
	n := 0
	for _, c := range e.tmux {
		if c[0] == sub {
			n++
		}
	}
	return n
}

func wantExit(t *testing.T, err error, code int) {
	t.Helper()
	var s *cli.SilentError
	if !errors.As(err, &s) || s.Code != code {
		t.Fatalf("err = %v, want exit %d", err, code)
	}
}

func TestCloudBootPreconditionsFailClosed(t *testing.T) {
	cases := map[string]func(t *testing.T, e *cbEnv){
		"outside run":        func(t *testing.T, e *cbEnv) { t.Setenv("DSP_BEAD", "") },
		"empty DSP_SUP":      func(t *testing.T, e *cbEnv) { t.Setenv("DSP_SUP", "") },
		"host follow on":     func(t *testing.T, e *cbEnv) { t.Setenv("AGENT_TEAMS_HOST_FOLLOW", "on") },
		"non-hosted home":    func(t *testing.T, e *cbEnv) { _ = os.RemoveAll(filepath.Join(e.ctx.Home, ".beads")) },
		"no meta initiative": func(t *testing.T, e *cbEnv) { t.Setenv("DSP_META_INITIATIVE", "") },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			e := newCBEnv(t)
			mutate(t, e)
			e.leadSeq("sid-1", "idle")
			err := e.start()
			if err == nil {
				t.Fatal("want error")
			}
			if cli.ExitCode(err) == cloudBootParkExit {
				t.Fatalf("precondition failure must not park: %v", err)
			}
			if len(e.tmux) != 0 || len(e.updates) != 0 || e.showN != 0 {
				t.Errorf("side effects: tmux=%v updates=%d shows=%d", e.tmux, len(e.updates), e.showN)
			}
		})
	}
}

func TestCloudBootStartHappyPath(t *testing.T) {
	e := newCBEnv(t)
	e.desc = "repo: x\n"
	e.leadSeq("sid-1", "idle")
	e.common.IdlePolls = 1
	wantExit(t, e.start(), cloudBootParkExit)

	for _, want := range []string{"where: run:dsp-run1", "worktree: " + e.cwd, "session: sid-1"} {
		if !strings.Contains(e.desc, want) {
			t.Errorf("description missing %q:\n%s", want, e.desc)
		}
	}
	model, _, err := driAdvisorSettings(e.ctx.Home)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"new-session", "-d", "-s", "ateam-dri", "-c", e.cwd,
		"-e", "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1", "--", "claude",
		"--session-id", "sid-1", "--plugin-dir", e.pluginDr, "--disallowedTools", "AskUserQuestion"},
		driSessionArgs("/dri at-ab12", driSystemPromptAppend, model, "", "dri", "at-ab12", "")...)
	if !slices.Equal(e.tmux[0], want) {
		t.Errorf("tmux argv:\n got %q\nwant %q", e.tmux[0], want)
	}
	for _, a := range e.tmux[0] {
		if strings.Contains(a, "ANTHROPIC_") {
			t.Errorf("argv mentions ANTHROPIC_*: %q", a)
		}
	}
	if last := e.tmux[0][len(e.tmux[0])-1]; last != "/dri at-ab12" {
		t.Errorf("last arg = %q, want positional prompt", last)
	}
	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".ateam-cloud-boot.json"))
	if err != nil || !strings.Contains(string(data), `"session":"sid-1"`) {
		t.Errorf("state file: %q, %v", data, err)
	}
}

func TestCloudBootSetupAllSetOnlyChecksSentinel(t *testing.T) {
	e := newCBEnv(t)
	e.leadSeq("sid-1", "idle")
	e.common.IdlePolls = 1
	wantExit(t, e.start(), cloudBootParkExit)
	if len(e.setupLog) != 1 || !strings.Contains(e.setupLog[0], "memories") {
		t.Errorf("setup bd calls = %q, want only the sentinel read", e.setupLog)
	}
}

func TestCloudBootInstallsMissingSetupBeforeLaunchOnStartAndResume(t *testing.T) {
	for name, run := range map[string]func(e *cbEnv) error{
		"start":  (*cbEnv).start,
		"resume": (*cbEnv).resume,
	} {
		t.Run(name, func(t *testing.T) {
			e := newCBEnv(t)
			_ = os.Remove(filepath.Join(e.ctx.Home, ".beads", "config.yaml"))
			_ = os.Remove(filepath.Join(e.ctx.Home, ".beads", "PRIME.md"))
			state, _ := json.Marshal(cloudBootState{Initiative: "at-ab12", Session: "sid-1", Bead: "dsp-run1"})
			if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".ateam-cloud-boot.json"), state, 0o600); err != nil {
				t.Fatal(err)
			}
			e.leadSeq("sid-1", "idle")
			e.common.IdlePolls = 1
			wantExit(t, run(e), cloudBootParkExit)
			joined := strings.Join(e.setupLog, "\n")
			for _, want := range []string{"config set events-journal true", "config set prime.max-memories 1", "config set prime.max-memory-chars 1"} {
				if !strings.Contains(joined, want) {
					t.Errorf("setup calls missing %q:\n%s", want, joined)
				}
			}
			if _, err := os.Stat(filepath.Join(e.ctx.Home, ".beads", "PRIME.md")); err != nil {
				t.Errorf("PRIME.md not installed: %v", err)
			}
			if e.calls("new-session") != 1 {
				t.Errorf("new-session calls = %d, want 1 (setup must not block the launch)", e.calls("new-session"))
			}
		})
	}
}

func TestCloudBootParksAfterThirdConsecutiveIdle(t *testing.T) {
	e := newCBEnv(t)
	e.leadSeq("sid-1", "busy", "idle", "idle", "busy", "idle", "idle", "idle")
	wantExit(t, e.start(), cloudBootParkExit)
	if e.pollN != 7 {
		t.Errorf("polls = %d, want 7", e.pollN)
	}
	if e.calls("kill-session") != 1 {
		t.Errorf("kill-session calls = %d, want 1", e.calls("kill-session"))
	}
}

func TestCloudBootGraceDelaysPark(t *testing.T) {
	e := newCBEnv(t)
	e.common.Grace = 5 * time.Second
	e.common.IdlePolls = 1
	e.leadSeq("sid-1", "idle")
	wantExit(t, e.start(), cloudBootParkExit)
	if e.pollN != 5 {
		t.Errorf("polls = %d, want 5 (grace 5s at 1s poll)", e.pollN)
	}
}

func TestCloudBootInitiativeClosedMidLoopExitsZero(t *testing.T) {
	e := newCBEnv(t)
	e.leadSeq("sid-1", "busy")
	e.closeAt = 4 // show 1 is the precondition check; 2.. are loop polls
	if err := e.start(); err != nil {
		t.Fatalf("err = %v, want nil (exit 0)", err)
	}
	if e.calls("kill-session") != 1 {
		t.Errorf("kill-session calls = %d, want 1", e.calls("kill-session"))
	}
}

func TestCloudBootTeammateBusyUnderCwdBlocksPark(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 2
	pid := 2
	mate := agentSession{SessionID: "mate", Status: "busy", PID: &pid, CWD: filepath.Join(e.cwd, "sub")}
	outside := agentSession{SessionID: "other", Status: "busy", PID: &pid, CWD: "/elsewhere"}
	for i := 0; i < 3; i++ {
		e.polls = append(e.polls, func() []agentSession { return []agentSession{lead("sid-1", "idle"), mate, outside} })
	}
	idleMate := mate
	idleMate.Status = "idle"
	e.polls = append(e.polls, func() []agentSession { return []agentSession{lead("sid-1", "idle"), idleMate} })
	wantExit(t, e.start(), cloudBootParkExit)
	if e.pollN != 5 {
		t.Errorf("polls = %d, want 5 (3 blocked, then 2 idle)", e.pollN)
	}
}

func TestCloudBootLeadGoneIsError(t *testing.T) {
	e := newCBEnv(t)
	e.polls = []func() []agentSession{func() []agentSession { return nil }}
	e.common.Tmux = func(args ...string) error {
		e.tmux = append(e.tmux, args)
		if args[0] == "has-session" {
			return errors.New("no session")
		}
		return nil
	}
	err := e.start()
	if err == nil || cli.ExitCode(err) == cloudBootParkExit {
		t.Fatalf("err = %v, want a non-park error", err)
	}
}

func TestCloudBootToleratesTransientPollErrors(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 1
	e.leadSeq("sid-1", "busy", "idle")
	// show 1 is the precondition check. Three bd shows fail, one poll succeeds
	// (resetting the count), then five agent polls fail: eight errors in all,
	// never more than five in a row.
	e.showErr = func(n int) error {
		if n >= 2 && n <= 4 {
			return errors.New("bd flake")
		}
		return nil
	}
	calls := 0
	inner := e.common.Agents
	e.common.Agents = func() ([]agentSession, error) {
		calls++
		if calls >= 2 && calls <= 6 {
			return nil, errors.New("agents flake")
		}
		return inner()
	}
	wantExit(t, e.start(), cloudBootParkExit)
	if e.calls("kill-session") != 1 {
		t.Errorf("kill-session calls = %d, want 1 (park only)", e.calls("kill-session"))
	}
}

func TestCloudBootGivesUpAfterConsecutivePollErrorsAndKillsSession(t *testing.T) {
	for name, fail := range map[string]func(e *cbEnv){
		"bd show": func(e *cbEnv) { e.showErr = func(n int) error { return errNilIf(n == 1, errors.New("bd down")) } },
		"agents": func(e *cbEnv) {
			e.common.Agents = func() ([]agentSession, error) { return nil, errors.New("agents down") }
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newCBEnv(t)
			e.leadSeq("sid-1", "busy")
			fail(e)
			err := e.start()
			if err == nil || cli.ExitCode(err) == cloudBootParkExit {
				t.Fatalf("err = %v, want a non-park error", err)
			}
			if e.calls("kill-session") != 1 {
				t.Errorf("kill-session calls = %d, want 1", e.calls("kill-session"))
			}
			if !strings.Contains(err.Error(), "6 consecutive poll errors") {
				t.Errorf("err = %v, want 6 consecutive poll errors", err)
			}
		})
	}
}

// errNilIf returns nil when skip is true, else err.
func errNilIf(skip bool, err error) error {
	if skip {
		return nil
	}
	return err
}

func TestCloudBootLeadGoneKillsSession(t *testing.T) {
	e := newCBEnv(t)
	e.polls = []func() []agentSession{func() []agentSession { return nil }}
	e.common.Tmux = func(args ...string) error {
		e.tmux = append(e.tmux, args)
		if args[0] == "has-session" {
			return errors.New("no session")
		}
		return nil
	}
	if err := e.start(); err == nil {
		t.Fatal("want error")
	}
	if e.calls("kill-session") != 1 {
		t.Errorf("kill-session calls = %d, want 1", e.calls("kill-session"))
	}
}

func TestCloudBootResumeRejectsStateFromAnotherRun(t *testing.T) {
	e := newCBEnv(t)
	e.desc = "repo: x\n"
	state, _ := json.Marshal(cloudBootState{Initiative: "at-ab12", Session: "sid-9", Bead: "dsp-other"})
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".ateam-cloud-boot.json"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	e.leadSeq("sid-9", "idle")
	err := e.resume()
	if err == nil || !strings.Contains(err.Error(), "dsp-other") || cli.ExitCode(err) == cloudBootParkExit {
		t.Fatalf("err = %v, want a mismatch error naming dsp-other", err)
	}
	if len(e.tmux) != 0 || len(e.updates) != 0 {
		t.Errorf("side effects: tmux=%v updates=%d", e.tmux, len(e.updates))
	}
}

func TestCloudBootResumeWithWakeAndState(t *testing.T) {
	e := newCBEnv(t)
	e.desc = "repo: x\nwhere: laptop\n"
	state, _ := json.Marshal(cloudBootState{Initiative: "at-ab12", Session: "sid-9", Bead: "dsp-run1"})
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".ateam-cloud-boot.json"), state, 0o600); err != nil {
		t.Fatal(err)
	}
	wake := `{"op":"comment","author":"eric@example.com","text":"please rebase\nthanks","seq":42}`
	if err := os.WriteFile(filepath.Join(e.sup, "wake.json"), []byte(wake), 0o644); err != nil {
		t.Fatal(err)
	}
	e.common.IdlePolls = 1
	e.leadSeq("sid-9", "idle")
	wantExit(t, e.resume(), cloudBootParkExit)

	argv := e.tmux[0]
	i := slices.Index(argv, "--resume")
	if i < 0 || argv[i+1] != "sid-9" {
		t.Fatalf("argv lacks --resume sid-9: %q", argv)
	}
	prompt := argv[len(argv)-1]
	for _, want := range []string{"seq 42", "op comment", "author eric@example.com", "> please rebase\n> thanks", "ateam show at-ab12"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt missing %q:\n%s", want, prompt)
		}
	}
	if !strings.Contains(e.desc, "where: run:dsp-run1") || strings.Contains(e.desc, "laptop") {
		t.Errorf("where not rewritten:\n%s", e.desc)
	}
	if slices.Contains(argv, "--session-id") {
		t.Errorf("resume must not pass --session-id: %q", argv)
	}
}

func TestCloudBootResumeGenericPromptAndSessionFromInitiative(t *testing.T) {
	e := newCBEnv(t)
	e.desc = "repo: x\nsession: old-1\nsession: sid-last\n"
	e.common.IdlePolls = 1
	e.leadSeq("sid-last", "idle")
	// No state file, no wake.json.
	wantExit(t, e.resume(), cloudBootParkExit)
	argv := e.tmux[0]
	if i := slices.Index(argv, "--resume"); i < 0 || argv[i+1] != "sid-last" {
		t.Fatalf("argv lacks --resume sid-last: %q", argv)
	}
	if prompt := argv[len(argv)-1]; !strings.Contains(prompt, "with no wake event") {
		t.Errorf("prompt = %q, want generic", prompt)
	}

	// Invalid wake.json is also generic.
	if err := os.WriteFile(filepath.Join(e.sup, "wake.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if readCloudWake(e.sup) != nil {
		t.Error("invalid wake.json must yield nil")
	}
}

func TestResolveCloudInitiative(t *testing.T) {
	if id, err := resolveCloudInitiative("", "at-ab12"); err != nil || id != "at-ab12" {
		t.Errorf("meta: %q, %v", id, err)
	}
	if id, err := resolveCloudInitiative("at-flag", "at-ab12"); err != nil || id != "at-flag" {
		t.Errorf("flag must win: %q, %v", id, err)
	}
	for _, meta := range []string{"", "  "} {
		if _, err := resolveCloudInitiative("", meta); err == nil {
			t.Errorf("meta %q: want error", meta)
		}
	}
}

func TestResolveCloudPluginDirFromSymlinkedBinary(t *testing.T) {
	root := filepath.Join(t.TempDir(), "plugins", "agent-teams")
	if err := os.MkdirAll(filepath.Join(root, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "bin", "ateam-linux-amd64")
	for p, body := range map[string]string{bin: "", filepath.Join(root, ".claude-plugin", "plugin.json"): "{}"} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "ateam")
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	got, err := resolveCloudPluginDir("", func() (string, error) { return link, nil })
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(root)
	if gotR, _ := filepath.EvalSymlinks(got); gotR != want {
		t.Errorf("dir = %s, want %s", got, want)
	}
	if _, err := resolveCloudPluginDir(t.TempDir(), nil); err == nil {
		t.Error("dir without plugin.json must error")
	}
}

// topicEnv wires a recording CloseTopic and an event log shared with Agents and
// tmux so call order can be asserted.
func topicEnv(e *cbEnv, closeErr error) (events *[]string, closes *[]string) {
	ev, cl := []string{}, []string{}
	innerAgents := e.common.Agents
	e.common.Agents = func() ([]agentSession, error) {
		ev = append(ev, "agents")
		return innerAgents()
	}
	e.common.Tmux = func(args ...string) error {
		e.tmux = append(e.tmux, args)
		if args[0] == "kill-session" {
			ev = append(ev, "kill")
		}
		return nil
	}
	e.common.CloseTopic = func(ref string) error {
		ev = append(ev, "close")
		cl = append(cl, ref)
		return closeErr
	}
	return &ev, &cl
}

func TestCloudBootClosedMidLoopClosesTopicBeforeKill(t *testing.T) {
	e := newCBEnv(t)
	e.labels = []string{"x", "thread:123"}
	e.leadSeq("sid-1", "busy")
	e.closeAt = 4
	ev, cl := topicEnv(e, nil)
	if err := e.start(); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if len(*cl) != 1 || (*cl)[0] != "123" {
		t.Fatalf("CloseTopic calls = %v, want [123]", *cl)
	}
	order := strings.Join(*ev, ",")
	if !strings.HasSuffix(order, "agents,close,kill") {
		t.Errorf("order = %s, want ...agents,close,kill (after waitLeadIdle, before kill)", order)
	}
}

func TestCloudBootClosedMidLoopCloseTopicErrorStillExitsZero(t *testing.T) {
	e := newCBEnv(t)
	e.labels = []string{"thread:123"}
	e.leadSeq("sid-1", "busy")
	e.closeAt = 4
	topicEnv(e, errors.New("boom https://api.telegram.org/bot123:ABC/closeForumTopic\nsecond line"))
	if err := e.start(); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if e.calls("kill-session") != 1 {
		t.Errorf("kill-session calls = %d, want 1", e.calls("kill-session"))
	}
	stderr := e.ctx.Stderr.(*bytes.Buffer).String()
	if n := strings.Count(stderr, "cloud-boot: closing topic failed: "); n != 1 {
		t.Errorf("failure lines = %d in %q, want 1", n, stderr)
	}
	if strings.Contains(stderr, "bot123:ABC") || strings.Contains(stderr, "second line") {
		t.Errorf("stderr not redacted/single-line: %q", stderr)
	}
}

func TestCloudBootClosedMidLoopNoThreadLabelSkipsClose(t *testing.T) {
	e := newCBEnv(t)
	e.leadSeq("sid-1", "busy")
	e.closeAt = 4
	_, cl := topicEnv(e, nil)
	if err := e.start(); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if len(*cl) != 0 {
		t.Errorf("CloseTopic calls = %v, want none", *cl)
	}
}

func TestCloudBootBootOnClosedInitiativeClosesTopicAndErrors(t *testing.T) {
	e := newCBEnv(t)
	e.status = "closed"
	e.labels = []string{"thread:123"}
	e.leadSeq("sid-1", "busy")
	_, cl := topicEnv(e, nil)
	err := e.start()
	if err == nil || !strings.Contains(err.Error(), "initiative at-ab12 is closed") {
		t.Fatalf("err = %v, want the existing closed error", err)
	}
	if len(*cl) != 1 || (*cl)[0] != "123" {
		t.Errorf("CloseTopic calls = %v, want [123]", *cl)
	}
}

// writeInstructionSource fills <pluginDr>/cloud/instructions with files.
func writeInstructionSource(t *testing.T, e *cbEnv, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(e.pluginDr, "cloud", "instructions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func seedResumeState(t *testing.T) {
	t.Helper()
	state, _ := json.Marshal(cloudBootState{Initiative: "at-ab12", Session: "sid-1", Bead: "dsp-run1"})
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), ".ateam-cloud-boot.json"), state, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (e *cbEnv) stderr() string { return e.ctx.Stderr.(*bytes.Buffer).String() }

func TestCloudBootInstallsInstructionsOnStartAndResume(t *testing.T) {
	for name, run := range map[string]func(e *cbEnv) error{"start": (*cbEnv).start, "resume": (*cbEnv).resume} {
		t.Run(name, func(t *testing.T) {
			e := newCBEnv(t)
			seedResumeState(t)
			src := writeInstructionSource(t, e, map[string]string{"dri.md": "dri body\n", "tester.md": "tester body\n", "README.txt": "not an instruction"})
			dst := filepath.Join(e.ctx.Home, "instructions")
			if err := os.MkdirAll(dst, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, "stale.md"), []byte("old"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dst, "dri.md"), []byte("outdated"), 0o644); err != nil {
				t.Fatal(err)
			}
			e.leadSeq("sid-1", "idle")
			e.common.IdlePolls = 1
			wantExit(t, run(e), cloudBootParkExit)

			entries, err := os.ReadDir(dst)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, en := range entries {
				got = append(got, en.Name())
			}
			if want := []string{"dri.md", "tester.md"}; !slices.Equal(got, want) {
				t.Errorf("instructions dir = %v, want %v", got, want)
			}
			if b, _ := os.ReadFile(filepath.Join(dst, "dri.md")); string(b) != "dri body\n" {
				t.Errorf("dri.md = %q, want the source body", b)
			}
			wantLine := "cloud-boot: installed 2 instruction files from " + src + "\n"
			if !strings.Contains(e.stderr(), wantLine) {
				t.Errorf("stderr missing %q:\n%s", wantLine, e.stderr())
			}
			if e.calls("new-session") != 1 {
				t.Errorf("new-session calls = %d, want 1", e.calls("new-session"))
			}
		})
	}
}

func TestCloudBootMissingInstructionSourceWarnsAndContinues(t *testing.T) {
	for name, run := range map[string]func(e *cbEnv) error{"start": (*cbEnv).start, "resume": (*cbEnv).resume} {
		t.Run(name, func(t *testing.T) {
			e := newCBEnv(t)
			seedResumeState(t)
			e.leadSeq("sid-1", "idle")
			e.common.IdlePolls = 1
			wantExit(t, run(e), cloudBootParkExit)
			if want := "cloud-boot: WARNING: cannot read instruction files from " + filepath.Join(e.pluginDr, "cloud", "instructions"); !strings.Contains(e.stderr(), want) {
				t.Errorf("stderr missing %q:\n%s", want, e.stderr())
			}
			if e.calls("new-session") != 1 {
				t.Errorf("new-session calls = %d, want 1 (a missing source must not block the launch)", e.calls("new-session"))
			}
		})
	}
}

func TestCloudBootWarnsWhenJQMissing(t *testing.T) {
	for name, run := range map[string]func(e *cbEnv) error{"start": (*cbEnv).start, "resume": (*cbEnv).resume} {
		for _, hasJQ := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "/no-jq", true: "/jq"}[hasJQ], func(t *testing.T) {
				e := newCBEnv(t)
				seedResumeState(t)
				if !hasJQ {
					e.common.LookPath = func(f string) (string, error) {
						if f == "jq" {
							return "", errors.New("not found")
						}
						return "/bin/" + f, nil
					}
				}
				e.leadSeq("sid-1", "idle")
				e.common.IdlePolls = 1
				wantExit(t, run(e), cloudBootParkExit)
				got := strings.Contains(e.stderr(),
					"cloud-boot: WARNING: jq not on PATH; the learnings gate hook will not enforce learnings loading\n")
				if got == hasJQ {
					t.Errorf("jq warning printed = %v with jq present = %v", got, hasJQ)
				}
				if e.calls("new-session") != 1 {
					t.Errorf("new-session calls = %d, want 1 (jq warning is not fatal)", e.calls("new-session"))
				}
			})
		}
	}
}

// TestCommittedCloudInstructions checks the real committed files: six roles,
// the recognizable header, and the size cap, then installs them into a scratch
// home and reads one back through `ateam instructions`.
func TestCommittedCloudInstructions(t *testing.T) {
	pluginDir := filepath.Join("..", "..", "plugins", "agent-teams")
	src := filepath.Join(pluginDir, cloudInstructionsRel)
	roles := []string{"dri", "planner", "implementer", "tester", "reviewer", "investigator"}
	for _, role := range roles {
		data, err := os.ReadFile(filepath.Join(src, role+".md"))
		if err != nil {
			t.Fatalf("%s: %v", role, err)
		}
		if len(data) > instructionsCapBytes {
			t.Errorf("%s.md is %d bytes, cap is %d", role, len(data), instructionsCapBytes)
		}
		header := "Cloud config for a Dispatcher ateam-dri run. Extends the shipped " + role + " role; never overrides its guardrails"
		if !strings.HasPrefix(string(data), header) {
			t.Errorf("%s.md does not start with %q", role, header)
		}
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(roles) {
		t.Errorf("%d files in %s, want exactly the %d roles", len(entries), src, len(roles))
	}

	home := t.TempDir()
	t.Setenv("AGENT_TEAMS_HOME", home)
	var out, errb bytes.Buffer
	ctx := &cli.Context{Home: home, Stdout: &out, Stderr: &errb}
	installCloudInstructions(ctx, pluginDir)
	if err := runInstructions(ctx, "dri"); err != nil {
		t.Fatal(err)
	}
	if want := "source: " + filepath.Join(home, "instructions", "dri.md"); !strings.Contains(out.String(), want) {
		t.Errorf("ateam instructions dri output missing %q:\n%s", want, out.String())
	}
}

// TestInstallCloudInstructions_FailedWriteKeepsPreviousFile proves a failed
// write leaves the previous good copy in place instead of the stale pass
// removing it.
func TestInstallCloudInstructions_FailedWriteKeepsPreviousFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	pluginDir := t.TempDir()
	src := filepath.Join(pluginDir, cloudInstructionsRel)
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "dri.md"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	prev := filepath.Join(home, "instructions", "dri.md")
	if err := os.MkdirAll(filepath.Dir(prev), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prev, []byte("old"), 0o444); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	ctx := &cli.Context{Home: home, Stdout: &out, Stderr: &errb}
	installCloudInstructions(ctx, pluginDir)
	got, err := os.ReadFile(prev)
	if err != nil || string(got) != "old" {
		t.Errorf("previous file = %q, %v; want it kept as \"old\"\nstderr: %s", got, err, errb.String())
	}
}

func (e *cbEnv) lines(prefix string) []string {
	var out []string
	for _, l := range strings.Split(e.stderr(), "\n") {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func TestCloudBootLogsOnePollLinePerPollAndIdleParkExit(t *testing.T) {
	e := newCBEnv(t)
	e.common.IdlePolls = 2
	pid := 2
	mate := agentSession{SessionID: "mate", Status: "busy", PID: &pid, CWD: filepath.Join(e.cwd, "sub")}
	e.polls = []func() []agentSession{
		func() []agentSession { return []agentSession{lead("sid-1", "busy"), mate} },
		func() []agentSession { return []agentSession{lead("sid-1", "idle")} },
		func() []agentSession { return []agentSession{lead("sid-1", "idle")} },
	}
	wantExit(t, e.start(), cloudBootParkExit)
	polls := e.lines("cloud-boot: poll ")
	if len(polls) != 3 {
		t.Fatalf("poll lines = %d, want 3:\n%s", len(polls), e.stderr())
	}
	for _, want := range []string{"t=1s", "lead=busy", "others_busy=true", "idle=0/2", "poll_errs=0/5",
		"{pid=2 status=busy cwd=" + mate.CWD + " under_run=true}"} {
		if !strings.Contains(polls[0], want) {
			t.Errorf("poll 1 %q missing %q", polls[0], want)
		}
	}
	if !strings.Contains(polls[2], "idle=2/2") || !strings.Contains(polls[2], "others_busy=false") || !strings.Contains(polls[2], "others=[]") {
		t.Errorf("poll 3 = %q", polls[2])
	}
	exits := e.lines("cloud-boot: exit ")
	if len(exits) != 1 || !strings.Contains(exits[0], "reason=idle-park") || !strings.Contains(exits[0], "idle=2/2") {
		t.Errorf("exit lines = %q", exits)
	}
}

func TestCloudBootLogsLeadMissingExitReason(t *testing.T) {
	e := newCBEnv(t)
	e.polls = []func() []agentSession{func() []agentSession { return nil }}
	e.common.Tmux = func(args ...string) error {
		e.tmux = append(e.tmux, args)
		if args[0] == "has-session" {
			return errors.New("no session")
		}
		return nil
	}
	if err := e.start(); err == nil {
		t.Fatal("want error")
	}
	if p := e.lines("cloud-boot: poll "); len(p) != 1 || !strings.Contains(p[0], "lead=missing") {
		t.Errorf("poll lines = %q", p)
	}
	if x := e.lines("cloud-boot: exit "); len(x) != 1 || !strings.Contains(x[0], "reason=lead-missing") || !strings.Contains(x[0], "tmux_session_gone=true") {
		t.Errorf("exit lines = %q", x)
	}
}

func TestCloudBootLogsPollErrorBudgetExitReason(t *testing.T) {
	e := newCBEnv(t)
	e.leadSeq("sid-1", "busy")
	e.common.Agents = func() ([]agentSession, error) { return nil, errors.New("agents down") }
	if err := e.start(); err == nil {
		t.Fatal("want error")
	}
	if p := e.lines("cloud-boot: poll "); len(p) != 5 || !strings.Contains(p[4], "poll_errs=5/5") {
		t.Errorf("poll lines = %q", p)
	}
	x := e.lines("cloud-boot: exit ")
	if len(x) != 1 || !strings.Contains(x[0], "reason=poll-error-budget") || !strings.Contains(x[0], "poll_errs=6/5") || !strings.Contains(x[0], "agents down") {
		t.Errorf("exit lines = %q", x)
	}
}

func TestCloudBootLogsInitiativeClosedExitReason(t *testing.T) {
	e := newCBEnv(t)
	e.leadSeq("sid-1", "busy")
	e.closeAt = 4
	if err := e.start(); err != nil {
		t.Fatal(err)
	}
	if x := e.lines("cloud-boot: exit "); len(x) != 1 || !strings.Contains(x[0], "reason=initiative-closed") || !strings.Contains(x[0], "initiative=at-ab12") {
		t.Errorf("exit lines = %q", x)
	}
}

func TestCloudBootResumeLogsFreeAndKernelLogTail(t *testing.T) {
	e := newCBEnv(t)
	seedResumeState(t)
	e.leadSeq("sid-1", "busy")
	e.closeAt = 3
	var kern []string
	for i := 1; i <= 40; i++ {
		kern = append(kern, "kern line "+strconv.Itoa(i))
	}
	e.common.Diag = func(_ context.Context, name string, args ...string) (string, error) {
		switch name {
		case "free":
			return "MEMFREE-MARKER", nil
		case "dmesg":
			return strings.Join(kern, "\n") + "\n", nil
		}
		return "", errors.New("unexpected " + name)
	}
	if err := e.resume(); err != nil {
		t.Fatal(err)
	}
	out := e.stderr()
	if !strings.Contains(out, "free -m\nMEMFREE-MARKER") || !strings.Contains(out, "kern line 40") ||
		!strings.Contains(out, "kern line 11\n") || strings.Contains(out, "kern line 10\n") {
		t.Errorf("diag output wrong:\n%s", out)
	}
}

func TestCloudBootResumeDiagFailOpenAndStartSkipsIt(t *testing.T) {
	e := newCBEnv(t)
	seedResumeState(t)
	e.leadSeq("sid-1", "busy")
	e.closeAt = 3
	if err := e.resume(); err != nil {
		t.Fatalf("diag failure must not block boot: %v", err)
	}
	if !strings.Contains(e.stderr(), "kernel log unreadable, skipped") || !strings.Contains(e.stderr(), "free -m unavailable") {
		t.Errorf("want skip notes:\n%s", e.stderr())
	}

	s := newCBEnv(t)
	s.leadSeq("sid-1", "busy")
	s.closeAt = 3
	s.common.Diag = func(context.Context, string, ...string) (string, error) {
		t.Error("start must not run diagnostics")
		return "", nil
	}
	_ = s.start()
}
