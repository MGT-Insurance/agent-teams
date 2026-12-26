package verbs

// Default-off witness (agent-teams-1tzh.15, contract internal/po/doc.go
// section 9 item 10). With no PO started, dispatch, resume, mail, gate,
// hung-scan and route-pr-event behave exactly as before POs existed, and a
// Dispatcher run can neither start nor mail a local PO. Expectations are
// literals, not "whatever the code produces now". Every test name starts with
// TestPODefaultOff so `-run PODefaultOff` selects them.

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
)

func TestPODefaultOff_DispatchLaunchesDRI(t *testing.T) {
	home := t.TempDir()
	repoDir := newEnabledRepoDir(t)
	var creates [][]string
	var body string
	fbd := &fakeBD{runJSONFn: func(dst any, args ...string) error {
		creates = append(creates, args)
		for _, a := range args {
			if p, ok := strings.CutPrefix(a, "--body-file="); ok {
				b, _ := os.ReadFile(p)
				body = string(b)
			}
		}
		if issue, ok := dst.(*bd.Issue); ok {
			issue.ID = "at-dflt1"
		}
		return nil
	}}
	ctx, _, _ := makeCtx(fbd, home)
	type launchCall struct{ dir, arg, role, id string }
	var got []launchCall
	raw := 0
	cmd := &dispatchKong{
		Problem: "Add undo stack",
		Repo:    repoDir,
		git:     &fakeGit{repoRootFn: func(string) (string, error) { return repoDir, nil }},
		launch: func(_ *cli.Context, d, a, r, i string) error {
			got = append(got, launchCall{d, a, r, i})
			return nil
		},
		launchRaw: func(*cli.Context, string, string, string, string, string, string) error { raw++; return nil },
	}
	if err := cmd.Run(ctx); err != nil {
		t.Fatal(err)
	}
	want := []launchCall{{home + "-worktrees/add-undo-stack", "at-dflt1", "dri", "at-dflt1"}}
	if !reflect.DeepEqual(got, want) || raw != 0 {
		t.Errorf("launch = %+v (raw %d), want %+v via the /dri launcher only", got, raw, want)
	}
	if strings.Contains(body, "po-area") || strings.Contains(body, "charter:") {
		t.Errorf("a default dispatch must not write PO lines:\n%s", body)
	}
	for _, c := range creates {
		if c[0] == "list" {
			t.Errorf("dispatch must not list initiatives for a PO: %v", c)
		}
	}
}

// launchBGSession is what turns the DRI launch args into the prompt.
func TestPODefaultOff_ResumeDefaultLaunchArgs(t *testing.T) {
	dir := t.TempDir()
	fbd := &fakeBD{runFn: func(args ...string) (string, error) {
		raw, _ := json.Marshal([]bd.Issue{{ID: "at-r1", Status: "open", Description: "worktree: " + dir + "\n"}})
		return string(raw), nil
	}}
	ctx, _, _ := makeCtx(fbd, t.TempDir())
	var got []string
	rawCalls := 0
	cmd := &resumeKong{
		ID: "at-r1",
		launch: func(_ *cli.Context, d, a, r, i string) error {
			got = []string{d, a, r, i}
			return nil
		},
		launchRaw: func(*cli.Context, string, string, string, string, string, string) error { rawCalls++; return nil },
	}
	if err := cmd.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if want := []string{dir, "at-r1", "dri", "at-r1"}; !reflect.DeepEqual(got, want) || rawCalls != 0 {
		t.Errorf("resume launch = %v (raw %d), want %v", got, rawCalls, want)
	}
}

func TestPODefaultOff_MailSendNeverLooksUpAPO(t *testing.T) {
	wantCalls := map[string][]string{"at-po1": {"create", "show"}, StewardHandle: {"create"}}
	for _, recipient := range []string{"at-po1", StewardHandle} {
		cmd, fb, _ := poSendFixture(t, recipient, nil)
		var calls []string
		innerJSON, innerRun := fb.runJSONFn, fb.runFn
		fb.runJSONFn = func(dst any, args ...string) error {
			calls = append(calls, args[0])
			return innerJSON(dst, args...)
		}
		fb.runFn = func(args ...string) (string, error) {
			calls = append(calls, args[0])
			return innerRun(args...)
		}
		ctx, _, _ := makeCtx(fb, t.TempDir())
		_ = cmd.Run(ctx)
		for _, c := range calls {
			if c == "list" {
				t.Errorf("send to %q ran bd list (a PO lookup): calls %v", recipient, calls)
			}
		}
		if !reflect.DeepEqual(calls, wantCalls[recipient]) {
			t.Errorf("send to %q bd calls = %v, want %v", recipient, calls, wantCalls[recipient])
		}
	}
}

// Inside a Dispatcher run po-<area> names no one: it is refused, and nothing
// local is looked up or written. The fixture holds a cloud initiative of that
// id so that a fall-through to the peer outbox would show.
func TestPODefaultOff_MailToPOHandleInRunIsRefused(t *testing.T) {
	e, bdCalls := peerSendEnv(t, bd.Issue{ID: "po-x", Status: "open", Description: "where: run:dsp-peer9\n"})
	e.ctx.BD.(*fakeBD).runJSONFn = func(dst any, args ...string) error {
		t.Errorf("in a run, po-<area> must not trigger a local bd query: %v", args)
		return nil
	}
	err := sendPeer(e, "po-x", "hello")
	want := `address your product owner as "po", not "po-x"; nothing sent`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
	assertNothingSent(t, e)
	if *bdCalls != 0 {
		t.Errorf("bd calls = %d, want 0", *bdCalls)
	}
}

func TestPODefaultOff_HungScanUnchangedForNormalInitiatives(t *testing.T) {
	wt1, wt2 := t.TempDir(), t.TempDir()
	issues := []bd.Issue{
		{ID: "at-1", Title: "one", Description: "worktree: " + wt1, Status: "open"},
		{ID: "at-2", Title: "two", Description: "worktree: " + wt2, Status: "open"},
	}
	ctx := makeHungCtx(t, issues)
	out, err := scanHung(ctx, func() ([]agentSession, error) { return nil, nil }, fixedNow(time.Now()), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 {
		t.Fatalf("got %+v", out)
	}
	for i, id := range []string{"at-1", "at-2"} {
		if e := out[i]; e.ID != id || e.Classification != "DEAD" || e.Hung || !e.CWDPresent || e.PIDPresent {
			t.Errorf("entry %d = %+v, want %s DEAD not hung", i, e, id)
		}
	}
}

func TestPODefaultOff_RouteMatchUnchanged(t *testing.T) {
	dri := makeIssue("at-dri", descLines("/Users/eric/Code/myapp", "/wt/at-dri", "feat-x"),
		"DELIVERED https://github.com/owner/myapp/pull/42")
	other := makeIssue("at-other", descLines("/Users/eric/Code/other", "/wt/at-other", "feat-y"), "")
	res, err := matchInitiativeFromIssues([]bd.Issue{other, dri}, PREvent{Repo: "owner/myapp", PRNumber: 42}, "feat-x")
	if err != nil {
		t.Fatal(err)
	}
	if want := (MatchResult{InitiativeID: "at-dri", Worktree: "/wt/at-dri", Repo: "/Users/eric/Code/myapp", How: MatchPRField}); res != want {
		t.Errorf("got %+v, want %+v", res, want)
	}
	res, err = matchInitiativeFromIssues([]bd.Issue{other}, PREvent{Repo: "owner/myapp", PRNumber: 42}, "feat-x")
	if err != nil || res.How != MatchNone {
		t.Errorf("no match: got %+v, %v", res, err)
	}
}

func TestPODefaultOff_GatePlainAndPlanBDCalls(t *testing.T) {
	const url = "https://example.com/plan"
	for name, tc := range map[string]struct {
		g    *gateKong
		want string
	}{
		"plain": {&gateKong{ID: "at-9", Kind: "review", Decision: "Ship it?", Recommendation: "Yes", Alternative: "No"},
			"update at-9 --append-notes <<<ateam-ask\ndecision: Ship it?\nrecommendation: Yes\nalternative: No\n>>> --add-label human --add-label gate:review"},
		"plan": {&gateKong{ID: "at-9", Kind: "question", Plan: true, Decision: "Approve plan: x", Recommendation: "Yes, see " + url, Alternative: "No"},
			"update at-9 --append-notes <<<ateam-ask\ndecision: Approve plan: x\nrecommendation: Yes, see " + url + "\nalternative: No\n>>> --add-label human --add-label gate:question"},
	} {
		g := tc.g
		ctx, calls := newCtx(t, []fakeResp{{stdout: "ok"}})
		if err := g.Validate(nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if err := g.Run(ctx); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var all []string
		for _, c := range *calls {
			all = append(all, strings.Join(c.args, " "))
		}
		if !reflect.DeepEqual(all, []string{tc.want}) || stdoutOf(ctx) != "ok\n" {
			t.Errorf("%s: calls=%q stdout=%q, want one call %q", name, all, stdoutOf(ctx), tc.want)
		}
	}
}

func TestPODefaultOff_PoStartRefusedInRunWithNoBD(t *testing.T) {
	t.Setenv("DSP_BEAD", "b-1")
	f := newPoStartFixture(t, nil, nil)
	f.ctx.BD = &fakeBD{
		runFn:     func(args ...string) (string, error) { t.Errorf("bd called: %v", args); return "", nil },
		runJSONFn: func(dst any, args ...string) error { t.Errorf("bd called: %v", args); return nil },
	}
	err := f.cmd.Run(f.ctx)
	if err == nil || !strings.Contains(err.Error(), "laptop-only") {
		t.Fatalf("err = %v", err)
	}
	if f.launched != 0 {
		t.Error("po start launched inside a run")
	}
}
