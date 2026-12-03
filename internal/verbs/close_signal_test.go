// Tests for closeKong's fail-soft close-signal (farewell message +
// CloseTopic) added in agent-teams-7dup.1. See notify_test.go for the shared
// fakeTransport / fakeTransportFor helpers reused here.
package verbs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/cost"
	"github.com/mgt-insurance/agent-teams/internal/transport"
	"github.com/mgt-insurance/agent-teams/internal/transport/dispatcher"
)

var registerDispatcherOnce sync.Once

// ── closeSignalFakeBD ────────────────────────────────────────────────────────

// closeSignalFakeBD is an injectable cli.BDRunner that responds to `bd close`
// and `bd show <id> --json`. Named to avoid collision with dispatch_test.go's
// fakeBD and notify_test.go's notifyFakeBD.
type closeSignalFakeBD struct {
	// issue returned by bd show <id> --json (after close)
	issue bd.Issue
	// closeErr, if non-nil, is returned by bd close
	closeErr error
	// closeCalls records the args passed to bd close
	closeCalls [][]string
	// showCalls counts bd show invocations
	showCalls int
}

func (f *closeSignalFakeBD) Run(args ...string) (string, error) {
	if len(args) >= 1 && args[0] == "close" {
		f.closeCalls = append(f.closeCalls, args)
		if f.closeErr != nil {
			return "", f.closeErr
		}
		return "ok", nil
	}
	if len(args) >= 3 && args[0] == "show" && args[2] == "--json" {
		f.showCalls++
		raw, err := json.Marshal([]bd.Issue{f.issue})
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}
	return "", fmt.Errorf("closeSignalFakeBD: unexpected Run(%v)", args)
}

func (f *closeSignalFakeBD) RunJSON(dst any, args ...string) error {
	return fmt.Errorf("closeSignalFakeBD: unexpected RunJSON(%v)", args)
}

func newCloseSignalCtx(b cli.BDRunner) (*cli.Context, *bytes.Buffer, *bytes.Buffer) {
	out := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	return &cli.Context{
		Home:   "/fake/home",
		BD:     b,
		Stdout: out,
		Stderr: errBuf,
	}, out, errBuf
}

// ── sendCloseSignal ───────────────────────────────────────────────────────────

// TestClose_SendsFarewellAndClosesTopic_WhenThreadLabelPresent confirms the
// happy path: a thread label on the initiative bead triggers a farewell Send
// followed by CloseTopic, both against the injected transport.
func TestClose_SendsFarewellAndClosesTopic_WhenThreadLabelPresent(t *testing.T) {
	nbd := &closeSignalFakeBD{
		issue: bd.Issue{
			ID:     "at-00o",
			Title:  "my initiative",
			Labels: []string{"at-00o", "thread:999"},
		},
	}
	ft := &fakeTopicCloserTransport{fakeTransport: fakeTransport{returnRef: "999"}}

	cmd := &closeKong{
		ID:                 "at-00o",
		runUpdateLocalMain: func(repoPath string) (string, error) { return "", fmt.Errorf("no repo") },
		transportFor:       func(home string) (transport.Transport, error) { return ft, nil },
	}
	ctx, _, errBuf := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if len(ft.calls) != 1 {
		t.Fatalf("expected 1 Send call, got %d", len(ft.calls))
	}
	if ft.calls[0].ThreadRef != "999" {
		t.Errorf("Send ThreadRef = %q, want 999", ft.calls[0].ThreadRef)
	}
	if !strings.Contains(ft.calls[0].Body, "closed") {
		t.Errorf("farewell body = %q, want it to mention the topic is closed", ft.calls[0].Body)
	}
	if strings.Contains(ft.calls[0].Body, "is now closed") {
		t.Errorf("farewell body = %q, must not claim the topic is closed before CloseTopic runs", ft.calls[0].Body)
	}
	if len(ft.closeTopicCalls) != 1 || ft.closeTopicCalls[0] != "999" {
		t.Errorf("CloseTopic calls = %v, want [\"999\"]", ft.closeTopicCalls)
	}
	if errBuf.String() != "" {
		t.Errorf("expected no stderr warnings, got %q", errBuf.String())
	}
}

// TestClose_CloseTopicFailure_PostsOneSecretFreeNote confirms a CloseTopic
// failure produces exactly one extra "Couldn't close this topic" post, with
// URL paths, chat ids, and token-shaped text removed from the reason.
func TestClose_CloseTopicFailure_PostsOneSecretFreeNote(t *testing.T) {
	nbd := &closeSignalFakeBD{
		issue: bd.Issue{ID: "at-00o", Title: "my initiative", Labels: []string{"at-00o", "thread:999"}},
	}
	token := "123456789:AAH-secretTokenValue_abcdefghijklmnop"
	ft := &fakeTopicCloserTransport{
		fakeTransport: fakeTransport{returnRef: "999"},
		closeTopicErr: fmt.Errorf("Post \"https://api.telegram.org/bot%s/closeForumTopic\": chat -1001234567890 topic not found", token),
	}
	cmd := &closeKong{
		ID:                 "at-00o",
		runUpdateLocalMain: func(repoPath string) (string, error) { return "", fmt.Errorf("no repo") },
		transportFor:       func(home string) (transport.Transport, error) { return ft, nil },
	}
	ctx, _, _ := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if len(ft.calls) != 2 {
		t.Fatalf("Send calls = %d, want 2 (farewell, failure note)", len(ft.calls))
	}
	note := ft.calls[1].Body
	if !strings.HasPrefix(note, "Couldn't close this topic: ") || !strings.HasSuffix(note, ".") {
		t.Errorf("note = %q, want \"Couldn't close this topic: <reason>.\"", note)
	}
	for _, leak := range []string{"AAH", "123456789", "1001234567890", "/bot", "closeForumTopic"} {
		if strings.Contains(note, leak) {
			t.Errorf("note = %q leaks %q", note, leak)
		}
	}
	if !strings.Contains(note, "topic not found") {
		t.Errorf("note = %q, want the readable part of the reason kept", note)
	}
}

// TestClose_ReadsIssueOnce_ReusedByLocalMainUpdateAndSignal confirms close
// spawns one show (the guard's) plus one close, and that both post-close
// consumers act on the issue the guard read: runLocalMainUpdate gets the repo
// line and sendCloseSignal gets the thread label and title.
func TestClose_ReadsIssueOnce_ReusedByLocalMainUpdateAndSignal(t *testing.T) {
	nbd := &closeSignalFakeBD{
		issue: bd.Issue{
			ID:          "at-00o",
			Title:       "my initiative",
			Description: "repo: /some/repo\n",
			Labels:      []string{"at-00o", "thread:999"},
		},
	}
	ft := &fakeTopicCloserTransport{fakeTransport: fakeTransport{returnRef: "999"}}
	var gotRepo string
	cmd := &closeKong{
		ID:                 "at-00o",
		Reason:             "done",
		runUpdateLocalMain: func(repoPath string) (string, error) { gotRepo = repoPath; return "", nil },
		transportFor:       func(home string) (transport.Transport, error) { return ft, nil },
	}
	ctx, _, errBuf := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if nbd.showCalls != 1 {
		t.Errorf("bd show calls = %d, want 1", nbd.showCalls)
	}
	if len(nbd.closeCalls) != 1 {
		t.Fatalf("bd close calls = %d, want 1", len(nbd.closeCalls))
	}
	if got := strings.Join(nbd.closeCalls[0], " "); got != "close at-00o --reason=done" {
		t.Errorf("close args = %q", got)
	}
	if gotRepo != "/some/repo" {
		t.Errorf("runUpdateLocalMain repo = %q, want /some/repo", gotRepo)
	}
	if len(ft.calls) != 1 || ft.calls[0].ThreadRef != "999" || ft.calls[0].Title != "my initiative" {
		t.Errorf("Send calls = %+v, want one to thread 999 titled %q", ft.calls, "my initiative")
	}
	if len(ft.closeTopicCalls) != 1 {
		t.Errorf("CloseTopic calls = %v, want one", ft.closeTopicCalls)
	}
	if errBuf.String() != "" {
		t.Errorf("unexpected stderr: %q", errBuf.String())
	}
}

// TestClose_SkipsSignal_WhenNoThreadLabel confirms the silent-skip path when
// the initiative bead has no thread label.
func TestClose_SkipsSignal_WhenNoThreadLabel(t *testing.T) {
	nbd := &closeSignalFakeBD{
		issue: bd.Issue{ID: "at-00o", Title: "my initiative", Labels: []string{"at-00o"}},
	}
	ft := &fakeTopicCloserTransport{fakeTransport: fakeTransport{returnRef: "999"}}

	cmd := &closeKong{
		ID:                 "at-00o",
		runUpdateLocalMain: func(repoPath string) (string, error) { return "", fmt.Errorf("no repo") },
		transportFor:       func(home string) (transport.Transport, error) { return ft, nil },
	}
	ctx, _, errBuf := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}

	if len(ft.calls) != 0 {
		t.Errorf("expected no Send calls when no thread label, got %d", len(ft.calls))
	}
	if len(ft.closeTopicCalls) != 0 {
		t.Errorf("expected no CloseTopic calls when no thread label, got %d", len(ft.closeTopicCalls))
	}
	if errBuf.String() != "" {
		t.Errorf("expected no stderr warnings (silent skip), got %q", errBuf.String())
	}
}

// TestClose_SkipsSignal_WhenNoTransportConfigured confirms the silent-skip
// path when transportFor errors (no transport configured) — the normal
// default state for installs without Telegram set up.
func TestClose_SkipsSignal_WhenNoTransportConfigured(t *testing.T) {
	nbd := &closeSignalFakeBD{
		issue: bd.Issue{ID: "at-00o", Title: "my initiative", Labels: []string{"at-00o", "thread:999"}},
	}
	cmd := &closeKong{
		ID:                 "at-00o",
		runUpdateLocalMain: func(repoPath string) (string, error) { return "", fmt.Errorf("no repo") },
		transportFor:       func(home string) (transport.Transport, error) { return nil, fmt.Errorf("not configured") },
	}
	ctx, _, errBuf := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if errBuf.String() != "" {
		t.Errorf("expected no stderr warnings (silent skip), got %q", errBuf.String())
	}
}

// TestClose_SucceedsDespiteTransportSendFailure confirms that a transport
// error during the farewell Send is logged to stderr but does not fail
// `ateam close` — the bd close has already succeeded by that point.
func TestClose_SucceedsDespiteTransportSendFailure(t *testing.T) {
	nbd := &closeSignalFakeBD{
		issue: bd.Issue{ID: "at-00o", Title: "my initiative", Labels: []string{"at-00o", "thread:999"}},
	}
	ft := &fakeTopicCloserTransport{fakeTransport: fakeTransport{returnErr: fmt.Errorf("telegram: API error: forbidden")}}

	cmd := &closeKong{
		ID:                 "at-00o",
		runUpdateLocalMain: func(repoPath string) (string, error) { return "", fmt.Errorf("no repo") },
		transportFor:       func(home string) (transport.Transport, error) { return ft, nil },
	}
	ctx, _, errBuf := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run should not fail on transport error, got: %v", err)
	}
	if len(ft.closeTopicCalls) != 0 {
		t.Errorf("CloseTopic should not be called when Send fails, got %d calls", len(ft.closeTopicCalls))
	}
	if !strings.Contains(errBuf.String(), "farewell message failed") {
		t.Errorf("expected stderr warning about farewell failure, got %q", errBuf.String())
	}
}

// TestClose_SucceedsDespiteCloseTopicFailure confirms that a transport error
// during CloseTopic is logged to stderr but does not fail `ateam close`.
func TestClose_SucceedsDespiteCloseTopicFailure(t *testing.T) {
	nbd := &closeSignalFakeBD{
		issue: bd.Issue{ID: "at-00o", Title: "my initiative", Labels: []string{"at-00o", "thread:999"}},
	}
	ft := &fakeTopicCloserTransport{
		fakeTransport: fakeTransport{returnRef: "999"},
		closeTopicErr: fmt.Errorf("telegram: API error: topic not found"),
	}

	cmd := &closeKong{
		ID:                 "at-00o",
		runUpdateLocalMain: func(repoPath string) (string, error) { return "", fmt.Errorf("no repo") },
		transportFor:       func(home string) (transport.Transport, error) { return ft, nil },
	}
	ctx, _, errBuf := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run should not fail on transport error, got: %v", err)
	}
	if !strings.Contains(errBuf.String(), "closing topic failed") {
		t.Errorf("expected stderr warning about topic-close failure, got %q", errBuf.String())
	}
}

// ── fakeTopicCloserTransport ─────────────────────────────────────────────────

// fakeTopicCloserTransport extends fakeTransport (notify_test.go) with a
// CloseTopic method so it satisfies the verbs package's topicCloser
// interface for close-signal tests.
type fakeTopicCloserTransport struct {
	fakeTransport
	closeTopicErr   error
	closeTopicCalls []string
}

func (f *fakeTopicCloserTransport) CloseTopic(threadRef string) error {
	f.closeTopicCalls = append(f.closeTopicCalls, threadRef)
	return f.closeTopicErr
}

// TestClose_ThroughRealDispatcherTransport_PostsFarewellThenClosesTopic wires
// the real dispatcher transport (selected by AGENT_TEAMS_TRANSPORT, as in a
// cloud run) to an httptest server standing in for Dispatcher, and asserts
// ateam close sends the farewell post and then the topic close.
func TestClose_ThroughRealDispatcherTransport_PostsFarewellThenClosesTopic(t *testing.T) {
	registerDispatcherOnce.Do(func() { transport.RegisterTransport("dispatcher", dispatcher.Factory) })

	var reqs []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("body is not JSON: %s", raw)
		}
		reqs = append(reqs, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"initiative":"at-00o","thread_ref":"999","parts":1,"already_closed":false}`)
	}))
	defer srv.Close()
	t.Setenv("AGENT_TEAMS_TRANSPORT", "dispatcher")
	t.Setenv("DSP_BEAD", "dsp-run1")
	t.Setenv("DSP_API_URL", srv.URL)
	t.Setenv("AGENT_TEAMS_HOME", t.TempDir())

	nbd := &closeSignalFakeBD{issue: bd.Issue{ID: "at-00o", Title: "my initiative", Labels: []string{"at-00o", "thread:999"}}}
	cmd := &closeKong{
		ID:                 "at-00o",
		runUpdateLocalMain: func(repoPath string) (string, error) { return "", fmt.Errorf("no repo") },
	}
	ctx, _, errBuf := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if errBuf.String() != "" {
		t.Errorf("unexpected stderr warnings: %q", errBuf.String())
	}
	if len(reqs) != 2 {
		t.Fatalf("%d run-tools requests, want 2 (post, close): %v", len(reqs), reqs)
	}
	post, closeReq := reqs[0], reqs[1]
	if post["op"] != "telegram_post" || post["initiative"] != "at-00o" || post["text"] != closeSignalFarewell || post["title"] != "my initiative" {
		t.Errorf("first request = %v, want telegram_post of the farewell", post)
	}
	if _, has := post["thread_ref"]; has {
		t.Errorf("post carries thread_ref: %v", post)
	}
	if closeReq["op"] != "telegram_close" || closeReq["thread_ref"] != "999" {
		t.Errorf("second request = %v, want telegram_close thread_ref 999", closeReq)
	}
}

// ── close --with-cost ────────────────────────────────────────────────────────

// withCostFixture writes a job state.json + transcript with known usage under
// a temp HOME. 1M input + 1M output tokens of claude-sonnet-4-6 = $3 + $15.
func withCostFixture(t *testing.T, id string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	cwd := "/work/tree"
	jobDir := home + "/.claude/jobs/j1"
	projDir := home + "/.claude/projects/" + strings.NewReplacer("/", "-").Replace(cwd)
	for _, d := range []string{jobDir, projDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	state := fmt.Sprintf(`{"intent":"/dri %s","sessionId":"s1","cwd":%q}`, id, cwd)
	rec := `{"type":"assistant","message":{"id":"m1","role":"assistant","model":"claude-sonnet-4-6","usage":{"input_tokens":1000000,"output_tokens":1000000}}}` + "\n"
	if err := os.WriteFile(jobDir+"/state.json", []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(projDir+"/s1.jsonl", []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runCloseWithCost(t *testing.T, id, reason string) []string {
	t.Helper()
	nbd := &closeSignalFakeBD{issue: bd.Issue{ID: id, Title: "x", Labels: []string{id}}}
	cmd := &closeKong{
		ID: id, Reason: reason, WithCost: true,
		runUpdateLocalMain: func(string) (string, error) { return "", fmt.Errorf("no repo") },
		transportFor:       func(string) (transport.Transport, error) { return nil, fmt.Errorf("none") },
	}
	ctx, _, _ := newCloseSignalCtx(nbd)
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(nbd.closeCalls) != 1 {
		t.Fatalf("close calls = %v", nbd.closeCalls)
	}
	return nbd.closeCalls[0]
}

func TestClose_WithCost_AppendsEstimate(t *testing.T) {
	withCostFixture(t, "at-cost1")
	got := runCloseWithCost(t, "at-cost1", "merged: https://x/pull/1")
	want := "--reason=merged: https://x/pull/1 · est. cost ~$18.00 (billed figure follows)"
	if got[len(got)-1] != want {
		t.Errorf("close args = %q, want last %q", got, want)
	}
}

func TestClose_WithCost_NoSessionsLeavesReasonUnchanged(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	got := runCloseWithCost(t, "at-cost2", "merged: https://x/pull/2")
	if got[len(got)-1] != "--reason=merged: https://x/pull/2" {
		t.Errorf("close args = %q, want unchanged reason", got)
	}
	got = runCloseWithCost(t, "at-cost2", "")
	if len(got) != 2 {
		t.Errorf("empty reason + no usage: close args = %q, want no --reason", got)
	}
}

func TestClose_WithCost_CloudFallbackUsesProjectsWhenCwdIsWorktree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wt := t.TempDir()
	proj := home + "/.claude/projects/" + cost.SlugifyCWD(wt)
	if err := os.MkdirAll(proj+"/s1/subagents", 0o755); err != nil {
		t.Fatal(err)
	}
	rec := `{"type":"assistant","message":{"id":"m1","role":"assistant","model":"claude-sonnet-4-6","usage":{"input_tokens":1000000,"output_tokens":0}}}` + "\n"
	sub := `{"type":"assistant","message":{"id":"m2","role":"assistant","model":"claude-sonnet-4-6","usage":{"input_tokens":0,"output_tokens":1000000}}}` + "\n"
	if err := os.WriteFile(proj+"/s1.jsonl", []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(proj+"/s1/subagents/agent-a.jsonl", []byte(sub), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(wt)
	run := func(worktree string) string {
		nbd := &closeSignalFakeBD{issue: bd.Issue{ID: "at-cl", Title: "x", Labels: []string{"at-cl"}, Description: "worktree: " + worktree}}
		cmd := &closeKong{
			ID: "at-cl", Reason: "done", WithCost: true,
			runUpdateLocalMain: func(string) (string, error) { return "", fmt.Errorf("no repo") },
			transportFor:       func(string) (transport.Transport, error) { return nil, fmt.Errorf("none") },
		}
		ctx, _, _ := newCloseSignalCtx(nbd)
		if err := cmd.Run(ctx); err != nil {
			t.Fatal(err)
		}
		a := nbd.closeCalls[0]
		return a[len(a)-1]
	}
	if got, want := run(wt), "--reason=done · est. cost ~$18.00 (billed figure follows)"; got != want {
		t.Errorf("matching worktree: %q, want %q", got, want)
	}
	if got := run("/some/other/tree"); got != "--reason=done" {
		t.Errorf("mismatched worktree: %q, want unchanged", got)
	}
}
