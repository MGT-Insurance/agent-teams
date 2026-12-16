package eval

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cost"
	"github.com/mgt-insurance/agent-teams/internal/initiative"
	"github.com/mgt-insurance/agent-teams/internal/workspace"
)

// GradeResult is one JSON object per initiative, one per line, that
// `eval grade` writes to stdout (frozen contract, agent-teams-q7a5.30).
// Sessions come from the initiative's session: lines, not ~/.claude/jobs
// discovery.
//
//	{"initiative":"<id>","sessions":["<uuid>",...],
//	 "missingTranscripts":["<uuid>",...],
//	 "costUSD":<float>,"unpricedModels":["..."],"inputTokens":<int>,
//	 "outputTokens":<int>,"turns":<int>,"toolCalls":<int>,
//	 "elapsedSeconds":<int>,"activeSeconds":<int>,
//	 "leadEdits":{"count":<int>,"events":[{"ts":"<RFC3339>",
//	   "session":"<uuid>","tool":"Edit|Write|NotebookEdit|Bash",
//	   "ref":"<file or command, 200 chars max>"}]},
//	 "laterCorrections":{"checked":<bool>,"commits":[{"sha":"<sha>",
//	   "subject":"<s>","date":"<YYYY-MM-DD>","files":["..."]}],
//	   "unmatchedPRs":["<url>",...],"error":"<s, only on failure>"}}
//
// leadEdits counts only top-level (lead) transcripts, not subagents/: Edit,
// Write, and NotebookEdit calls, and Bash calls that write repo files
// (sed -i, perl -pi/-0pi, > or >> redirects into the worktree, tee, git
// commit). laterCorrections lists commits within 30 days after a PR's merge
// commit that change a line the merge commit added; checked is false when the
// repo or merge commit is not on this machine.
type GradeResult struct {
	Initiative         string           `json:"initiative"`
	Sessions           []string         `json:"sessions"`
	MissingTranscripts []string         `json:"missingTranscripts"`
	CostUSD            float64          `json:"costUSD"`
	UnpricedModels     []string         `json:"unpricedModels"`
	InputTokens        int64            `json:"inputTokens"`
	OutputTokens       int64            `json:"outputTokens"`
	Turns              int              `json:"turns"`
	ToolCalls          int              `json:"toolCalls"`
	ElapsedSeconds     int64            `json:"elapsedSeconds"`
	ActiveSeconds      int64            `json:"activeSeconds"`
	LeadEdits          GradeLeadEdits   `json:"leadEdits"`
	LaterCorrections   GradeCorrections `json:"laterCorrections"`
}

// GradeLeadEdits counts file writes made by lead sessions.
type GradeLeadEdits struct {
	Count  int              `json:"count"`
	Events []GradeEditEvent `json:"events"`
}

// GradeEditEvent is one lead write. Ts is RFC3339; Tool is one of Edit,
// Write, NotebookEdit, Bash; Ref is the file or command, at most 200 chars.
type GradeEditEvent struct {
	Ts      string `json:"ts"`
	Session string `json:"session"`
	Tool    string `json:"tool"`
	Ref     string `json:"ref"`
}

// GradeCorrections lists later commits that changed lines a PR merge added.
type GradeCorrections struct {
	Checked bool                  `json:"checked"`
	Commits []GradeCorrectionItem `json:"commits"`
	// UnmatchedPRs lists PR URLs whose merge commit was not found (or whose
	// URL has no PR number); Checked is false when it is non-empty. Commits
	// still holds the corrections found for the other PRs.
	UnmatchedPRs []string `json:"unmatchedPRs"`
	// Error is the first git failure met while scanning; Checked is false
	// when it is set. Empty when the scan ran clean.
	Error string `json:"error,omitempty"`
}

// GradeCorrectionItem is one correcting commit. Date is YYYY-MM-DD. Files are
// the files where the commit changed a line the merge commit added.
type GradeCorrectionItem struct {
	SHA     string   `json:"sha"`
	Subject string   `json:"subject"`
	Date    string   `json:"date"`
	Files   []string `json:"files"`
}

// correctionWindow is how long after a merge commit a change to its lines
// counts as a correction.
const correctionWindow = 30 * 24 * time.Hour

// activeGap is the longest gap between consecutive transcript records that
// still counts as active time.
const activeGap = 15 * time.Minute

// activeSeconds sums gaps of at most activeGap between consecutive stamps,
// after sorting them.
func activeSeconds(stamps []time.Time) int64 {
	sorted := append([]time.Time(nil), stamps...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Before(sorted[j]) })
	var total time.Duration
	for i := 1; i < len(sorted); i++ {
		if gap := sorted[i].Sub(sorted[i-1]); gap <= activeGap {
			total += gap
		}
	}
	return int64(total.Seconds())
}

// refMax is the longest ref a GradeEditEvent carries.
const refMax = 200

// Grade seams, overridden in tests. Grade reads the initiative bead, local
// transcripts, and local git history; none of them is a judge, model, or
// network call.
var (
	// gradeLoadIssue reads the initiative bead from the global workspace.
	gradeLoadIssue = func(id string) (bd.Issue, error) {
		return bd.ShowIssue(bd.NewClient(workspace.Home()), id)
	}
	// gradeProjectsDir returns the Claude projects directory.
	gradeProjectsDir = func() (string, error) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".claude", "projects"), nil
	}
	// gradeGit runs a read-only git command in repo and returns its stdout.
	gradeGit = func(repo string, args ...string) (string, error) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
		out, err := cmd.Output()
		return string(out), err
	}
)

// Grade writes one GradeResult JSON line per initiative id to w. It returns
// nil only when every id was graded; the CLI prints one stderr line per
// failed id and exits nonzero otherwise. It makes no judge, model, or network
// call.
//
// costUSD prices each model with cost.Cost over the transcripts of every
// listed session and its subagents; inputTokens and outputTokens are the
// plain input and output counts, as in `ateam cost`. turns and toolCalls count
// assistant turns and tool_use blocks across lead and subagent transcripts.
// elapsedSeconds sums each session's first-to-last record span, so a gap
// between resumed sessions does not count, but idle time inside one session
// does. activeSeconds sorts every record timestamp across all listed sessions
// and subagents and sums the gaps between consecutive records that are at most
// activeGap; longer gaps count as idle.
func Grade(ids []string, w io.Writer) error {
	var errs []error
	for _, id := range ids {
		res, err := gradeOne(id)
		if err != nil {
			errs = append(errs, fmt.Errorf("eval grade %s: %w", id, err))
			continue
		}
		line, err := json.Marshal(res)
		if err != nil {
			errs = append(errs, fmt.Errorf("eval grade %s: %w", id, err))
			continue
		}
		if _, err := fmt.Fprintf(w, "%s\n", line); err != nil {
			errs = append(errs, fmt.Errorf("eval grade %s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func gradeOne(id string) (GradeResult, error) {
	iss, err := gradeLoadIssue(id)
	if err != nil {
		return GradeResult{}, err
	}
	fields := initiative.Of(iss)
	projects, err := gradeProjectsDir()
	if err != nil {
		return GradeResult{}, err
	}

	res := GradeResult{
		Initiative:         id,
		Sessions:           []string{},
		MissingTranscripts: []string{},
		UnpricedModels:     []string{},
		LeadEdits:          GradeLeadEdits{Events: []GradeEditEvent{}},
		LaterCorrections:   GradeCorrections{Commits: []GradeCorrectionItem{}},
	}
	usage := map[string]*cost.TokenUsage{}
	usageSeen := map[string]bool{}
	timelineSeen := map[string]bool{}
	var turns, toolCalls int
	var elapsed time.Duration
	var stamps []time.Time

	for _, session := range fields.Sessions {
		res.Sessions = append(res.Sessions, session)
		matches, err := filepath.Glob(filepath.Join(projects, "*", session+".jsonl"))
		if err != nil {
			return GradeResult{}, err
		}
		if len(matches) == 0 {
			res.MissingTranscripts = append(res.MissingTranscripts, session)
			continue
		}
		projectDir := filepath.Dir(matches[0])
		if err := cost.CollectSessionUsage(projectDir, session, usage, usageSeen); err != nil {
			return GradeResult{}, err
		}
		var tl cost.Timeline
		if err := cost.ScanSessionTimeline(projectDir, session, &tl, timelineSeen); err != nil {
			return GradeResult{}, err
		}
		turns += tl.NTurns
		toolCalls += tl.ToolCallCount
		stamps = append(stamps, tl.Stamps...)
		if !tl.Start.IsZero() && tl.End.After(tl.Start) {
			elapsed += tl.End.Sub(tl.Start)
		}
		events, err := leadEditEvents(matches[0], session)
		if err != nil {
			return GradeResult{}, err
		}
		res.LeadEdits.Events = append(res.LeadEdits.Events, events...)
	}
	res.LeadEdits.Count = len(res.LeadEdits.Events)

	unpriced := map[string]bool{}
	for model, u := range usage {
		res.InputTokens += u.InputTokens
		res.OutputTokens += u.OutputTokens
		usd, priced := cost.Cost(model, *u)
		if !priced {
			unpriced[model] = true
			continue
		}
		res.CostUSD += usd
	}
	for m := range unpriced {
		res.UnpricedModels = append(res.UnpricedModels, m)
	}
	sort.Strings(res.UnpricedModels)
	res.Turns = turns
	res.ToolCalls = toolCalls
	res.ElapsedSeconds = int64(elapsed.Seconds())
	res.ActiveSeconds = activeSeconds(stamps)

	res.LaterCorrections = laterCorrections(fields.Repo, fields.PRs)
	return res, nil
}

// ---- lead edits ----

// gradeBlock is one content block of a transcript message.
type gradeBlock struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// gradeRecord is the subset of a transcript line leadEditEvents reads.
type gradeRecord struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Timestamp   string `json:"timestamp"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// leadEditEvents scans the lead (top-level) transcript at path, never a
// subagent transcript, and returns its file-writing tool calls in order.
func leadEditEvents(path, session string) ([]GradeEditEvent, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 64*1024*1024)

	var events []GradeEditEvent
	seen := map[string]bool{} // each turn is written as several lines
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var rec gradeRecord
		if json.Unmarshal(line, &rec) != nil || rec.Type != "assistant" || rec.IsSidechain {
			continue
		}
		var blocks []gradeBlock
		if json.Unmarshal(rec.Message.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type != "tool_use" {
				continue
			}
			if b.ID != "" {
				if seen[b.ID] {
					continue
				}
				seen[b.ID] = true
			}
			ref, ok := editRef(b)
			if !ok {
				continue
			}
			events = append(events, GradeEditEvent{Ts: rec.Timestamp, Session: session, Tool: b.Name, Ref: truncateRef(ref)})
		}
	}
	return events, sc.Err()
}

// editRef reports whether block b writes repo files and, if so, its ref.
func editRef(b gradeBlock) (string, bool) {
	var in struct {
		FilePath     string `json:"file_path"`
		NotebookPath string `json:"notebook_path"`
		Command      string `json:"command"`
	}
	_ = json.Unmarshal(b.Input, &in)
	switch b.Name {
	case "Edit", "Write":
		return in.FilePath, !isScratchTarget(in.FilePath)
	case "NotebookEdit":
		return in.NotebookPath, !isScratchTarget(in.NotebookPath)
	case "Bash":
		if bashWritesRepo(in.Command) {
			return in.Command, true
		}
	}
	return "", false
}

func truncateRef(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > refMax {
		return string(r[:refMax])
	}
	return s
}

var (
	heredocRE     = regexp.MustCompile(`<<-?\s*['"]?(\w+)['"]?`)
	quotedRE      = regexp.MustCompile(`(>>?\s*)?("(?:\\.|[^"\\])*"|'[^']*')`)
	redirectRE    = regexp.MustCompile(`(?:^|[\s;&|(])(?:\d*|&)>>?\s*([^\s;&|<>()]+)`)
	teeRE         = regexp.MustCompile(`(?:^|[\s;&|(])tee\s+(?:-\S+\s+)*([^\s;&|<>()]+)`)
	sedInPlaceRE  = regexp.MustCompile(`(?:^|[\s;&|(])sed\s+(?:-\S+\s+)*-(?:[A-Za-z]*i[A-Za-z]*|-in-place\S*)(?:\s|$)`)
	perlInPlaceRE = regexp.MustCompile(`(?:^|[\s;&|(])perl\s+(?:-\S+\s+)*-[A-Za-z0-9]*i[A-Za-z0-9.]*(?:\s|$)`)
	gitCommitRE   = regexp.MustCompile(`(?:^|[\s;&|(])git\s+(?:-[Cc]\s+\S+\s+)*commit(?:\s|$)`)
)

// scratchPrefixes are write targets that are not repo files: the job scratch
// directory (notes, PR bodies, commit messages) and system temp. Edit, Write,
// NotebookEdit, and Bash writes to them do not count as lead edits.
var scratchPrefixes = []string{
	"/dev/", "/tmp/", "/private/tmp/", "/var/folders/", "/private/var/folders/",
	"$CLAUDE_JOB_DIR", "${CLAUDE_JOB_DIR}", "$TMPDIR", "${TMPDIR}",
	"~/.claude/", "$HOME/.claude/", "${HOME}/.claude/",
}

func isScratchTarget(t string) bool {
	t = strings.Trim(t, `"'`)
	for _, p := range scratchPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return strings.Contains(t, "/.claude/jobs/") || strings.Contains(t, "/.claude/projects/")
}

// maskCommand drops heredoc bodies and replaces quoted strings with filler so
// operators inside text are not read as shell syntax. A quoted string that is
// a redirect target is kept so its path can be checked.
func maskCommand(cmd string) string {
	var kept []string
	var ends []string
	for _, line := range strings.Split(cmd, "\n") {
		if len(ends) > 0 {
			if strings.TrimSpace(line) == ends[0] {
				ends = ends[1:]
			}
			continue
		}
		kept = append(kept, line)
		for _, m := range heredocRE.FindAllStringSubmatch(line, -1) {
			ends = append(ends, m[1])
		}
	}
	text := strings.Join(kept, "\n")
	return quotedRE.ReplaceAllStringFunc(text, func(m string) string {
		if loc := quotedRE.FindStringSubmatchIndex(m); loc != nil && loc[2] >= 0 {
			return m // redirect target: keep
		}
		return "Q"
	})
}

// bashWritesRepo reports whether cmd writes a repo file: sed -i, perl -pi,
// a > or >> redirect, tee, or git commit. Targets under /dev, /tmp, the job
// scratch directory, and ~/.claude are not repo files.
func bashWritesRepo(cmd string) bool {
	text := maskCommand(cmd)
	if sedInPlaceRE.MatchString(text) || perlInPlaceRE.MatchString(text) || gitCommitRE.MatchString(text) {
		return true
	}
	for _, re := range []*regexp.Regexp{redirectRE, teeRE} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if !isScratchTarget(m[1]) {
				return true
			}
		}
	}
	return false
}

// ---- later corrections ----

var prNumberRE = regexp.MustCompile(`/pull/(\d+)`)

// laterCorrections reads git history in repo, read-only. Checked is true only
// when repo is a git repository on this machine and every PR's merge commit
// is found on its default branch.
func laterCorrections(repo string, prURLs []string) GradeCorrections {
	out := GradeCorrections{Commits: []GradeCorrectionItem{}, UnmatchedPRs: []string{}}
	if repo == "" || len(prURLs) == 0 {
		return out
	}
	if _, err := gradeGit(repo, "rev-parse", "--git-dir"); err != nil {
		return out
	}
	byCommit := map[string]*GradeCorrectionItem{}
	var order []string
	for _, url := range prURLs {
		m := prNumberRE.FindStringSubmatch(url)
		if m == nil {
			out.UnmatchedPRs = append(out.UnmatchedPRs, url)
			continue
		}
		found := false
		for _, branch := range defaultBranchCandidates(repo) {
			merge, ok := findMergeCommit(repo, branch, m[1])
			if !ok {
				continue
			}
			found = true
			items, err := correctionsAfter(repo, branch, merge)
			if err != nil {
				if out.Error == "" {
					out.Error = fmt.Sprintf("git history scan failed for %s: %v", url, err)
				}
				break
			}
			for _, it := range items {
				if _, dup := byCommit[it.SHA]; !dup {
					cp := it
					byCommit[it.SHA] = &cp
					order = append(order, it.SHA)
				}
			}
			break
		}
		if !found {
			out.UnmatchedPRs = append(out.UnmatchedPRs, url)
		}
	}
	out.Checked = len(out.UnmatchedPRs) == 0 && out.Error == ""
	for _, sha := range order {
		out.Commits = append(out.Commits, *byCommit[sha])
	}
	return out
}

// releaseVersionFiles are the files every release bumps. A later PR that only
// advances the version line is merge-queue churn, not a correction, so
// correctionsAfter does not track them.
var releaseVersionFiles = []string{
	".claude-plugin/marketplace.json",
	".claude-plugin/plugin.json",
	".codex-plugin/plugin.json",
	"bin/ateam.version",
}

func isReleaseVersionFile(path string) bool {
	for _, suffix := range releaseVersionFiles {
		if path == suffix || strings.HasSuffix(path, "/"+suffix) {
			return true
		}
	}
	return false
}

func defaultBranchCandidates(repo string) []string {
	var cands []string
	if head, err := gradeGit(repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		cands = append(cands, strings.TrimSpace(head))
	}
	cands = append(cands, "origin/main", "main", "origin/master", "master")
	var out []string
	seen := map[string]bool{}
	for _, c := range cands {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		if _, err := gradeGit(repo, "rev-parse", "--verify", "-q", c+"^{commit}"); err == nil {
			out = append(out, c)
		}
	}
	return out
}

type mergeCommit struct {
	sha  string
	date time.Time
}

// findMergeCommit returns the oldest first-parent commit on branch whose
// subject carries "(#<pr>)".
func findMergeCommit(repo, branch, pr string) (mergeCommit, bool) {
	marker := "(#" + pr + ")"
	out, err := gradeGit(repo, "log", branch, "--first-parent", "--fixed-strings", "--grep="+marker,
		"--format=%H%x1f%s%x1f%cI")
	if err != nil {
		return mergeCommit{}, false
	}
	var found mergeCommit
	ok := false
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.Split(line, "\x1f")
		if len(parts) != 3 || !strings.Contains(parts[1], marker) {
			continue
		}
		d, err := time.Parse(time.RFC3339, parts[2])
		if err != nil {
			continue
		}
		found, ok = mergeCommit{sha: parts[0], date: d}, true // keep the last (oldest)
	}
	return found, ok
}

type diffHunk struct{ oldStart, oldCount, newStart, newCount int }

type fileDiff struct {
	path  string
	hunks []diffHunk
}

type commitDiff struct {
	sha, subject string
	date         time.Time
	files        []fileDiff
}

var hunkRE = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

const commitMarker = "@@COMMIT\x1f"

// gitDiffFlags make `git log -p` output parseable by parseCommitDiffs.
var gitDiffFlags = []string{"-p", "-U0", "--no-renames", "--no-color", "--src-prefix=a/", "--dst-prefix=b/",
	"--format=" + commitMarker + "%H%x1f%s%x1f%cI"}

// parseCommitDiffs parses `git log` output produced with gitDiffFlags.
func parseCommitDiffs(text string) []commitDiff {
	var commits []commitDiff
	var cur *commitDiff
	var file *fileDiff
	flushFile := func() {
		if cur != nil && file != nil && len(file.hunks) > 0 {
			cur.files = append(cur.files, *file)
		}
		file = nil
	}
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, commitMarker):
			flushFile()
			if cur != nil {
				commits = append(commits, *cur)
			}
			parts := strings.Split(strings.TrimPrefix(line, commitMarker), "\x1f")
			cur = &commitDiff{}
			if len(parts) == 3 {
				cur.sha, cur.subject = parts[0], parts[1]
				cur.date, _ = time.Parse(time.RFC3339, parts[2])
			}
		case cur == nil:
		case strings.HasPrefix(line, "diff --git "):
			flushFile()
			file = &fileDiff{}
		case file == nil:
		case strings.HasPrefix(line, "--- a/"):
			if file.path == "" {
				file.path = strings.TrimPrefix(line, "--- a/")
			}
		case strings.HasPrefix(line, "+++ b/"):
			file.path = strings.TrimPrefix(line, "+++ b/")
		default:
			if m := hunkRE.FindStringSubmatch(line); m != nil {
				file.hunks = append(file.hunks, diffHunk{
					oldStart: atoiDefault(m[1], 0), oldCount: atoiDefault(m[2], 1),
					newStart: atoiDefault(m[3], 0), newCount: atoiDefault(m[4], 1),
				})
			}
		}
	}
	flushFile()
	if cur != nil {
		commits = append(commits, *cur)
	}
	return commits
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}

// correctionsAfter returns the commits on branch within correctionWindow
// after merge that change a line merge added. It follows each added line
// through later commits, shifting its number past earlier edits, so an edit
// to the line itself (not just the same file) is what counts.
func correctionsAfter(repo, branch string, merge mergeCommit) ([]GradeCorrectionItem, error) {
	args := append([]string{"log", "-1", "--first-parent"}, gitDiffFlags...)
	out, err := gradeGit(repo, append(args, merge.sha)...)
	if err != nil {
		return nil, err
	}
	diffs := parseCommitDiffs(out)
	if len(diffs) == 0 {
		return nil, nil
	}
	tracked := map[string]map[int]bool{}
	var paths []string
	for _, f := range diffs[0].files {
		if isReleaseVersionFile(f.path) {
			continue
		}
		for _, h := range f.hunks {
			for l := h.newStart; l < h.newStart+h.newCount; l++ {
				if tracked[f.path] == nil {
					tracked[f.path] = map[int]bool{}
					paths = append(paths, f.path)
				}
				tracked[f.path][l] = true
			}
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}

	logArgs := append([]string{"log", "--first-parent", "--reverse", "--until=" + merge.date.Add(correctionWindow).Format(time.RFC3339)}, gitDiffFlags...)
	logArgs = append(logArgs, merge.sha+".."+branch, "--")
	logArgs = append(logArgs, paths...)
	out, err = gradeGit(repo, logArgs...)
	if err != nil {
		return nil, err
	}
	var items []GradeCorrectionItem
	for _, c := range parseCommitDiffs(out) {
		var hitFiles []string
		for _, f := range c.files {
			lines := tracked[f.path]
			if len(lines) == 0 {
				continue
			}
			if applyHunks(lines, f.hunks) {
				hitFiles = append(hitFiles, f.path)
			}
		}
		if len(hitFiles) > 0 {
			sort.Strings(hitFiles)
			items = append(items, GradeCorrectionItem{SHA: c.sha, Subject: c.subject, Date: c.date.Format("2006-01-02"), Files: hitFiles})
		}
	}
	return items, nil
}

// applyHunks removes from lines every tracked line the hunks delete or
// replace, renumbers the rest to the post-commit file, and reports whether any
// tracked line was removed.
func applyHunks(lines map[int]bool, hunks []diffHunk) bool {
	hit := false
	next := map[int]bool{}
	for l := range lines {
		removed := false
		shift := 0
		for _, h := range hunks {
			if h.oldCount > 0 && l >= h.oldStart && l < h.oldStart+h.oldCount {
				removed = true
				break
			}
			boundary := h.oldStart
			if h.oldCount > 0 {
				boundary = h.oldStart + h.oldCount - 1
			}
			if l > boundary {
				shift += h.newCount - h.oldCount
			}
		}
		if removed {
			hit = true
			continue
		}
		next[l+shift] = true
	}
	for k := range lines {
		delete(lines, k)
	}
	for k := range next {
		lines[k] = true
	}
	return hit
}
