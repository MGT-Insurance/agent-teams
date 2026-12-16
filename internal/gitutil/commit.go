package gitutil

import (
	"fmt"
	"strconv"
	"strings"
)

// git runs git and turns a failure into an error carrying the last
// non-empty stderr line.
func (r *Runner) git(args ...string) (string, error) {
	out, errOut, err := r.exec("git", args...)
	if err != nil {
		return "", fmt.Errorf("%s", oneLine(string(errOut), err))
	}
	return strings.TrimSpace(string(out)), nil
}

func oneLine(stderr string, err error) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return err.Error()
}

// CommitPaths commits exactly paths in repoRoot and returns the short SHA of
// the new HEAD. The commit uses git's pathspec form, so other staged,
// modified or untracked files are never taken. Hooks and signing are off. If
// the commit fails the paths are unstaged again (best effort).
func (r *Runner) CommitPaths(repoRoot, msg string, paths ...string) (string, error) {
	if len(paths) == 0 {
		return "", fmt.Errorf("commit: no paths")
	}
	if _, err := r.git(append([]string{"-C", repoRoot, "add", "--"}, paths...)...); err != nil {
		return "", err
	}
	commit := append([]string{"-C", repoRoot, "-c", "commit.gpgsign=false", "commit", "--no-verify", "-m", msg, "--"}, paths...)
	if _, err := r.git(commit...); err != nil {
		_, _, _ = r.exec("git", append([]string{"-C", repoRoot, "reset", "-q", "--"}, paths...)...)
		return "", err
	}
	return r.git("-C", repoRoot, "rev-parse", "--short", "HEAD")
}

// CurrentBranch returns the branch HEAD points at (also on an unborn branch);
// a detached HEAD is an error.
func (r *Runner) CurrentBranch(repoRoot string) (string, error) {
	return r.git("-C", repoRoot, "symbolic-ref", "--short", "-q", "HEAD")
}

// PushHead pushes HEAD to ref on remote without running hooks.
// A failure carries the last stderr line mentioning "rejected" or "fatal"
// (the cause), else the last line, because git ends a rejected push with a
// generic "failed to push some refs" line.
func (r *Runner) PushHead(repoRoot, remote, ref string) error {
	_, errOut, err := r.exec("git", "-C", repoRoot, "push", "--no-verify", remote, "HEAD:"+ref)
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(errOut)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); strings.Contains(l, "rejected") || strings.Contains(l, "fatal") {
			return fmt.Errorf("%s", l)
		}
	}
	return fmt.Errorf("%s", oneLine(string(errOut), err))
}

// Fetch fetches branch from remote (fetch runs no client hooks).
func (r *Runner) Fetch(repoRoot, remote, branch string) error {
	_, err := r.git("-C", repoRoot, "fetch", "-q", remote, branch)
	return err
}

// AheadBehind returns how many commits HEAD has that ref lacks (ahead) and
// how many ref has that HEAD lacks (behind).
func (r *Runner) AheadBehind(repoRoot, ref string) (ahead, behind int, err error) {
	out, err := r.git("-C", repoRoot, "rev-list", "--left-right", "--count", "HEAD..."+ref)
	if err != nil {
		return 0, 0, err
	}
	f := strings.Fields(out)
	if len(f) != 2 {
		return 0, 0, fmt.Errorf("unexpected rev-list output %q", out)
	}
	if ahead, err = strconv.Atoi(f[0]); err != nil {
		return 0, 0, err
	}
	if behind, err = strconv.Atoi(f[1]); err != nil {
		return 0, 0, err
	}
	return ahead, behind, nil
}

// FastForward merges ref into the checked-out branch with --ff-only and no
// hooks, and returns the short SHA of the new HEAD. It works with a dirty
// tree; git itself refuses if a dirty file would be overwritten.
func (r *Runner) FastForward(repoRoot, ref string) (string, error) {
	if _, err := r.git("-C", repoRoot, "-c", "core.hooksPath=/dev/null", "merge", "-q", "--ff-only", ref); err != nil {
		return "", err
	}
	return r.git("-C", repoRoot, "rev-parse", "--short", "HEAD")
}
