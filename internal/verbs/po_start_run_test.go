package verbs

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
)

const poStartCharter = "../po/testdata/sample-charter.md" // area: quoting

// poStartFixture wires a fake bd over `open` issues and a recording launch seam.
type poStartFixture struct {
	ctx        *cli.Context
	creates    [][]string
	createBody string
	prompt     string
	role       string
	launched   int
	cmd        *poStartKong
}

func newPoStartFixture(t *testing.T, open []bd.Issue, sessions []agentSession) *poStartFixture {
	t.Helper()
	f := &poStartFixture{}
	fbd := &fakeBD{
		runFn: func(args ...string) (string, error) {
			raw, _ := json.Marshal(open) // resumeKong's bd show
			return string(raw), nil
		},
		runJSONFn: func(dst any, args ...string) error {
			switch args[0] {
			case "list":
				raw, _ := json.Marshal(open)
				return json.Unmarshal(raw, dst)
			case "create":
				f.creates = append(f.creates, args)
				for _, a := range args {
					if p, ok := strings.CutPrefix(a, "--body-file="); ok {
						b, _ := os.ReadFile(p)
						f.createBody = string(b)
					}
				}
				*(dst.(*bd.Issue)) = bd.Issue{ID: "at-po1"}
			}
			return nil
		},
	}
	home := t.TempDir()
	f.ctx, _, _ = makeCtx(fbd, home)
	f.cmd = &poStartKong{
		Area:    "quoting",
		Charter: poStartCharter,
		resume: &resumeKong{
			launchRaw: func(_ *cli.Context, _, prompt, _, _, role, _ string) error {
				f.prompt, f.role = prompt, role
				f.launched++
				return nil
			},
			agentsFunc:  func() ([]agentSession, error) { return sessions, nil },
			stopSession: func(string) error { return nil },
		},
	}
	return f
}

func TestPoStart_RegistersAndLaunches(t *testing.T) {
	// resumeKong's bd show reads the created issue back: serve it from the
	// registered body once create has run.
	f := newPoStartFixture(t, nil, nil)
	inner := f.ctx.BD.(*fakeBD)
	inner.runFn = func(args ...string) (string, error) {
		raw, _ := json.Marshal([]bd.Issue{{ID: "at-po1", Status: "open", Description: f.createBody}})
		return string(raw), nil
	}
	if err := f.cmd.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.creates) != 1 {
		t.Fatalf("creates = %d, want 1", len(f.creates))
	}
	abs, _ := filepath.Abs(poStartCharter)
	home := filepath.Join(f.ctx.Home, "po", "po-quoting")
	for _, want := range []string{"worktree: " + home + "\n", "po-area: quoting\n", "charter: " + abs + "\n", "mode: bg\n", "runtime: claude\n"} {
		if !strings.Contains(f.createBody, want) {
			t.Errorf("body missing %q:\n%s", want, f.createBody)
		}
	}
	if !contains(f.creates[0], "--title=PO: quoting") {
		t.Errorf("create args = %v", f.creates[0])
	}
	if want := "/agent-teams:po quoting --charter " + abs; f.prompt != want || f.role != "po" {
		t.Errorf("launch = %q role %q, want %q role po", f.prompt, f.role, want)
	}
}

func TestPoStart_ExistingInitiativeNotDuplicated(t *testing.T) {
	abs, _ := filepath.Abs(poStartCharter)
	home := t.TempDir()
	open := []bd.Issue{{ID: "at-po9", Status: "open", Description: "worktree: " + home + "\npo-area: quoting\ncharter: " + abs + "\n"}}
	f := newPoStartFixture(t, open, nil)
	if err := f.cmd.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	if len(f.creates) != 0 || f.launched != 1 {
		t.Fatalf("creates=%d launched=%d", len(f.creates), f.launched)
	}
}

func TestPoStart_LiveSessionRefusesWithoutSupersede(t *testing.T) {
	abs, _ := filepath.Abs(poStartCharter)
	home := t.TempDir()
	open := []bd.Issue{{ID: "at-po9", Status: "open", Description: "worktree: " + home + "\npo-area: quoting\ncharter: " + abs + "\n"}}
	pid := 42
	live := []agentSession{{CWD: home, Name: filepath.Base(home), PID: &pid, ID: "s1", SessionID: "s1"}}
	f := newPoStartFixture(t, open, live)
	if err := f.cmd.Run(f.ctx); cli.ExitCode(err) != 1 || f.launched != 0 {
		t.Fatalf("err=%v launched=%d, want refusal", err, f.launched)
	}
}

func TestPoStart_InvalidCharterCreatesNothing(t *testing.T) {
	bad := filepath.Join(t.TempDir(), "c.md")
	writeFileT(t, bad, "---\narea: quoting\nsignals: []\n---\n")
	f := newPoStartFixture(t, nil, nil)
	f.cmd.Charter = bad
	if err := f.cmd.Run(f.ctx); err == nil {
		t.Fatal("want error")
	}
	if len(f.creates) != 0 || f.launched != 0 {
		t.Fatalf("creates=%d launched=%d", len(f.creates), f.launched)
	}
}

func TestPoStart_RefusedInsideDispatcherRun(t *testing.T) {
	t.Setenv("DSP_BEAD", "b-1")
	f := newPoStartFixture(t, nil, nil)
	f.ctx.BD = &fakeBD{runFn: func(args ...string) (string, error) {
		t.Errorf("bd called: %v", args)
		return "", nil
	}}
	if err := f.cmd.Run(f.ctx); err == nil || !strings.Contains(err.Error(), "laptop-only") {
		t.Fatalf("err = %v", err)
	}
}

func TestResume_POInitiativeLaunchesPOSkill(t *testing.T) {
	dir := t.TempDir()
	run := func(desc string) (prompt, role string, driLaunched bool) {
		fbd := &fakeBD{runFn: func(args ...string) (string, error) {
			raw, _ := json.Marshal([]bd.Issue{{ID: "at-r1", Status: "open", Description: desc}})
			return string(raw), nil
		}}
		ctx, _, _ := makeCtx(fbd, t.TempDir())
		cmd := &resumeKong{
			ID:     "at-r1",
			launch: func(*cli.Context, string, string, string, string) error { driLaunched = true; return nil },
			launchRaw: func(_ *cli.Context, _, p, _, _, r, _ string) error {
				prompt, role = p, r
				return nil
			},
		}
		if err := cmd.Run(ctx); err != nil {
			t.Fatal(err)
		}
		return
	}
	p, r, dri := run("worktree: " + dir + "\npo-area: quoting\ncharter: /c/quoting.md\n")
	if p != "/agent-teams:po quoting --charter /c/quoting.md" || r != "po" || dri {
		t.Errorf("PO resume: prompt=%q role=%q dri=%v", p, r, dri)
	}
	if _, _, dri := run("worktree: " + dir + "\n"); !dri {
		t.Error("normal initiative must still launch /dri")
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// A PO launches on the same model slot a DRI gets: config.toml's
// claude_dri_model when set, else the shared default — never a PO-only pin.
func TestResume_POLaunchUsesConfiguredDriModel(t *testing.T) {
	dir := t.TempDir()
	desc := "worktree: " + dir + "\npo-area: quoting\ncharter: /c/quoting.md\n"
	modelFor := func(config string) string {
		fbd := &fakeBD{runFn: func(args ...string) (string, error) {
			raw, _ := json.Marshal([]bd.Issue{{ID: "at-r1", Status: "open", Description: desc}})
			return string(raw), nil
		}}
		home := t.TempDir()
		if config != "" {
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		ctx, _, _ := makeCtx(fbd, home)
		var model string
		cmd := &resumeKong{
			ID: "at-r1",
			launchRaw: func(_ *cli.Context, _, _, m, _, _, _ string) error {
				model = m
				return nil
			},
		}
		if err := cmd.Run(ctx); err != nil {
			t.Fatal(err)
		}
		return model
	}
	if got := modelFor("claude_dri_model = \"opus\"\n"); got != "opus" {
		t.Errorf("configured: PO model = %q, want opus", got)
	}
	if got := modelFor(""); got != driDefaultModel {
		t.Errorf("absent: PO model = %q, want %q", got, driDefaultModel)
	}
}

func TestPoStart_RejectsCharterPathWithWhitespaceOrControl(t *testing.T) {
	for _, name := range []string{"my charter.md", "c\nharter.md"} {
		f := newPoStartFixture(t, nil, nil)
		f.cmd.Charter = filepath.Join(t.TempDir(), name)
		if err := f.cmd.Run(f.ctx); err == nil || !strings.Contains(err.Error(), "whitespace or control") {
			t.Fatalf("%q: err=%v, want whitespace/control rejection", name, err)
		}
		if len(f.creates) != 0 || f.launched != 0 {
			t.Fatalf("%q: creates=%d launched=%d", name, len(f.creates), f.launched)
		}
	}
}

func TestPoStart_LiveSessionRefusalPrintsNoSuccessLines(t *testing.T) {
	abs, _ := filepath.Abs(poStartCharter)
	home := t.TempDir()
	open := []bd.Issue{{ID: "at-po9", Status: "open", Description: "worktree: " + home + "\npo-area: quoting\ncharter: " + abs + "\n"}}
	pid := 42
	live := []agentSession{{CWD: home, Name: filepath.Base(home), PID: &pid, ID: "s1", SessionID: "s1"}}
	f := newPoStartFixture(t, open, live)
	var out bytes.Buffer
	f.ctx.Stdout = &out
	if err := f.cmd.Run(f.ctx); cli.ExitCode(err) != 1 {
		t.Fatalf("err=%v, want exit 1", err)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout on refusal = %q, want empty", out.String())
	}
}

func TestPoStart_MissingHomeIsRecreatedNotWorktreed(t *testing.T) {
	abs, _ := filepath.Abs(poStartCharter)
	home := filepath.Join(t.TempDir(), "gone", "po-quoting")
	open := []bd.Issue{{ID: "at-po9", Status: "open", Description: "worktree: " + home + "\npo-area: quoting\ncharter: " + abs + "\n"}}
	f := newPoStartFixture(t, open, nil)
	if err := f.cmd.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(home); err != nil || !st.IsDir() || f.launched != 1 {
		t.Fatalf("home stat=%v,%v launched=%d", st, err, f.launched)
	}
}

func TestPoStart_NoCharterRegistersDefaultPathAndLaunches(t *testing.T) {
	f := newPoStartFixture(t, nil, nil)
	f.cmd.Charter = ""
	inner := f.ctx.BD.(*fakeBD)
	inner.runFn = func(args ...string) (string, error) {
		raw, _ := json.Marshal([]bd.Issue{{ID: "at-po1", Status: "open", Description: f.createBody}})
		return string(raw), nil
	}
	if err := f.cmd.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(f.ctx.Home, "po-charters", "quoting.md")
	if !strings.Contains(f.createBody, "charter: "+want+"\n") {
		t.Errorf("body missing default charter %q:\n%s", want, f.createBody)
	}
	if st, err := os.Stat(filepath.Dir(want)); err != nil || !st.IsDir() {
		t.Errorf("charters dir not created: %v", err)
	}
	if f.launched != 1 || f.prompt != "/agent-teams:po quoting --charter "+want {
		t.Errorf("launched=%d prompt=%q", f.launched, f.prompt)
	}
}

func TestPoStart_NoCharterExistingInvalidDefaultRefuses(t *testing.T) {
	f := newPoStartFixture(t, nil, nil)
	f.cmd.Charter = ""
	dflt := filepath.Join(f.ctx.Home, "po-charters", "quoting.md")
	if err := os.MkdirAll(filepath.Dir(dflt), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFileT(t, dflt, "---\narea: quoting\nsignals: []\n---\n")
	if err := f.cmd.Run(f.ctx); err == nil {
		t.Fatal("want error")
	}
	if len(f.creates) != 0 || f.launched != 0 {
		t.Fatalf("creates=%d launched=%d", len(f.creates), f.launched)
	}
}

func TestPoStart_ExplicitMissingCharterStillErrors(t *testing.T) {
	f := newPoStartFixture(t, nil, nil)
	f.cmd.Charter = filepath.Join(t.TempDir(), "nope.md")
	if err := f.cmd.Run(f.ctx); err == nil || f.launched != 0 {
		t.Fatalf("err=%v launched=%d", err, f.launched)
	}
}

func TestPoStart_IdeaWrittenOnce(t *testing.T) {
	f := newPoStartFixture(t, nil, nil)
	f.cmd.Charter = ""
	f.cmd.Idea = "a PO for quoting"
	f.ctx.BD.(*fakeBD).runFn = func(args ...string) (string, error) {
		raw, _ := json.Marshal([]bd.Issue{{ID: "at-po1", Status: "open", Description: f.createBody}})
		return string(raw), nil
	}
	if err := f.cmd.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	idea := filepath.Join(f.ctx.Home, "po", "po-quoting", "idea.md")
	got, err := os.ReadFile(idea)
	if err != nil || string(got) != "a PO for quoting\n" {
		t.Fatalf("idea = %q, %v", got, err)
	}
	f.cmd.Idea = "different"
	var errBuf bytes.Buffer
	f.ctx.Stderr = &errBuf
	if err := f.cmd.Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(idea)
	if string(got) != "a PO for quoting\n" || !strings.Contains(errBuf.String(), "already exists") {
		t.Errorf("idea overwritten or no note: %q / %q", got, errBuf.String())
	}
}
