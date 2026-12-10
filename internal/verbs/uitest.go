package verbs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/workspaceconfig"
)

// Exit codes of `ateam live-test` (alias `ui-test`). The numbers are frozen by
// the contract; callers branch on them.
const (
	uiExitFailed     = 2 // bead closed without a verdict, or closed failed
	uiExitPending    = 3 // timeout reached, bead still open
	uiExitQuestion   = 4 // bead blocked on a question: comment
	uiExitIneligible = 5 // feature off, non-GitHub origin, or Dispatcher rejected the repo
	uiExitNotPushed  = 6 // HEAD is not on origin
	uiExitNoEvidence = 7 // verdict exists but the kind's required evidence is missing
	uiExitPoolFull   = 8 // Dispatcher refused the run: every Socotra pool tenant is leased (POOL_FULL)
)

// uiPoolFullPrefix is the contract's POOL_FULL_PREFIX (Dispatcher
// src/lib/socotra-pool.contract.ts). The full text is `POOL_FULL (<leased>/<cap> leased)`.
const uiPoolFullPrefix = "POOL_FULL"

// Live-test job types, Dispatcher's job names. ui-test is the default.
const (
	uiJobUI  = "ui-test"
	uiJobAPI = "api-test"
)

const (
	uiNotConfiguredMsg = "Dispatcher not configured; test locally"
	uiBeadURLPrefix    = "https://dispatcher.mgtinsurance.ai/beads/"
	uiPollInterval     = 30 * time.Second
	uiDefaultTimeout   = 9 * time.Minute
	uiMaxTimeout       = 9*time.Minute + 30*time.Second
	// uiHeaderEnd separates the routing header from the items in the bead
	// description, as in the Dispatcher's own ui-test beads.
	uiHeaderEnd = "---"
)

// RegisterUITestKong registers the `live-test` parent verb onto p, and `ui-test`
// as a hidden alias that runs the same subcommands. The wire name stays
// ui-test: bead type, label, run-tools op, and stop text do not change.
func RegisterUITestKong(p *cli.Parser) {
	p.AddVerb("live-test", "Optional: file a Dispatcher live test (UI or API) and wait for its verdict.", &uiTestCmd{})
	p.AddHiddenVerb("ui-test", "Alias of live-test.", &uiTestCmd{})
}

// uiTestCmd is the kong parent struct for `ateam live-test <subcommand>`. It has
// no Run method: kong would run it for every subcommand (see mail_register.go).
type uiTestCmd struct {
	File  uiTestFileKong  `cmd:"" name:"file" help:"File a live-test bead (--job picks the UI or API job) for a pushed branch in the Dispatcher's beads database; prints the bead id."`
	Wait  uiTestWaitKong  `cmd:"" name:"wait" help:"Wait up to --timeout for the bead's verdict, then write it and its evidence (screenshots or transcript.json) under --out. Exit 7 means the job type's evidence is missing. Exit 8 means the Socotra tenant pool is full: the POOL_FULL line is printed to stderr and written to failure.md; nothing ran, retry later."`
	Watch uiTestWatchKong `cmd:"" name:"watch" help:"Watch a live-test bead and mail its stop events (question, blocked, done, failed, expired) to the initiative."`
	Reply uiTestReplyKong `cmd:"" name:"reply" help:"Answer the tester's question on a live-test bead; prints '<id> <status>'."`
}

// uiTestDeps are the seams that keep `ui-test` off the network and the clock
// in tests. A nil field takes the production default.
type uiTestDeps struct {
	// git runs `git -C dir args...`, returning stdout and the exit status. err
	// is set only when git could not run at all.
	git func(dir string, args ...string) (stdout string, code int, err error)
	// fileBead runs `bd create` against the Dispatcher database and returns the id.
	fileBead func(dir, actor, title string, labels []string, body string) (string, error)
	// bdRead runs `bd -C dir args...` and returns stdout only; stderr is kept
	// out of the JSON and surfaces in err.
	bdRead func(dir string, args ...string) ([]byte, error)
	// bdWrite runs `bd -C dir args... --actor actor` and returns stdout; stderr
	// surfaces in err. It is never retried: a retried comment posts twice.
	bdWrite func(dir, actor string, args ...string) ([]byte, error)
	now     func() time.Time
	sleep   func(time.Duration)
	// httpDo performs one screenshot GET.
	httpDo func(*http.Request) (*http.Response, error)
	// watch holds the stop-watcher seams used by `ui-test file`.
	watch *uiWatchDeps
}

func (d *uiTestDeps) resolved() uiTestDeps {
	var r uiTestDeps
	if d != nil {
		r = *d
	}
	if r.git == nil {
		r.git = defaultUITestGit
	}
	if r.fileBead == nil {
		r.fileBead = defaultUITestFileBead
	}
	if r.bdRead == nil {
		r.bdRead = defaultUITestBDRead
	}
	if r.bdWrite == nil {
		r.bdWrite = defaultUITestBDWrite
	}
	if r.now == nil {
		r.now = time.Now
	}
	if r.sleep == nil {
		r.sleep = time.Sleep
	}
	if r.httpDo == nil {
		r.httpDo = defaultUITestHTTP
	}
	return r
}

// uiTestSettings is the resolved Dispatcher configuration.
type uiTestSettings struct {
	beadsDir, actor string
}

// resolveUITestSettings reads dispatcher_beads and the dispatcher actor (env
// ATEAM_DISPATCHER_ACTOR beats the dispatcher_actor key). An unset or empty
// dispatcher_beads is "not configured" (ok=false, nil error): the feature is
// an optional add-on, so that is never a failure. A set dispatcher_beads with
// no actor is an error naming the key.
func resolveUITestSettings(home string) (s uiTestSettings, ok bool, err error) {
	beads, set, err := workspaceconfig.DispatcherBeads(home)
	if err != nil {
		return s, false, fmt.Errorf("live-test: %w", err)
	}
	s.beadsDir = strings.TrimSpace(beads)
	if !set || s.beadsDir == "" {
		return s, false, nil
	}
	if s.actor = strings.TrimSpace(os.Getenv(dispatcherActorEnv)); s.actor == "" {
		actor, set, err := workspaceconfig.DispatcherActor(home)
		if err != nil {
			return s, false, fmt.Errorf("live-test: %w", err)
		}
		if s.actor = strings.TrimSpace(actor); !set || s.actor == "" {
			return s, false, fmt.Errorf("live-test: dispatcher_beads is set but dispatcher_actor is not set in %s/%s (or set $%s)",
				home, workspaceconfig.FileName, dispatcherActorEnv)
		}
	}
	if strings.HasPrefix(s.actor, "agent:") {
		return s, false, fmt.Errorf("live-test: dispatcher actor %q is an agent actor, which the Dispatcher never autostarts; use your own account email", s.actor)
	}
	return s, true, nil
}

// uiTestGate runs the OPTIONAL ADD-ON RULE: it returns the settings, or a
// *cli.SilentError with exit 5 after printing the opt-out message.
func uiTestGate(ctx *cli.Context) (uiTestSettings, error) {
	s, ok, err := resolveUITestSettings(ctx.Home)
	if err != nil {
		return s, err
	}
	if !ok {
		fmt.Fprintln(ctx.Stderr, uiNotConfiguredMsg)
		return s, cli.Silent(uiExitIneligible)
	}
	return s, nil
}

var (
	githubHTTPSRE = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)
	githubSSHRE   = regexp.MustCompile(`^git@github\.com:([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)
)

// normalizeGitHubOrigin returns the https://github.com/<org>/<repo>.git form
// of a GitHub origin URL (https or scp-style ssh) and the repo name. ok is
// false for any other origin.
func normalizeGitHubOrigin(origin string) (url, repo string, ok bool) {
	origin = strings.TrimSpace(origin)
	m := githubHTTPSRE.FindStringSubmatch(origin)
	if m == nil {
		m = githubSSHRE.FindStringSubmatch(origin)
	}
	if m == nil {
		return "", "", false
	}
	return "https://github.com/" + m[1] + "/" + m[2] + ".git", m[2], true
}

// uiTestBeadBody composes the bead description: the routing header the
// Dispatcher parses, a "---" line, then the items verbatim. job names the bead
// type (ui-test or api-test); empty means ui-test.
func uiTestBeadBody(repoURL, branch, sha, scope, testUser, job, items string) string {
	return uiTestBeadBodyNeeds(repoURL, branch, sha, scope, testUser, job, nil, items)
}

// uiTestBeadBodyNeeds is uiTestBeadBody with an optional "needs:" header line.
// An empty needs adds no line, so the body is byte-identical to one filed
// before --needs existed.
func uiTestBeadBodyNeeds(repoURL, branch, sha, scope, testUser, job string, needs []string, items string) string {
	return uiTestBeadBodyTarget(repoURL, branch, sha, scope, testUser, job, needs, "", items)
}

// uiTestBeadBodyTarget is uiTestBeadBodyNeeds with an optional "target:" line
// after needs:. An empty target adds no line.
func uiTestBeadBodyTarget(repoURL, branch, sha, scope, testUser, job string, needs []string, target, items string) string {
	if job == "" {
		job = uiJobUI
	}
	lines := []string{
		"repo: " + repoURL,
		"branch: " + branch,
		"sha: " + sha,
		"type: " + job,
	}
	lines = append(lines,
		"agent: tester",
		"fix: none",
		"scope: "+scope,
	)
	if testUser != "" {
		lines = append(lines, "test_user: "+testUser)
	}
	if len(needs) > 0 {
		lines = append(lines, "needs: "+strings.Join(needs, ","))
	}
	if target != "" {
		lines = append(lines, "target: "+target)
	}
	lines = append(lines, uiHeaderEnd)
	return strings.Join(lines, "\n") + "\n" + items
}

// uiTestFileKong implements `ateam ui-test file`.
type uiTestFileKong struct {
	Worktree   string   `name:"worktree" required:"" help:"Absolute path of the worktree whose pushed HEAD is tested."`
	Scope      string   `name:"scope" required:"" help:"Apps in scope, written to the bead's scope: line."`
	ItemsFile  string   `name:"items-file" required:"" help:"File holding the items to verify, appended verbatim to the bead body."`
	Job        string   `name:"job" default:"ui-test" help:"Dispatcher job to file: ui-test (browser screenshots, default) or api-test (request/response transcript)."`
	TestUser   string   `name:"test-user" help:"Email of the test user, written to the bead's test_user: line."`
	Needs      []string `name:"needs" sep:"," help:"Optional Dispatcher fixtures: socotra-tenant (lease a pool tenant) and rating (public app URL; requires socotra-tenant). Comma-separated. Exit 8 when the pool is full (POOL_FULL)."`
	Target     string   `name:"target" help:"Deployed preview to drive instead of a local server: main, or the bare https origin of a branch preview alias (remote scopes only, e.g. shadowfax-remote, mithril-remote)."`
	Title      string   `name:"title" help:"Bead title suffix; defaults to the branch name."`
	Initiative string   `name:"initiative" help:"Initiative to mail the stop events to (local filing only); default: the owner of --worktree, else of the current directory."`

	deps *uiTestDeps
}

// Run files the bead and prints its id. Check order: config (exit 5, or 1 for
// a missing actor), origin form (exit 5), pushed (exit 6), then file.
func (c *uiTestFileKong) Run(ctx *cli.Context) error {
	d := c.deps.resolved()
	rt, inRun := uiRunToolsFromEnv()
	var settings uiTestSettings
	if !inRun {
		var err error
		if settings, err = uiTestGate(ctx); err != nil {
			return err
		}
	}
	job, err := c.job()
	if err != nil {
		return err
	}
	needs, err := c.validNeeds()
	if err != nil {
		return err
	}

	if err := c.validTarget(len(needs) > 0); err != nil {
		return err
	}

	originOut, code, err := d.git(c.Worktree, "remote", "get-url", "origin")
	if err != nil {
		return fmt.Errorf("live-test file: git: %w", err)
	}
	repoURL, repo, ok := normalizeGitHubOrigin(originOut)
	if code != 0 || !ok {
		fmt.Fprintln(ctx.Stderr, "live-test file: origin is not a GitHub repository; test locally")
		return cli.Silent(uiExitIneligible)
	}

	branch, sha, err := uiTestHead(d, c.Worktree)
	if err != nil {
		return err
	}
	if _, code, err := d.git(c.Worktree, "fetch", "origin", branch); err != nil {
		return fmt.Errorf("live-test file: git fetch: %w", err)
	} else if code != 0 {
		fmt.Fprintf(ctx.Stderr, "live-test file: branch %s is not on origin; push it first (git push -u origin %s)\n", branch, branch)
		return cli.Silent(uiExitNotPushed)
	}
	_, code, err = d.git(c.Worktree, "merge-base", "--is-ancestor", sha, "origin/"+branch)
	if err != nil {
		return fmt.Errorf("live-test file: git merge-base: %w", err)
	}
	if code != 0 {
		fmt.Fprintf(ctx.Stderr, "live-test file: HEAD %s is not on origin/%s; push it first (git push origin %s)\n", sha, branch, branch)
		return cli.Silent(uiExitNotPushed)
	}

	items, err := os.ReadFile(c.ItemsFile)
	if err != nil {
		// A plain error (exit 1): a usage error exits 2, which callers read as FAILED.
		return fmt.Errorf("live-test file: --items-file %q: %v", c.ItemsFile, err)
	}
	title := c.Title
	if title == "" {
		title = branch
	}
	if inRun {
		return c.fileViaRunTools(ctx, d, rt, job, needs, branch, sha, string(items))
	}
	labels := []string{"type:" + job, "agent:tester", "repo:" + repo}
	id, err := d.fileBead(settings.beadsDir, settings.actor, job+": "+title, labels,
		uiTestBeadBodyTarget(repoURL, branch, sha, c.Scope, c.TestUser, job, needs, c.Target, string(items)))
	if err != nil {
		return fmt.Errorf("live-test file: %w", err)
	}
	fmt.Fprintln(ctx.Stdout, id)
	startUITestWatch(ctx, d.watch.resolved(), id, c.Initiative, c.Worktree)
	return nil
}

// job returns the validated --job; an empty value means ui-test. An unknown
// value is a usage error.
func (c *uiTestFileKong) job() (string, error) {
	switch c.Job {
	case "", uiJobUI:
		return uiJobUI, nil
	case uiJobAPI:
		return uiJobAPI, nil
	}
	return "", cli.Usagef("live-test file: --job must be %s or %s, got %q", uiJobUI, uiJobAPI, c.Job)
}

// Dispatcher test needs, copied from its contract (src/lib/test-kind.ts).
const (
	uiNeedTenant = "socotra-tenant"
	uiNeedRating = "rating"
	// uiNeedsRatingRefusal is Dispatcher's needsRefusal text for rating without socotra-tenant.
	uiNeedsRatingRefusal = "needs rating requires needs socotra-tenant: without a leased tenant the test runs on the shared main staging tenant, is rated by main, and gets no public port"
)

// validTarget checks --target: empty, "main", or a bare https origin (no port,
// userinfo, query, fragment, or path beyond "/"). The host pattern is
// Dispatcher's to enforce. hasNeeds is true when --needs was given.
func (c *uiTestFileKong) validTarget(hasNeeds bool) error {
	t := c.Target
	if t == "" {
		return nil
	}
	if hasNeeds {
		return cli.Usagef("live-test file: --needs is not supported with --target: it configures a local server")
	}
	if t == "main" {
		return nil
	}
	bad := cli.Usagef("live-test file: --target must be main or a bare https origin like https://app-git-branch.example.com, got %q", t)
	if strings.IndexFunc(t, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
		return bad
	}
	u, err := url.Parse(t)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Port() != "" || u.User != nil ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(t, "#") ||
		(u.Path != "" && u.Path != "/") || u.Opaque != "" {
		return bad
	}
	return nil
}

// validNeeds returns the deduplicated --needs values in the order given. An
// unknown value, or rating without socotra-tenant, is a usage error (exit 2).
func (c *uiTestFileKong) validNeeds() ([]string, error) {
	var needs []string
	for _, n := range c.Needs {
		n = strings.TrimSpace(n)
		if n != uiNeedTenant && n != uiNeedRating {
			return nil, cli.Usagef("live-test file: --needs must be %s or %s (comma-separated), got %q", uiNeedTenant, uiNeedRating, n)
		}
		if !slices.Contains(needs, n) {
			needs = append(needs, n)
		}
	}
	if slices.Contains(needs, uiNeedRating) && !slices.Contains(needs, uiNeedTenant) {
		return nil, cli.Usagef("live-test file: %s", uiNeedsRatingRefusal)
	}
	return needs, nil
}

// uiTestHead returns the current branch and full HEAD sha of worktree.
func uiTestHead(d uiTestDeps, worktree string) (branch, sha string, err error) {
	out, code, err := d.git(worktree, "branch", "--show-current")
	if err != nil || code != 0 || strings.TrimSpace(out) == "" {
		return "", "", fmt.Errorf("live-test file: %s is not on a branch", worktree)
	}
	branch = strings.TrimSpace(out)
	out, code, err = d.git(worktree, "rev-parse", "HEAD")
	if err != nil || code != 0 {
		return "", "", fmt.Errorf("live-test file: cannot resolve HEAD in %s", worktree)
	}
	return branch, strings.TrimSpace(out), nil
}

func defaultUITestGit(dir string, args ...string) (string, int, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.String(), exitErr.ExitCode(), nil
	}
	return stdout.String(), 0, err
}

// uiTestBDEnv is the environment every Dispatcher bd call runs with: the same
// TLS and events-journal settings as the run-bead calls of dispatch --cloud
// (runBeadEnv), plus cgo DNS. It never sets or reads BEADS_DOLT_PASSWORD: bd
// reads ~/.config/beads/credentials.
func uiTestBDEnv() []string {
	return append(append(os.Environ(), runBeadEnv...), "GODEBUG=netdns=cgo")
}

// defaultUITestFileBead runs
//
//	bd -C <dir> create --title <title> --type task --priority 1
//	  --assignee agent:tester --labels <labels> --actor <actor>
//	  --body-file <tmp> --silent
//
// through createJournaledBead: the Dispatcher starts a bead only from its
// events-journal row, so a missing row closes the bead and fails.
func defaultUITestFileBead(dir, actor, title string, labels []string, body string) (string, error) {
	id, err := createJournaledBead(dir, uiTestBDEnv(), "ateam-ui-test-*.txt",
		[]string{
			"--title", title,
			"--type", "task",
			"--priority", "1",
			"--assignee", "agent:tester",
			"--labels", strings.Join(labels, ","),
			"--actor", actor,
		}, body, "created without an events-journal row; closed by ateam ui-test")
	var pce *postCreateError
	if !errors.As(err, &pce) {
		return id, err
	}
	switch {
	case pce.Kind == postCreateCheckFailed:
		return "", fmt.Errorf("bead %s was filed but %s; the Dispatcher may still start it (check bd_events_journal in %s)", pce.ID, pce.Msg, pce.Dir)
	case pce.Closed:
		return "", fmt.Errorf("bead %s was created without an events-journal row and has been closed; run: bd -C %s config set events-journal true", pce.ID, pce.Dir)
	default:
		return "", fmt.Errorf("bead %s was created without an events-journal row and could not be closed (close it manually with bd -C %s close %s): %v", pce.ID, pce.Dir, pce.ID, pce.CloseErr)
	}
}

func defaultUITestBDRead(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("bd", append([]string{"-C", dir}, args...)...)
	cmd.Env = uiTestBDEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// defaultUITestBDWrite runs one bd write as actor. Callers must not retry it.
func defaultUITestBDWrite(dir, actor string, args ...string) ([]byte, error) {
	cmd := exec.Command("bd", append(append([]string{"-C", dir}, args...), "--actor", actor)...)
	cmd.Env = uiTestBDEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return stdout.Bytes(), nil
}

// uiTestBead is the subset of `bd show --json` that wait and reply read.
type uiTestBead struct {
	ID          string   `json:"id"`
	Labels      []string `json:"labels"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	CloseReason string   `json:"close_reason"`
}

// uiTestComment is the subset of `bd comments --json` that wait reads.
type uiTestComment struct {
	Author    string `json:"author"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

var transientBDRE = regexp.MustCompile(`(?i)i/o timeout|timed out|timeout|no such host|temporary failure in name resolution|dns`)

// uiTestRead runs one bd read, retrying once on a DNS or i/o timeout, and
// returns its stdout.
func uiTestRead(d uiTestDeps, dir string, args ...string) ([]byte, error) {
	out, err := d.bdRead(dir, args...)
	if err != nil && transientBDRE.MatchString(err.Error()) {
		out, err = d.bdRead(dir, args...)
	}
	if err != nil {
		return nil, fmt.Errorf("bd %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// uiTestFetchBead reads the bead; `bd show --json` prints an array of one.
func uiTestFetchBead(d uiTestDeps, dir, id string) (uiTestBead, error) {
	out, err := uiTestRead(d, dir, "show", id, "--json")
	if err != nil {
		return uiTestBead{}, err
	}
	var beads []uiTestBead
	if err := json.Unmarshal(out, &beads); err != nil {
		return uiTestBead{}, fmt.Errorf("bd show %s: decode: %w", id, err)
	}
	if len(beads) == 0 {
		return uiTestBead{}, fmt.Errorf("bd show %s: no such bead", id)
	}
	return beads[0], nil
}

func uiTestFetchComments(d uiTestDeps, dir, id string) ([]uiTestComment, error) {
	out, err := uiTestRead(d, dir, "comments", id, "--json")
	if err != nil {
		return nil, err
	}
	var comments []uiTestComment
	if err := json.Unmarshal(out, &comments); err != nil {
		return nil, fmt.Errorf("bd comments %s: decode: %w", id, err)
	}
	sort.SliceStable(comments, func(i, j int) bool { return comments[i].CreatedAt < comments[j].CreatedAt })
	return comments, nil
}

var uiRunLineRE = regexp.MustCompile(`^run:\s*(\S+)`)

// uiTestVerdict returns the newest agent:tester comment whose first line is
// "run: <runId>", and that run id.
func uiTestVerdict(comments []uiTestComment) (c uiTestComment, runID string, ok bool) {
	for i := len(comments) - 1; i >= 0; i-- {
		if comments[i].Author != "agent:tester" {
			continue
		}
		first, _, _ := strings.Cut(comments[i].Text, "\n")
		if m := uiRunLineRE.FindStringSubmatch(strings.TrimSpace(first)); m != nil {
			return comments[i], m[1], true
		}
	}
	return c, "", false
}

// uiIsJobAuthor reports whether a comment author is a live-test job. The
// Dispatcher authors a run's comments as job:<job>, so a ui-test run speaks as
// job:ui-test and an api-test run as job:api-test.
func uiIsJobAuthor(author string) bool {
	return author == "job:"+uiJobUI || author == "job:"+uiJobAPI
}

var ineligibleReasonRE = regexp.MustCompile(`(?i)no such job|job not found|catalog|unknown (job|type)`)

// uiNoCatalogMarker is the Dispatcher log line for a repo with no ui-test job.
const uiNoCatalogMarker = "resolve failed: job not found"

// uiTestIneligible reports whether the repo has no ui-test catalog in the
// Dispatcher: the newest live-test job comment shows a failed job resolve, or the
// newest comment starting rejected: or not started: matches the regex.
func uiTestIneligible(comments []uiTestComment) (reason string, ok bool) {
	for i := len(comments) - 1; i >= 0; i-- {
		if uiIsJobAuthor(comments[i].Author) {
			if strings.Contains(comments[i].Text, uiNoCatalogMarker) {
				return comments[i].Text, true
			}
			break
		}
	}
	for i := len(comments) - 1; i >= 0; i-- {
		text := strings.TrimSpace(comments[i].Text)
		switch {
		case strings.HasPrefix(text, "rejected:"):
			return text, true
		case strings.HasPrefix(text, "not started:"):
			return text, ineligibleReasonRE.MatchString(text)
		}
	}
	return "", false
}

// uiTestHeaderField returns the value of key in the bead description's header
// (the lines before the first "---").
func uiTestHeaderField(description, key string) string {
	for _, line := range strings.Split(description, "\n") {
		line = strings.TrimSpace(line)
		if line == uiHeaderEnd {
			return ""
		}
		if v, ok := strings.CutPrefix(line, key+":"); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// uiTestWaitKong implements `ateam ui-test wait`.
type uiTestWaitKong struct {
	ID      string        `arg:"" name:"bead-id" help:"The live-test bead id printed by 'live-test file'."`
	Out     string        `name:"out" required:"" help:"Directory that receives verdict.md (and failure.md, transcript.json, or screenshots/)."`
	Timeout time.Duration `name:"timeout" default:"9m" help:"How long to wait for the verdict (max 9m30s). Exit 3 when it elapses."`

	deps *uiTestDeps
}

// Validate rejects an out-of-range --timeout before any bd call.
func (c *uiTestWaitKong) Validate() error {
	if c.Timeout <= 0 || c.Timeout > uiMaxTimeout {
		return cli.Usagef("live-test wait: --timeout must be greater than 0 and at most %s, got %s", uiMaxTimeout, c.Timeout)
	}
	return nil
}

// Run polls the bead every 30s until it has a verdict, fails, asks a
// question, or --timeout elapses.
func (c *uiTestWaitKong) Run(ctx *cli.Context) error {
	d := c.deps.resolved()
	rt, inRun := uiRunToolsFromEnv()
	var settings uiTestSettings
	if inRun {
		rt.bead = c.ID
	} else {
		var err error
		if settings, err = uiTestGate(ctx); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(c.Out, 0o755); err != nil {
		return fmt.Errorf("live-test wait: --out: %w", err)
	}
	out, err := filepath.Abs(c.Out)
	if err != nil {
		return fmt.Errorf("live-test wait: --out: %w", err)
	}

	deadline := d.now().Add(c.Timeout)
	for {
		var bead uiTestBead
		var comments []uiTestComment
		var err error
		if inRun {
			bead, comments, err = rt.beadGet(d, c.ID)
		} else if bead, err = uiTestFetchBead(d, settings.beadsDir, c.ID); err == nil {
			comments, err = uiTestFetchComments(d, settings.beadsDir, c.ID)
		}
		if err != nil {
			return fmt.Errorf("live-test wait: %w", err)
		}
		switch bead.Status {
		case "closed":
			return c.finish(ctx, d, rt, bead, comments, out)
		case "blocked":
			if q, ok := uiTestPendingQuestion(comments); ok {
				fmt.Fprintln(ctx.Stdout, uiRedactArtifactURLs(strings.TrimSpace(q)))
				return cli.Silent(uiExitQuestion)
			}
		}
		remaining := deadline.Sub(d.now())
		if remaining <= 0 {
			fmt.Fprintf(ctx.Stderr, "live-test wait: bead %s is still %s; run the same command again\n", c.ID, bead.Status)
			return cli.Silent(uiExitPending)
		}
		d.sleep(min(uiPollInterval, remaining))
	}
}

// uiTestPendingQuestion returns the newest comment whose first non-empty line
// starts with "question:" (any case), among the trailing run of "agent:tester"
// comments. A comment by any other author ends the run, so an answer from the
// host, another agent, or a Dispatcher job clears the question. comments must
// be sorted oldest first.
func uiTestPendingQuestion(comments []uiTestComment) (string, bool) {
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if c.Author != "agent:tester" {
			return "", false
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Text)), "question:") {
			return c.Text, true
		}
	}
	return "", false
}

// finish maps a closed bead to an exit code and writes the output files.
func (c *uiTestWaitKong) finish(ctx *cli.Context, d uiTestDeps, rt *uiRunTools, bead uiTestBead, comments []uiTestComment, out string) error {
	verdict, runID, hasVerdict := uiTestVerdict(comments)
	if hasVerdict && !uiTestClosedFailed(bead.CloseReason) {
		return c.writeVerdict(ctx, d, rt, bead, comments, verdict, runID, out)
	}
	if line, ok := uiTestPoolFull(bead, comments); ok {
		path := filepath.Join(out, "failure.md")
		if err := os.WriteFile(path, []byte(line+"\n"), 0o644); err != nil {
			return fmt.Errorf("live-test wait: %w", err)
		}
		fmt.Fprintln(ctx.Stdout, path)
		fmt.Fprintln(ctx.Stderr, line)
		return cli.Silent(uiExitPoolFull)
	}
	if reason, ok := uiTestIneligible(comments); ok {
		fmt.Fprintf(ctx.Stderr, "live-test wait: Dispatcher cannot run this repo (%s); test locally\n", firstLine(reason))
		return cli.Silent(uiExitIneligible)
	}
	text := "bead " + c.ID + " closed without a verdict comment"
	for i := len(comments) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(comments[i].Text), "answer:") {
			continue
		}
		if strings.HasPrefix(comments[i].Author, "job:") || strings.HasPrefix(strings.TrimSpace(comments[i].Text), "rejected:") {
			text = uiRedactArtifactURLs(comments[i].Text)
			break
		}
	}
	path := filepath.Join(out, "failure.md")
	if err := os.WriteFile(path, []byte(text+"\n"), 0o644); err != nil {
		return fmt.Errorf("live-test wait: %w", err)
	}
	fmt.Fprintln(ctx.Stdout, path)
	return cli.Silent(uiExitFailed)
}

// uiTestPoolFull returns the verbatim POOL_FULL line of a bead the Dispatcher
// refused because every pool tenant was leased. Dispatcher raises it in
// startRun, after the bead is filed, and records it as a "not started: <reason>"
// comment (start-failure.ts) or in the close reason. Only that exact text counts,
// and only in the newest comment written by Dispatcher or a job, or in the close
// reason, so an older comment or a person quoting the text cannot turn a later
// failure into this outcome. The "not started: " prefix is stripped so the line
// reads as the contract text.
func uiTestPoolFull(bead uiTestBead, comments []uiTestComment) (string, bool) {
	find := func(text string) (string, bool) {
		for _, l := range strings.Split(text, "\n") {
			rest, ok := strings.CutPrefix(strings.TrimSpace(l), "not started:")
			if !ok {
				continue
			}
			if rest = strings.TrimSpace(rest); strings.HasPrefix(rest, uiPoolFullPrefix) {
				return rest, true
			}
		}
		return "", false
	}
	for i := len(comments) - 1; i >= 0; i-- {
		if a := comments[i].Author; a == "dispatcher" || strings.HasPrefix(a, "job:") {
			if line, ok := find(comments[i].Text); ok {
				return line, true
			}
			break
		}
	}
	return find(bead.CloseReason)
}

// uiTestClosedFailed reports whether the Dispatcher closed the bead as failed.
// It writes the close reason "failed", so match that word at the start; a
// reason such as "passed, 0 failed checks" keeps the verdict.
func uiTestClosedFailed(closeReason string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(closeReason)), "failed")
}

// uiRedactArtifactURLs keeps the name on each "artifact: <name> <url>" line and
// drops the URL, which is a signed bearer link good for seven days.
func uiRedactArtifactURLs(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if rest, ok := strings.CutPrefix(t, "artifact:"); ok {
			rest = strings.TrimSpace(rest)
			if cut := strings.LastIndexAny(rest, " \t"); cut >= 0 {
				rest = strings.TrimSpace(rest[:cut])
			} else {
				rest = ""
			}
			lines[i] = "artifact: " + rest + " <url redacted>"
		}
	}
	return strings.Join(lines, "\n")
}

// writeVerdict downloads the run's evidence (screenshots and transcript.json),
// writes verdict.md, and prints its path followed by one evidence path per
// line. The bead's type: picks the rule: ui-test needs at least one PNG and none
// missing; api-test needs a transcript.json with at least one call. Otherwise
// exit 7.
func (c *uiTestWaitKong) writeVerdict(ctx *cli.Context, d uiTestDeps, rt *uiRunTools, bead uiTestBead, comments []uiTestComment, verdict uiTestComment, runID, out string) error {
	shots := uiDownloadShots(d, rt, comments, runID, out)
	if shots.Err != nil {
		return fmt.Errorf("live-test wait: evidence: %w", shots.Err)
	}
	job := uiTestHeaderField(bead.Description, "type")
	if job == "" {
		job = uiJobUI
	}
	evidence := shots.evidencePaths()
	var b strings.Builder
	fmt.Fprintf(&b, "bead: %s\nurl: %s%s\nrun: %s\nbranch: %s\nsha: %s\n",
		bead.ID, uiBeadURLPrefix, bead.ID, runID,
		uiTestHeaderField(bead.Description, "branch"), uiTestHeaderField(bead.Description, "sha"))
	if job != uiJobUI {
		b.WriteString("type: " + job + "\n")
	}
	b.WriteString("evidence:\n")
	for _, p := range evidence {
		b.WriteString(p + "\n")
	}
	b.WriteString("screenshots:\n")
	for _, p := range shots.Paths {
		b.WriteString(p + "\n")
	}
	b.WriteString("missing:\n")
	for _, m := range shots.Missing {
		b.WriteString(m + "\n")
	}
	b.WriteString("\n" + verdict.Text)
	if !strings.HasSuffix(verdict.Text, "\n") {
		b.WriteString("\n")
	}
	path := filepath.Join(out, "verdict.md")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("live-test wait: %w", err)
	}
	fmt.Fprintln(ctx.Stdout, path)
	for _, p := range evidence {
		fmt.Fprintln(ctx.Stdout, p)
	}
	if !shots.satisfies(job) {
		return cli.Silent(uiExitNoEvidence)
	}
	return nil
}

func firstLine(s string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return first
}

// uiTestReplyKong implements `ateam ui-test reply`.
type uiTestReplyKong struct {
	ID   string `arg:"" name:"bead-id" help:"The live-test bead id the tester asked its question on."`
	Text string `name:"text" help:"The answer text. Use this or --file."`
	File string `name:"file" help:"File holding the answer text. Use this or --text."`

	deps *uiTestDeps
}

// Validate requires exactly one of --text and --file.
func (c *uiTestReplyKong) Validate() error {
	if (c.Text == "") == (c.File == "") {
		return cli.Usagef("live-test reply: pass exactly one of --text or --file")
	}
	return nil
}

// uiAnswerText returns text unchanged if it starts with "answer:" (any case),
// else prefixed with "answer: ". It matches the Dispatcher's replyFiledBead.
func uiAnswerText(text string) string {
	if strings.HasPrefix(strings.ToLower(text), "answer:") {
		return text
	}
	return "answer: " + text
}

// Run posts the answer and prints "<id> <status>". In a Dispatcher run it posts
// through the run's Dispatcher; otherwise it writes the comment through bd
// against the configured Dispatcher beads database.
func (c *uiTestReplyKong) Run(ctx *cli.Context) error {
	d := c.deps.resolved()
	rt, inRun := uiRunToolsFromEnv()
	var settings uiTestSettings
	if !inRun {
		var err error
		if settings, err = uiTestGate(ctx); err != nil {
			return err
		}
	}
	text := c.Text
	if c.File != "" {
		b, err := os.ReadFile(c.File)
		if err != nil {
			// A plain error (exit 1): a usage error exits 2, which callers read as FAILED.
			return fmt.Errorf("live-test reply: --file %q: %v", c.File, err)
		}
		text = string(b)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return fmt.Errorf("live-test reply: the answer text is empty")
	}
	var status string
	var err error
	if inRun {
		status, err = rt.beadReply(d, c.ID, text)
	} else {
		status, err = c.replyViaBD(d, settings, text)
	}
	if err != nil {
		return fmt.Errorf("live-test reply: %w", err)
	}
	fmt.Fprintf(ctx.Stdout, "%s %s\n", c.ID, status)
	return nil
}

// replyViaBD writes the answer comment through bd as the configured actor and,
// for a blocked bead, moves it to in_progress. It posts at most once.
func (c *uiTestReplyKong) replyViaBD(d uiTestDeps, s uiTestSettings, text string) (string, error) {
	bead, err := uiTestFetchBead(d, s.beadsDir, c.ID)
	if err != nil {
		return "", err
	}
	if bead.Status == "closed" {
		return "", fmt.Errorf("bead %s is closed", c.ID)
	}
	if !slices.Contains(bead.Labels, "type:"+uiJobUI) && !slices.Contains(bead.Labels, "type:"+uiJobAPI) {
		return "", fmt.Errorf("%s is not a ui-test or api-test bead", c.ID)
	}
	tmp, err := os.CreateTemp("", "ateam-ui-test-reply-*.txt")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.WriteString(uiAnswerText(text))
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return "", werr
	}
	if _, err := d.bdWrite(s.beadsDir, s.actor, "comment", c.ID, "--file", tmp.Name(), "--json"); err != nil {
		return "", fmt.Errorf("bd comment %s: %w", c.ID, err)
	}
	status := bead.Status
	if status == "blocked" {
		if _, err := d.bdWrite(s.beadsDir, s.actor, "update", c.ID, "--status", "in_progress", "--json"); err != nil {
			return "", fmt.Errorf("answer posted on %s but status move failed: %w", c.ID, err)
		}
		status = "in_progress"
	}
	return status, nil
}
