package verbs_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/repoconfig"
	"github.com/mgt-insurance/agent-teams/internal/verbs"
)

// withoutClockLine drops the clock line from hook-scan output so tests of the
// id and unread lines pin those two lines exactly. The clock line has its own
// tests in hookscan_clock_test.go.
func withoutClockLine(stdout string) string {
	var kept []string
	for _, line := range strings.SplitAfter(stdout, "\n") {
		if !strings.HasPrefix(line, "clock: ") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "")
}

// runHookScan dispatches the hook-scan verb through RegisterHookScanKong.
// Reuses fakeExec/fakeExecErr from match_test.go (same package).
func runHookScan(t *testing.T, issues []bd.Issue, args []string) (stdout, stderr string, exitCode int) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	client := bd.NewClientWithExec("/fake/home", fakeExec(issues))
	ctx := &cli.Context{
		Home:   "/fake/home",
		BD:     client,
		Stdout: &outBuf,
		Stderr: &errBuf,
	}
	p, err := cli.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}
	verbs.RegisterHookScanKong(p)
	tokens := append([]string{"hook-scan"}, args...)
	kctx, parseErr := p.Parse(tokens)
	if parseErr != nil {
		exitCode = cli.ExitCode(parseErr)
		return outBuf.String(), errBuf.String(), exitCode
	}
	kctx.Bind(ctx)
	runErr := kctx.Run(ctx)
	exitCode = cli.ExitCode(runErr)
	return outBuf.String(), errBuf.String(), exitCode
}

func runHookScanErr(t *testing.T, args []string) (stdout, stderr string, exitCode int) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	client := bd.NewClientWithExec("/fake/home", fakeExecErr())
	ctx := &cli.Context{
		Home:   "/fake/home",
		BD:     client,
		Stdout: &outBuf,
		Stderr: &errBuf,
	}
	p, err := cli.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}
	verbs.RegisterHookScanKong(p)
	tokens := append([]string{"hook-scan"}, args...)
	kctx, parseErr := p.Parse(tokens)
	if parseErr != nil {
		exitCode = cli.ExitCode(parseErr)
		return outBuf.String(), errBuf.String(), exitCode
	}
	kctx.Bind(ctx)
	runErr := kctx.Run(ctx)
	exitCode = cli.ExitCode(runErr)
	return outBuf.String(), errBuf.String(), exitCode
}

// countingExec wraps fakeExec but records how many times bd was invoked, so
// tests can assert the "exactly one bd call" structural guarantee.
func countingExec(t *testing.T, payload []bd.Issue, count *int) bd.ExecFunc {
	t.Helper()
	inner := fakeExec(payload)
	return func(name string, args ...string) ([]byte, []byte, error) {
		*count++
		return inner(name, args...)
	}
}

func runHookScanCounting(t *testing.T, issues []bd.Issue, args []string) (stdout string, calls int) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	calls = 0
	client := bd.NewClientWithExec("/fake/home", countingExec(t, issues, &calls))
	ctx := &cli.Context{
		Home:   "/fake/home",
		BD:     client,
		Stdout: &outBuf,
		Stderr: &errBuf,
	}
	p, err := cli.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}
	verbs.RegisterHookScanKong(p)
	tokens := append([]string{"hook-scan"}, args...)
	kctx, parseErr := p.Parse(tokens)
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	kctx.Bind(ctx)
	if runErr := kctx.Run(ctx); runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	return outBuf.String(), calls
}

// ── path resolution + unread, single-call guarantee ─────────────────────────

func TestHookScanExactMatchNoMail(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
	}
	stdout, calls := runHookScanCounting(t, issues, []string{path})
	if calls != 1 {
		t.Errorf("hook-scan: made %d bd calls, want exactly 1", calls)
	}
	if !strings.Contains(stdout, "id: at-111") {
		t.Errorf("hook-scan: stdout %q missing id line", stdout)
	}
	if !strings.Contains(stdout, "unread: 0") {
		t.Errorf("hook-scan: stdout %q missing unread:0", stdout)
	}
}

func TestHookScanAncestorSubdirectory(t *testing.T) {
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: /a/b/wt"},
	}
	stdout, _, code := runHookScan(t, issues, []string{"/a/b/wt/apps/mithril"})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "id: at-111") {
		t.Errorf("stdout %q missing id line", stdout)
	}
}

func TestHookScanUnreadPresent(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
		{ID: "msg-1", IssueType: "message", Assignee: "at-111", Status: "open", Labels: []string{"delivery:pending"}},
	}
	stdout, _, code := runHookScan(t, issues, []string{path})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "id: at-111") {
		t.Errorf("stdout %q missing id line", stdout)
	}
	if !strings.Contains(stdout, "unread: 1") {
		t.Errorf("stdout %q missing unread:1", stdout)
	}
}

func TestHookScanUnreadAlreadyRead(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
		{ID: "msg-1", IssueType: "message", Assignee: "at-111", Status: "open", Labels: []string{"read"}},
	}
	stdout, _, code := runHookScan(t, issues, []string{path})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "unread: 0") {
		t.Errorf("stdout %q missing unread:0 — a 'read'-labeled message must not count", stdout)
	}
}

// TestHookScanUnreadCountReflectsActualCount verifies FIX 4: unread reports
// the actual count of unread messages, not a 0/1 flag capped at the first
// match.
func TestHookScanUnreadCountReflectsActualCount(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
		{ID: "msg-1", IssueType: "message", Assignee: "at-111", Status: "open"},
		{ID: "msg-2", IssueType: "message", Assignee: "at-111", Status: "open"},
		{ID: "msg-3", IssueType: "message", Assignee: "at-111", Status: "open", Labels: []string{"read"}},
	}
	stdout, _, code := runHookScan(t, issues, []string{path})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "unread: 2") {
		t.Errorf("stdout %q missing unread:2 (2 unread, 1 read, must not cap at 1)", stdout)
	}
}

// TestHookScanExcludesMessageBeadFromMatch verifies FIX 3: --include-infra
// widens the list to include message-type beads, but a message bead must
// never be a match candidate for matchByWorktreeOrAncestor even if its body
// happens to contain a literal "worktree: <path>" line matching the query —
// only the real initiative may match.
func TestHookScanExcludesMessageBeadFromMatch(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		// A message bead whose body coincidentally contains a worktree: line
		// matching the query path — must never be treated as a match
		// candidate.
		{ID: "msg-1", IssueType: "message", Assignee: "at-111", Status: "open", Description: "worktree: " + path},
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
	}
	stdout, _, code := runHookScan(t, issues, []string{path})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "id: at-111") {
		t.Errorf("stdout %q must report the initiative id: at-111, not the message bead", stdout)
	}
	if strings.Contains(stdout, "id: msg-1") {
		t.Errorf("stdout %q must never match a message-type bead", stdout)
	}
}

func TestHookScanUnreadForOtherRecipientIgnored(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
		{ID: "at-222", Title: "Other", Description: "worktree: /other"},
		{ID: "msg-1", IssueType: "message", Assignee: "at-222", Status: "open"},
	}
	stdout, _, code := runHookScan(t, issues, []string{path})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "unread: 0") {
		t.Errorf("stdout %q missing unread:0 — mail addressed to a different initiative must not count", stdout)
	}
}

func TestHookScanNoMatchSilent(t *testing.T) {
	issues := []bd.Issue{
		{ID: "at-111", Title: "One", Description: "worktree: /a/b/wt"},
	}
	stdout, stderr, code := runHookScan(t, issues, []string{"/no/such/path"})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Errorf("stdout %q, want empty (no match)", stdout)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr %q — hooks must stay silent", stderr)
	}
}

func TestHookScanRepoDisabledSuppressed(t *testing.T) {
	repoDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(repoDir, repoconfig.FileName), []byte("disabled: true\n"), 0o644); err != nil {
		t.Fatalf("write .agent-teams: %v", err)
	}
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: /a/b/wt\nrepo: " + repoDir + "\n"},
	}
	stdout, stderr, code := runHookScan(t, issues, []string{"/a/b/wt"})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Errorf("stdout %q, want empty (repo disabled)", stdout)
	}
	want := "hook-scan: reason=repo-disabled initiative=at-111 repo=" + repoDir
	if strings.TrimSpace(stderr) != want {
		t.Errorf("stderr %q, want %q", stderr, want)
	}
}

// TestHookScanCloudURLRepoResolves is the at-dol shape for inbox-drain's
// hook-scan: a URL repo no longer drops the match.
func TestHookScanCloudURLRepoResolves(t *testing.T) {
	issues := []bd.Issue{
		{ID: "at-cloud", Title: "Cloud", Description: "repo: https://github.com/o/r\nbranch: b\nmode: cloud\nruntime: claude\nworktree: /vercel/job/repo\nsession: sess-c\n"},
	}
	stdout, stderr, code := runHookScan(t, issues, []string{"/vercel/job/repo", "--session-id", "sess-c"})
	if code != 0 || !strings.Contains(stdout, "id: at-cloud") {
		t.Errorf("exit %d stdout %q, want id: at-cloud", code, stdout)
	}
	if strings.Contains(stderr, "repo-disabled") {
		t.Errorf("stderr %q reports a drop for a URL repo", stderr)
	}
}

// TestHookScanSessionFirstHitFromNonMatchingCwd is the hook-scan half of ring
// .4 (at-1k234): a session tied to an initiative via "session: <id>" resolves
// that initiative — and its unread count — even when the path being scanned
// matches no registered worktree, restoring the mail signal for a session
// whose launch cwd doesn't match its registered worktree.
func TestHookScanSessionFirstHitFromNonMatchingCwd(t *testing.T) {
	issues := []bd.Issue{
		{ID: "at-mine", Title: "Mine", Description: "worktree: /a/b/wt\nsession: sess-mine\n"},
		{ID: "msg-1", IssueType: "message", Assignee: "at-mine", Status: "open"},
	}
	stdout, stderr, code := runHookScan(t, issues, []string{"/no/such/path", "--session-id", "sess-mine"})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "id: at-mine") {
		t.Errorf("stdout %q missing id line (session tie must win over a non-matching path)", stdout)
	}
	if !strings.Contains(stdout, "unread: 1") {
		t.Errorf("stdout %q missing unread:1", stdout)
	}
	if stderr != "" {
		t.Errorf("unexpected stderr %q", stderr)
	}
}

// TestHookScanEmptySessionIDUsesPathResolution verifies an empty
// --session-id (flag omitted, or passed as "") leaves path resolution exactly
// as before this field existed.
func TestHookScanEmptySessionIDUsesPathResolution(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
	}
	stdout, _, code := runHookScan(t, issues, []string{path, "--session-id="})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "id: at-111") {
		t.Errorf("stdout %q missing id line", stdout)
	}
}

// TestHookScanSessionIDNoTieFallsBackToPath verifies a --session-id that ties
// to no open initiative falls through to path resolution unchanged.
func TestHookScanSessionIDNoTieFallsBackToPath(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-111", Title: "Mine", Description: "worktree: " + path},
	}
	stdout, _, code := runHookScan(t, issues, []string{path, "--session-id", "sess-untied"})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "id: at-111") {
		t.Errorf("stdout %q missing id line (path fallback)", stdout)
	}
}

// TestHookScanBDErrorPropagates verifies FIX 1: an infrastructure (bd list)
// failure now propagates as a non-zero exit instead of being silently
// swallowed as exit 0. inbox-drain.sh's `2>/dev/null || true` capture at the
// call site absorbs this unchanged, so hook behavior is unaffected.
func TestHookScanBDErrorPropagates(t *testing.T) {
	stdout, _, code := runHookScanErr(t, []string{"/any/path"})
	if code == 0 {
		t.Errorf("exit code %d, want non-zero — a bd failure must propagate, not swallow", code)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Errorf("stdout %q, want empty", stdout)
	}
}

// ── one open list (agent-teams-c4i9.20.34.3) ────────────────────────────────

// recordingExec returns the payload for every bd call and records each call's
// argv, so a test can assert both the call count and the exact list command.
func recordingExec(payload []bd.Issue, argvs *[][]string) bd.ExecFunc {
	return func(_ string, args ...string) ([]byte, []byte, error) {
		*argvs = append(*argvs, append([]string(nil), args...))
		out, err := json.Marshal(payload)
		if err != nil {
			panic(err)
		}
		return out, nil, nil
	}
}

func runHookScanRecording(t *testing.T, issues []bd.Issue, args []string) (stdout string, argvs [][]string) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	client := bd.NewClientWithExec("/fake/home", recordingExec(issues, &argvs))
	ctx := &cli.Context{Home: "/fake/home", BD: client, Stdout: &outBuf, Stderr: &errBuf}
	p, err := cli.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}
	verbs.RegisterHookScanKong(p)
	kctx, parseErr := p.Parse(append([]string{"hook-scan"}, args...))
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	kctx.Bind(ctx)
	if runErr := kctx.Run(ctx); runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	return outBuf.String(), argvs
}

func assertOneInfraList(t *testing.T, argvs [][]string) {
	t.Helper()
	if len(argvs) != 1 {
		t.Fatalf("bd invocations = %d (%v), want 1", len(argvs), argvs)
	}
	want := []string{"-C", "/fake/home", "list", "--status=open", "--include-infra", "--limit=0", "--json"}
	if strings.Join(argvs[0], " ") != strings.Join(want, " ") {
		t.Errorf("argv = %v, want %v", argvs[0], want)
	}
}

// With --session-id, hook-scan lists once (was twice: its own list, then
// resolveInitiativeBySession's), whether the tie hits or misses.
func TestHookScanSessionIDOneBDCall(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-tied", Title: "Tied", Description: "worktree: /elsewhere\nsession: sess-1\n"},
		{ID: "at-path", Title: "Path", Description: "worktree: " + path},
		{ID: "msg-1", IssueType: "message", Assignee: "at-tied", Status: "open"},
	}

	stdout, argvs := runHookScanRecording(t, issues, []string{path, "--session-id", "sess-1"})
	assertOneInfraList(t, argvs)
	if !strings.Contains(stdout, "id: at-tied") || !strings.Contains(stdout, "unread: 1") {
		t.Errorf("tie hit: stdout %q, want id: at-tied / unread: 1", stdout)
	}

	stdout, argvs = runHookScanRecording(t, issues, []string{path, "--session-id", "sess-untied"})
	assertOneInfraList(t, argvs)
	if !strings.Contains(stdout, "id: at-path") {
		t.Errorf("tie miss: stdout %q, want path fallback id: at-path", stdout)
	}
}

func TestHookScanByIDStillOneBDCall(t *testing.T) {
	_, argvs := runHookScanRecording(t, nil, []string{"--id=steward"})
	assertOneInfraList(t, argvs)
}

// A message wisp whose body quotes "session:" or "worktree:" lines, and an
// ephemeral non-message row carrying them, are --include-infra rows only; they
// must never win the session or path match.
func TestHookScanInfraRowsNeverMatch(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "wisp-msg", IssueType: "message", Ephemeral: true, Assignee: "x", Status: "open",
			Description: "quoting:\nsession: sess-1\nworktree: " + path + "\n"},
		{ID: "wisp-task", IssueType: "task", Ephemeral: true,
			Description: "session: sess-1\nworktree: " + path + "\n"},
		{ID: "agent-1", IssueType: "agent", Description: "session: sess-1\nworktree: " + path + "\n"},
		{ID: "at-real", Title: "Real", Description: "worktree: " + path + "\n"},
	}

	stdout, _ := runHookScanRecording(t, issues, []string{path, "--session-id", "sess-1"})
	if !strings.Contains(stdout, "id: at-real") {
		t.Errorf("stdout %q, want id: at-real (infra rows must not match)", stdout)
	}

	stdout, _ = runHookScanRecording(t, issues[:3], []string{path, "--session-id", "sess-1"})
	if stdout != "" {
		t.Errorf("stdout %q, want no match when only infra rows carry the session/worktree", stdout)
	}
}

// Two same-runtime session matches never guess; hook-scan falls back to path.
func TestHookScanSessionAmbiguousFallsBackToPath(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-1", Description: "worktree: /x\nsession: sess-1\n"},
		{ID: "at-2", Description: "worktree: /y\nsession: sess-1\n"},
		{ID: "at-path", Description: "worktree: " + path + "\n"},
	}
	stdout, _ := runHookScanRecording(t, issues, []string{path, "--session-id", "sess-1"})
	if !strings.Contains(stdout, "id: at-path") {
		t.Errorf("stdout %q, want id: at-path", stdout)
	}
}

// ── --id fast path (e.g. the Steward, unresolvable via worktree matching) ──

func TestHookScanByID(t *testing.T) {
	issues := []bd.Issue{
		{ID: "msg-1", IssueType: "message", Assignee: "steward", Status: "open"},
	}
	stdout, _, code := runHookScan(t, issues, []string{"--id=steward"})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "id: steward") {
		t.Errorf("stdout %q missing id line", stdout)
	}
	if !strings.Contains(stdout, "unread: 1") {
		t.Errorf("stdout %q missing unread:1", stdout)
	}
}

func TestHookScanByIDNoMail(t *testing.T) {
	stdout, _, code := runHookScan(t, nil, []string{"--id=steward"})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if !strings.Contains(stdout, "unread: 0") {
		t.Errorf("stdout %q missing unread:0", stdout)
	}
}

func TestHookScanRequiresPathOrID(t *testing.T) {
	_, _, code := runHookScan(t, nil, nil)
	if code != 2 {
		t.Errorf("exit code %d, want 2 (usage error)", code)
	}
}

func TestHookScanPathAndIDMutuallyExclusive(t *testing.T) {
	_, _, code := runHookScan(t, nil, []string{"/a/b", "--id=steward"})
	if code != 2 {
		t.Errorf("exit code %d, want 2 (usage error)", code)
	}
}

// ── FIX 2: duplicate-steward guard backstop (agent-teams-e3mq.31) ──────────
//
// hook-scan's --id path must fire checkStewardInboxGuard exactly as the old
// `ateam mail inbox --peek` did (inboxKong.Run, messaging.go), restoring the
// defense-in-depth backstop the hook-scan collapse dropped. Mirrors the
// guard's decision table (messaging.go's checkStewardInboxGuard doc).

// writeHookScanWatcherPidfile writes a watcher pidfile entry to
// <home>/mailbox/steward.watcher.pid, mirroring wake-watcher.sh's claim
// write ("pid\tsession_id"). session == "" writes an old-format bare-pid
// entry.
func writeHookScanWatcherPidfile(t *testing.T, home string, pid int, session string) {
	t.Helper()
	mailboxDir := filepath.Join(home, "mailbox")
	if err := os.MkdirAll(mailboxDir, 0o755); err != nil {
		t.Fatalf("mkdir mailbox: %v", err)
	}
	entry := strconv.Itoa(pid)
	if session != "" {
		entry += "\t" + session
	}
	path := filepath.Join(mailboxDir, "steward.watcher.pid")
	if err := os.WriteFile(path, []byte(entry), 0o644); err != nil {
		t.Fatalf("write pidfile: %v", err)
	}
}

// runHookScanWithHome is runHookScan but with a caller-supplied (real,
// writable) Home directory — needed for the steward-guard tests, which read
// a pidfile off ctx.Home from disk.
func runHookScanWithHome(t *testing.T, home string, issues []bd.Issue, args []string) (stdout, stderr string, exitCode int) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	client := bd.NewClientWithExec(home, fakeExec(issues))
	ctx := &cli.Context{
		Home:   home,
		BD:     client,
		Stdout: &outBuf,
		Stderr: &errBuf,
	}
	p, err := cli.NewParser()
	if err != nil {
		t.Fatalf("NewParser: %v", err)
	}
	verbs.RegisterHookScanKong(p)
	tokens := append([]string{"hook-scan"}, args...)
	kctx, parseErr := p.Parse(tokens)
	if parseErr != nil {
		exitCode = cli.ExitCode(parseErr)
		return outBuf.String(), errBuf.String(), exitCode
	}
	kctx.Bind(ctx)
	runErr := kctx.Run(ctx)
	exitCode = cli.ExitCode(runErr)
	return outBuf.String(), errBuf.String(), exitCode
}

func TestHookScanStewardGuard_DuplicateSession_Refuses(t *testing.T) {
	home := t.TempDir()
	writeHookScanWatcherPidfile(t, home, os.Getpid(), "incumbent-session")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "duplicate-session")

	issues := []bd.Issue{
		{ID: "msg-1", IssueType: "message", Assignee: "steward", Status: "open"},
	}
	stdout, _, code := runHookScanWithHome(t, home, issues, []string{"--id=steward"})
	if code == 0 {
		t.Fatalf("expected non-zero exit for a duplicate steward session, got 0 (stdout=%q)", stdout)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Errorf("stdout %q, want empty — a refused duplicate steward must not report id/unread", stdout)
	}
}

func TestHookScanStewardGuard_SameSession_Proceeds(t *testing.T) {
	home := t.TempDir()
	writeHookScanWatcherPidfile(t, home, os.Getpid(), "my-session")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "my-session")

	issues := []bd.Issue{
		{ID: "msg-1", IssueType: "message", Assignee: "steward", Status: "open"},
	}
	stdout, _, code := runHookScanWithHome(t, home, issues, []string{"--id=steward"})
	if code != 0 {
		t.Fatalf("exit code %d, want 0 (caller is the session of record): stdout=%q", code, stdout)
	}
	if !strings.Contains(stdout, "id: steward") {
		t.Errorf("stdout %q missing id line", stdout)
	}
	if !strings.Contains(stdout, "unread: 1") {
		t.Errorf("stdout %q missing unread:1", stdout)
	}
}

func TestHookScanStewardGuard_NoPidfile_Proceeds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CODE_SESSION_ID", "any-session")

	stdout, _, code := runHookScanWithHome(t, home, nil, []string{"--id=steward"})
	if code != 0 {
		t.Fatalf("exit code %d, want 0 (no pidfile means no session-of-record to protect): stdout=%q", code, stdout)
	}
	if !strings.Contains(stdout, "id: steward") {
		t.Errorf("stdout %q missing id line", stdout)
	}
}

// ── --hint-id (agent-teams-c4i9.20.44.1) ────────────────────────────────────

func TestHookScanHintIDResolvesUnmatchedPathOneBDCall(t *testing.T) {
	issues := []bd.Issue{
		{ID: "at-hint", Title: "Hinted", Description: "worktree: /elsewhere\n"},
		{ID: "msg-1", IssueType: "message", Assignee: "at-hint", Status: "open"},
	}
	stdout, argvs := runHookScanRecording(t, issues, []string{"/no/such/path", "--session-id", "untied", "--hint-id", "at-hint"})
	assertOneInfraList(t, argvs)
	if withoutClockLine(stdout) != "id: at-hint\nunread: 1\n" {
		t.Errorf("stdout %q, want id: at-hint / unread: 1", stdout)
	}
}

func TestHookScanHintIDClosedOrMissingFallsThroughToPath(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{{ID: "at-path", Description: "worktree: " + path}}

	// Not in the open list (closed or nonexistent): the path match wins.
	stdout, _, code := runHookScan(t, issues, []string{path, "--hint-id", "at-closed"})
	if code != 0 || withoutClockLine(stdout) != "id: at-path\nunread: 0\n" {
		t.Errorf("path fallback: code=%d stdout=%q", code, stdout)
	}
	// Nothing matches either: no output, exit 0.
	stdout, _, code = runHookScan(t, issues, []string{"/no/such/path", "--hint-id", "at-closed"})
	if code != 0 || stdout != "" {
		t.Errorf("no match: code=%d stdout=%q, want empty exit 0", code, stdout)
	}
}

func TestHookScanSessionTieBeatsHintBeatsPath(t *testing.T) {
	path := "/a/b/wt"
	issues := []bd.Issue{
		{ID: "at-tied", Description: "worktree: /x\nsession: sess-1\n"},
		{ID: "at-hint", Description: "worktree: /y\n"},
		{ID: "at-path", Description: "worktree: " + path + "\n"},
	}
	stdout, _, _ := runHookScan(t, issues, []string{path, "--session-id", "sess-1", "--hint-id", "at-hint"})
	if !strings.Contains(stdout, "id: at-tied") {
		t.Errorf("tie vs hint: stdout %q, want id: at-tied", stdout)
	}
	stdout, _, _ = runHookScan(t, issues, []string{path, "--session-id", "sess-untied", "--hint-id", "at-hint"})
	if !strings.Contains(stdout, "id: at-hint") {
		t.Errorf("hint vs path: stdout %q, want id: at-hint", stdout)
	}
}

func TestHookScanHintIDAndIDMutuallyExclusive(t *testing.T) {
	_, _, code := runHookScan(t, nil, []string{"--id=steward", "--hint-id", "at-x"})
	if code != 2 {
		t.Errorf("exit code %d, want 2 (usage error)", code)
	}
}
