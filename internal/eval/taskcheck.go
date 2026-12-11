package eval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// TaskCheckResult is the single JSON object `eval task-check` writes to
// stdout (frozen contract, agent-teams-q7a5.30):
//
//	{"task":"<id>","start":{"commit":"<sha>","exit":<int>},
//	 "fix":{"commit":"<sha>","exit":<int>},
//	 "report":{"checked":<bool>,"ok":<bool>},"ok":<bool>}
//
// ok is true only when the pass command fails at the start commit, passes at
// the fix commit, and (when report is set) the report check holds. The
// process exits 0 iff ok.
type TaskCheckResult struct {
	Task   string          `json:"task"`
	Start  TaskCheckCommit `json:"start"`
	Fix    TaskCheckCommit `json:"fix"`
	Report TaskCheckReport `json:"report"`
	OK     bool            `json:"ok"`
}

// TaskCheckCommit is the pass command's outcome at one commit.
type TaskCheckCommit struct {
	Commit string `json:"commit"`
	Exit   int    `json:"exit"`
}

// TaskCheckReport is the report-pattern outcome. Checked is false when the
// task sets no passCheck.report.
type TaskCheckReport struct {
	Checked bool `json:"checked"`
	OK      bool `json:"ok"`
}

// taskCheckGit and taskCheckShell are the external-process seams TaskCheck
// shells out through. Package-level vars so tests substitute fakes and never
// clone a repo or run a real command.
var (
	// taskCheckGit runs git with args inside dir and returns trimmed stdout.
	taskCheckGit = execTaskCheckGit
	// taskCheckShell runs a shell command at dir and returns its exit status.
	// A non-zero exit is not an error; err is non-nil only when the command
	// could not be started.
	taskCheckShell = execTaskCheckShell
)

func execTaskCheckGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func execTaskCheckShell(dir, command string) (int, error) {
	cmd := exec.Command("sh", "-c", command)
	cmd.Dir = dir
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	return 0, err
}

// TaskCheck loads the task file at path, proves its pass check (fails at
// fixtureRef, passes at fixCommit) in two temporary detached worktrees of the
// resolved fixture clone, and writes a TaskCheckResult to w. It removes the
// worktrees on every path and makes no dispatch, judge, or model call. It
// returns a non-nil error when the check does not hold (after writing the
// result) and when setup fails (without writing a result).
func TaskCheck(path string, w io.Writer) error {
	task, err := LoadTaskSpec(path)
	if err != nil {
		return err
	}
	if err := task.ValidateForTaskCheck(); err != nil {
		return fmt.Errorf("eval task-check: task spec %s: %w", path, err)
	}
	root, err := taskRoot(path)
	if err != nil {
		return err
	}
	clone, err := resolveFixtureClone(task.FixtureRepo, fixturesDir())
	if err != nil {
		return fmt.Errorf("eval task-check: %w", err)
	}

	res := TaskCheckResult{Task: task.ID}
	if res.Start, err = checkAtCommit(clone, root, task, task.FixtureRef); err != nil {
		return err
	}
	if res.Fix, err = checkAtCommit(clone, root, task, task.FixCommit); err != nil {
		return err
	}
	if rc := task.PassCheck.Report; rc != nil {
		res.Report.Checked = true
		ok, err := reportHolds(root, rc)
		if err != nil {
			return err
		}
		res.Report.OK = ok
	}
	res.OK = res.Start.Exit != 0 && res.Fix.Exit == 0 && (!res.Report.Checked || res.Report.OK)

	if err := json.NewEncoder(w).Encode(res); err != nil {
		return fmt.Errorf("eval task-check: write result: %w", err)
	}
	if !res.OK {
		return fmt.Errorf("eval task-check: task %s: pass check does not hold (start exit %d, fix exit %d, report checked=%t ok=%t)",
			task.ID, res.Start.Exit, res.Fix.Exit, res.Report.Checked, res.Report.OK)
	}
	return nil
}

// taskRoot returns the agent-teams repo root that repo-relative task paths
// (hidden "from", report referencePath) resolve against: three levels above
// a task file at eval/tasks/<id>.json, else the working directory.
func taskRoot(taskPath string) (string, error) {
	abs, err := filepath.Abs(taskPath)
	if err != nil {
		return "", fmt.Errorf("eval task-check: %w", err)
	}
	dir := filepath.Dir(abs)
	if filepath.Base(dir) == "tasks" && filepath.Base(filepath.Dir(dir)) == "eval" {
		return filepath.Dir(filepath.Dir(dir)), nil
	}
	return os.Getwd()
}

// checkAtCommit resolves ref to a SHA, checks it out into a throwaway
// detached worktree of clone, copies the hidden tests in, and runs the pass
// command. The worktree is removed before it returns.
func checkAtCommit(clone, root string, task TaskSpec, ref string) (out TaskCheckCommit, err error) {
	sha, err := taskCheckGit(clone, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		if _, ferr := taskCheckGit(clone, "fetch", "--quiet", "origin"); ferr == nil {
			sha, err = taskCheckGit(clone, "rev-parse", "--verify", ref+"^{commit}")
		}
	}
	if err != nil {
		return out, fmt.Errorf("eval task-check: resolve %s: %w", ref, err)
	}
	out.Commit = sha

	tmp, err := os.MkdirTemp("", "eval-taskcheck-")
	if err != nil {
		return out, fmt.Errorf("eval task-check: %w", err)
	}
	wt := filepath.Join(tmp, "wt")
	defer func() {
		_, _ = taskCheckGit(clone, "worktree", "remove", "--force", wt)
		_, _ = taskCheckGit(clone, "worktree", "prune")
		_ = os.RemoveAll(tmp)
	}()

	if _, err := taskCheckGit(clone, "worktree", "add", "--detach", wt, sha); err != nil {
		return out, fmt.Errorf("eval task-check: %w", err)
	}
	for _, h := range task.PassCheck.HiddenTests {
		if err := copyHidden(root, wt, h); err != nil {
			return out, err
		}
	}
	out.Exit, err = taskCheckShell(wt, task.PassCheck.Command)
	if err != nil {
		return out, fmt.Errorf("eval task-check: run pass command at %s: %w", sha, err)
	}
	return out, nil
}

func copyHidden(root, wt string, h HiddenTest) error {
	to := filepath.Clean(h.To)
	if h.To == "" || filepath.IsAbs(to) || to == ".." || strings.HasPrefix(to, ".."+string(filepath.Separator)) {
		return fmt.Errorf("eval task-check: hiddenTests to %q must be a repo-relative path", h.To)
	}
	data, err := os.ReadFile(filepath.Join(root, h.From))
	if err != nil {
		return fmt.Errorf("eval task-check: read hidden test: %w", err)
	}
	dest := filepath.Join(wt, to)
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("eval task-check: %w", err)
	}
	if err := os.WriteFile(dest, data, 0o644); err != nil {
		return fmt.Errorf("eval task-check: %w", err)
	}
	return nil
}

// reportHolds reports whether every required pattern matches the reference
// report, and not merely because the patterns all match an empty report.
func reportHolds(root string, rc *ReportCheck) (bool, error) {
	if rc.ReferencePath == "" || len(rc.Required) == 0 {
		return false, nil
	}
	data, err := os.ReadFile(filepath.Join(root, rc.ReferencePath))
	if err != nil {
		return false, fmt.Errorf("eval task-check: read reference report: %w", err)
	}
	allMatchEmpty := true
	for _, p := range rc.Required {
		re, err := regexp.Compile(p)
		if err != nil {
			return false, fmt.Errorf("eval task-check: report pattern %q: %w", p, err)
		}
		if !re.Match(data) {
			return false, nil
		}
		if !re.MatchString("") {
			allMatchEmpty = false
		}
	}
	return !allMatchEmpty, nil
}
