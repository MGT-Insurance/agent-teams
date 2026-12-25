package verbs

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/cli"
)

const testMessageID = "cmf3k2v9x0001l504h8q7d2ab"

// answerRun puts the process in the cloud run of initiative at-3, served by a
// fake run-tools route.
func answerRun(t *testing.T, handler func(w http.ResponseWriter, body map[string]any)) *c0Server {
	t.Helper()
	srv := newC0Server(t, handler)
	inRun(t, srv)
	t.Setenv("DSP_META_INITIATIVE", "at-3")
	return srv
}

func strptr(s string) *string { return &s }

func stderrOf(ctx *cli.Context) string { return ctx.Stderr.(*bytes.Buffer).String() }

func TestClearGateAnswer_200ClearsAfterTheCall(t *testing.T) {
	f := makeTempFile(t, "response")
	ctx, calls := newCtx(t, []fakeResp{
		{stdout: "ok"},
		showResp(t, "at-3", "human", "gate:question"),
		{stdout: "ok"},
		showResp(t, "at-3", "human"),
		{stdout: "ok"}, // label remove human
	})
	var bdCallsAtAnswer int
	srv := answerRun(t, func(w http.ResponseWriter, _ map[string]any) {
		bdCallsAtAnswer = len(*calls)
		writeJSON(w, 200, map[string]any{"gate": "dsp-k41", "pr": nil})
	})

	if err := (&clearGateKong{ID: "at-3", File: f, Answer: strptr(testMessageID)}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if bdCallsAtAnswer != 0 {
		t.Errorf("%d bd calls before telegram_answer, want 0", bdCallsAtAnswer)
	}
	if len(srv.requests) != 1 || srv.requests[0]["op"] != "telegram_answer" || srv.requests[0]["message"] != testMessageID {
		t.Errorf("requests = %v", srv.requests)
	}
	assertArgs(t, *calls, 0, []string{"comment", "at-3", "--file=" + f})
	assertArgs(t, *calls, 2, noPRClearArgs("at-3"))
	assertArgs(t, *calls, 4, []string{"label", "remove", "at-3", "human"})
	want := "gate dsp-k41 answered with message " + testMessageID + "; the product owner and the steward are told\n"
	if !strings.HasPrefix(stdoutOf(ctx), want) {
		t.Errorf("stdout = %q", stdoutOf(ctx))
	}
	if stderrOf(ctx) != "" {
		t.Errorf("stderr = %q", stderrOf(ctx))
	}
}

// noPRClearArgs is the update for an answered gate that is about no PR.
func noPRClearArgs(id string) []string {
	args := []string{"update", id}
	for _, l := range []string{"gate:review", "gate:question", "gate:live-test-review", "external-review"} {
		args = append(args, "--remove-label", l)
	}
	return args
}

func TestClearGateAnswer_OnePRLeavesTheOtherGated(t *testing.T) {
	ctx, calls := newCtx(t, []fakeResp{
		showRespWithPRs(t, "at-3", []string{prURLShepherd, prURLMidgard}, "human", "gate:review:"+prURLShepherd, "gate:question:"+prURLMidgard),
		{stdout: "ok"},
		showResp(t, "at-3", "human", "gate:question:"+prURLMidgard),
	})
	srv := answerRun(t, func(w http.ResponseWriter, _ map[string]any) {
		writeJSON(w, 200, map[string]any{"gate": "dsp-k41", "pr": prURLShepherd})
	})

	if err := (&clearGateKong{ID: "at-3", PR: prURLShepherd, Answer: strptr(testMessageID)}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(srv.requests) != 1 || srv.requests[0]["pr"] != prURLShepherd {
		t.Errorf("requests = %v", srv.requests)
	}
	// No fourth call: "human" stays for the other PR.
	if len(*calls) != 3 {
		t.Fatalf("bd calls = %v", *calls)
	}
	assertArgs(t, *calls, 1, prClearArgs("at-3", prURLShepherd))
}

func TestClearGateAnswer_NoPRInReplyLeavesPRGates(t *testing.T) {
	ctx, calls := newCtx(t, []fakeResp{
		showResp(t, "at-3", "human", "gate:question", "gate:review:"+prURLShepherd),
		{stdout: "ok"},
		showResp(t, "at-3", "human", "gate:review:"+prURLShepherd),
	})
	srv := answerRun(t, func(w http.ResponseWriter, _ map[string]any) {
		writeJSON(w, 200, map[string]any{"gate": "dsp-k41"})
	})

	if err := (&clearGateKong{ID: "at-3", Answer: strptr(testMessageID)}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if _, sent := srv.requests[0]["pr"]; sent {
		t.Errorf("pr sent without --pr: %v", srv.requests[0])
	}
	if len(*calls) != 3 {
		t.Fatalf("bd calls = %v", *calls)
	}
	assertArgs(t, *calls, 1, noPRClearArgs("at-3"))
}

func TestClearGateAnswer_RefusalChangesNothing(t *testing.T) {
	for code, reason := range map[int]string{
		404: "No message of Eric's with that id for this initiative",
		409: "No gate is open for this initiative",
		401: "no grant",
		500: "boom",
	} {
		f := makeTempFile(t, "response")
		ctx, calls := newCtx(t, nil)
		srv := answerRun(t, func(w http.ResponseWriter, _ map[string]any) {
			writeJSON(w, code, map[string]any{"error": reason})
		})

		err := (&clearGateKong{ID: "at-3", File: f, Answer: strptr(testMessageID)}).Run(ctx)

		if exitOf(err) != 1 {
			t.Errorf("%d: exit = %d, want 1 (%v)", code, exitOf(err), err)
			continue
		}
		// A 401 has its own wording in runtools.
		if code != 401 && !strings.Contains(err.Error(), reason) {
			t.Errorf("%d: error %q lacks the server's reason", code, err)
		}
		if len(*calls) != 0 {
			t.Errorf("%d: %d bd calls, want 0", code, len(*calls))
		}
		wantRequests := 1
		if code >= 500 {
			wantRequests = 2
		}
		if len(srv.requests) != wantRequests {
			t.Errorf("%d: %d requests, want %d", code, len(srv.requests), wantRequests)
		}
	}
}

func TestClearGateAnswer_UnreachableServerChangesNothing(t *testing.T) {
	ctx, calls := newCtx(t, nil)
	srv := answerRun(t, func(http.ResponseWriter, map[string]any) {})
	srv.Close()

	err := (&clearGateKong{ID: "at-3", Answer: strptr(testMessageID)}).Run(ctx)

	if exitOf(err) != 1 {
		t.Errorf("exit = %d, want 1 (%v)", exitOf(err), err)
	}
	if len(*calls) != 0 {
		t.Errorf("%d bd calls, want 0", len(*calls))
	}
}

func TestClearGateAnswer_UsageErrors(t *testing.T) {
	srv := answerRun(t, func(http.ResponseWriter, map[string]any) {
		t.Error("the server was called")
	})
	cases := map[string]*clearGateKong{
		"wrong initiative": {ID: "at-other", Answer: strptr(testMessageID)},
		"bad id":           {ID: "at-3", Answer: strptr("../etc")},
		"empty id":         {ID: "at-3", Answer: strptr("")},
		"bad pr":           {ID: "at-3", PR: "12", Answer: strptr(testMessageID)},
	}
	for name, cmd := range cases {
		ctx, calls := newCtx(t, nil)
		if err := cmd.Run(ctx); exitOf(err) != 2 || len(*calls) != 0 {
			t.Errorf("%s: exit = %d, bd calls = %d (%v)", name, exitOf(err), len(*calls), err)
		}
	}
	if len(srv.requests) != 0 {
		t.Errorf("requests = %v", srv.requests)
	}

	t.Setenv("DSP_BEAD", "")
	ctx, calls := newCtx(t, nil)
	err := (&clearGateKong{ID: "at-3", Answer: strptr(testMessageID)}).Run(ctx)
	if exitOf(err) != 2 || len(*calls) != 0 || !strings.Contains(err.Error(), "cloud run") {
		t.Errorf("outside a run: exit = %d, bd calls = %d (%v)", exitOf(err), len(*calls), err)
	}
}

func TestClearGate_PlainClearHintOnlyInARun(t *testing.T) {
	for _, run := range []bool{true, false} {
		if run {
			answerRun(t, func(http.ResponseWriter, map[string]any) {})
		} else {
			t.Setenv("DSP_BEAD", "")
		}
		ctx, _ := newCtx(t, []fakeResp{showResp(t, "at-3", "human", "gate:question"), {stdout: "ok"}})
		if err := (&clearGateKong{ID: "at-3"}).Run(ctx); err != nil {
			t.Fatalf("Run: %v", err)
		}
		want := ""
		if run {
			want = plainClearHint + "\n"
		}
		if got := stderrOf(ctx); got != want {
			t.Errorf("in run %v: stderr = %q, want %q", run, got, want)
		}
	}
}

func TestClearGate_AnswerFlagParses(t *testing.T) {
	p, err := cli.NewParser()
	if err != nil {
		t.Fatal(err)
	}
	cmd := &clearGateKong{}
	p.AddVerb("clear-gate", "clear", cmd)
	if _, err := p.Parse([]string{"clear-gate", "at-3", "--answer", testMessageID}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cmd.Answer == nil || *cmd.Answer != testMessageID {
		t.Errorf("Answer = %v", cmd.Answer)
	}
}
