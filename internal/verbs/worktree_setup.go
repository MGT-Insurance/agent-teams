// This file is owned by Track GO (worktree-setup verb).
package verbs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/gitutil"
)

// RegisterWorktreeSetupKong registers worktree-setup verbs onto p using a native
// kong struct.
func RegisterWorktreeSetupKong(p *cli.Parser) {
	p.AddVerb("worktree-setup", "Run repo-specific worktree-setup hook for the given worktree.", &worktreeSetupKong{
		git:    gitutil.New(),
		runner: defaultCmdRunner,
	})
}

// cmdRunner is the signature for running an external command, streaming
// stdout/stderr to the provided writers. Injected for testing.
type cmdRunner func(name string, args []string, stdout, stderr interface{ Write([]byte) (int, error) }) error

func defaultCmdRunner(name string, args []string, stdout, stderr interface{ Write([]byte) (int, error) }) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// wtGitRunner is the subset of gitutil.Runner used by worktree-setup,
// extracted so tests can inject a fake without a real git binary.
type wtGitRunner interface {
	RepoRoot(dir string) (string, error)
	CommonDir(dir string) (string, error)
	GitDir(dir string) (string, error)
}

const (
	worktreeSetupLockName = "ateam-worktree-setup.lock"
	worktreeSetupLogName  = "ateam-worktree-setup.log"
)

// worktreeSetupReportFunc delivers a background-failure report to the
// initiative (a note, or mail to its DRI). Injected for testing.
type worktreeSetupReportFunc func(ctx *cli.Context, initiative, text string) error

// ── kong struct ───────────────────────────────────────────────────────────────

// worktreeSetupKong is the kong-converted form of worktreeSetupCommand.
type worktreeSetupKong struct {
	// DI fields: kong must ignore these.
	git    wtGitRunner             `kong:"-"`
	runner cmdRunner               `kong:"-"`
	note   worktreeSetupReportFunc `kong:"-"`
	mail   worktreeSetupReportFunc `kong:"-"`

	WtPath     string `arg:"" name:"wtPath" optional:"" help:"Worktree path (defaults to cwd)."`
	Initiative string `name:"initiative" hidden:"" help:"Background mode: log hook output to the git-dir log and report a failure to this initiative."`
}

// worktreeSetupResult describes a configured hook failure without requiring a
// caller to parse human-facing stderr. Empty Hook and Outcome mean no
// configured-hook failure occurred.
type worktreeSetupResult struct {
	Path    string
	Hook    string
	Outcome string
}

func (r worktreeSetupResult) warningLine() string {
	return fmt.Sprintf("worktree-setup-warning: path=%q hook=%q outcome=%q lifecycle=continued", r.Path, r.Hook, r.Outcome)
}

// Run satisfies the kong runner interface; ctx is injected via kong.Bind.
func (c *worktreeSetupKong) Run(ctx *cli.Context) error {
	res, err := c.run(ctx)
	if c.Initiative != "" {
		if res.Outcome == "" && err != nil {
			// A precondition failure (git-dir, lock, log, stat) leaves no hook
			// outcome and, with stdio on /dev/null, no other trace.
			res = worktreeSetupResult{Path: c.reportPath(), Outcome: "error"}
		}
		if res.Outcome != "" {
			c.report(ctx, res)
		}
	}
	return err
}

// reportPath is the absolute worktree path for a failure report when run
// returned before it could name one.
func (c *worktreeSetupKong) reportPath() string {
	p := c.WtPath
	if p == "" {
		p, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// run is shared by the standalone verb and primary dispatch. It preserves the
// standalone diagnostics while exposing configured-hook failures structurally
// to dispatch, which must record them without parsing those diagnostics.
func (c *worktreeSetupKong) run(ctx *cli.Context) (worktreeSetupResult, error) {
	if ctx == nil {
		return worktreeSetupResult{}, fmt.Errorf("ateam worktree-setup: not implemented")
	}

	wtPath := c.WtPath
	if wtPath == "" {
		var err error
		wtPath, err = os.Getwd()
		if err != nil {
			return worktreeSetupResult{}, fmt.Errorf("worktree-setup: cannot determine cwd: %w", err)
		}
	}
	absWtPath, err := filepath.Abs(wtPath)
	if err != nil {
		return worktreeSetupResult{}, fmt.Errorf("worktree-setup: cannot resolve path %q: %w", wtPath, err)
	}
	wtPath = absWtPath

	if _, err := c.git.RepoRoot(wtPath); err != nil {
		return worktreeSetupResult{}, cli.Usagef("worktree-setup: not a git worktree: %s", wtPath)
	}
	commonDir, err := c.git.CommonDir(wtPath)
	if err != nil {
		return worktreeSetupResult{}, cli.Usagef("worktree-setup: not a git worktree: %s", wtPath)
	}
	srcCheckout := filepath.Dir(commonDir)

	repoKey := gitutil.Slugify(filepath.Base(srcCheckout))

	hookFile := filepath.Join(ctx.Home, "worktree-hooks", repoKey)
	data, err := os.ReadFile(hookFile)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(ctx.Stdout, "no worktree-setup hook configured for %s\n", repoKey)
			return worktreeSetupResult{}, nil
		}
		return worktreeSetupResult{}, fmt.Errorf("worktree-setup: cannot read configured hook %q: %w", hookFile, err)
	}

	scriptPath := strings.TrimSpace(string(data))

	// A configured hook serializes per worktree: a second caller waits for the
	// first, then re-runs the (idempotent) hook itself.
	gitDir, err := c.git.GitDir(wtPath)
	if err != nil {
		return worktreeSetupResult{}, cli.Usagef("worktree-setup: not a git worktree: %s", wtPath)
	}
	unlock, err := lockWorktreeSetup(gitDir, wtPath, ctx.Stderr)
	if err != nil {
		return worktreeSetupResult{}, fmt.Errorf("worktree-setup: lock: %w", err)
	}
	defer unlock()

	var out, errw io.Writer = ctx.Stdout, ctx.Stderr
	if c.Initiative != "" {
		logf, err := os.OpenFile(filepath.Join(gitDir, worktreeSetupLogName), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			return worktreeSetupResult{}, fmt.Errorf("worktree-setup: open log: %w", err)
		}
		defer logf.Close()
		// OpenFile keeps an existing file's mode; force 0600.
		_ = logf.Chmod(0o600)
		out, errw = logf, logf
	}

	if _, statErr := os.Stat(scriptPath); statErr != nil {
		if os.IsNotExist(statErr) {
			loudHookWarning(errw, scriptPath, -1, "script not found at configured path")
			return worktreeSetupResult{Path: wtPath, Hook: scriptPath, Outcome: "missing"}, &cli.SilentError{Code: 1}
		}
		return worktreeSetupResult{}, fmt.Errorf("worktree-setup: cannot stat configured hook script %q: %w", scriptPath, statErr)
	}

	runErr := c.runner(scriptPath, []string{wtPath, srcCheckout}, out, errw)
	if runErr != nil {
		exitCode := 1
		if exitErr, ok := runErr.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		}
		loudHookWarning(errw, scriptPath, exitCode, runErr.Error())
		// loudHookWarning already wrote the failure detail; return a SilentError
		// so main does not print a second, near-duplicate line. Exit 1 marks the
		// worktree as possibly-not-provisioned without colliding with the usage
		// (2) / dep (3) / workspace (4) exit codes.
		return worktreeSetupResult{Path: wtPath, Hook: scriptPath, Outcome: fmt.Sprintf("exit-%d", exitCode)}, &cli.SilentError{Code: 1}
	}
	return worktreeSetupResult{}, nil
}

// lockWorktreeSetup takes an exclusive advisory lock on
// <gitDir>/ateam-worktree-setup.lock, printing one line to w when it has to
// wait. The returned func releases it. The lock file is never unlinked: a
// waiter holding the old inode and a newcomer creating a fresh file would
// both hold "the" lock.
func lockWorktreeSetup(gitDir, wtPath string, w io.Writer) (func(), error) {
	f, err := os.OpenFile(filepath.Join(gitDir, worktreeSetupLockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		fmt.Fprintf(w, "worktree-setup: another setup is running for %s; waiting\n", wtPath)
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}

// report records a background configured-hook failure on the initiative (note)
// and mails it to the DRI. Failures go to the log and never change the exit
// code.
func (c *worktreeSetupKong) report(ctx *cli.Context, res worktreeSetupResult) {
	note, mail := c.note, c.mail
	if note == nil {
		note = worktreeSetupNote
	}
	if mail == nil {
		mail = worktreeSetupMail
	}
	logPath := ""
	if gitDir, err := c.git.GitDir(res.Path); err == nil {
		logPath = filepath.Join(gitDir, worktreeSetupLogName)
	}
	warn := res.warningLine()
	body := fmt.Sprintf("%s\nlog: %s\nrun: ateam worktree-setup %s after fixing the cause", warn, logPath, res.Path)
	logf := openAppend(logPath)
	if logf != nil {
		defer logf.Close()
	}
	if err := note(ctx, c.Initiative, warn); err != nil && logf != nil {
		fmt.Fprintf(logf, "worktree-setup: note failed: %v\n", err)
	}
	if err := mail(ctx, c.Initiative, body); err != nil && logf != nil {
		fmt.Fprintf(logf, "worktree-setup: mail failed: %v\n", err)
	}
}

func openAppend(path string) *os.File {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil
	}
	return f
}

func worktreeSetupNote(ctx *cli.Context, initiative, text string) error {
	tmp, err := os.CreateTemp("", "ateam-worktree-setup-note-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.WriteString(text + "\n")
	if cerr := tmp.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return werr
	}
	_, err = ctx.BD.Run("note", initiative, "--file="+tmp.Name())
	return err
}

func worktreeSetupMail(ctx *cli.Context, initiative, body string) error {
	c := newSendKong()
	c.RecipientID, c.Body, c.Sender = initiative, body, "worktree-setup"
	return c.Run(ctx)
}

// loudHookWarning writes a clearly-marked multi-line warning to w. exitCode -1
// means the script was not found (no exit code to report).
func loudHookWarning(w interface{ Write([]byte) (int, error) }, scriptPath string, exitCode int, detail string) {
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "╔══════════════════════════════════════════════════════╗")
	fmt.Fprintln(w, "║  WARNING: worktree-setup hook reported failure       ║")
	fmt.Fprintln(w, "╚══════════════════════════════════════════════════════╝")
	fmt.Fprintf(w, "  script: %s\n", scriptPath)
	if exitCode >= 0 {
		fmt.Fprintf(w, "  exit code: %d\n", exitCode)
	}
	fmt.Fprintf(w, "  detail: %s\n", detail)
	fmt.Fprintln(w, "  The worktree may not be fully provisioned. Run the setup")
	fmt.Fprintln(w, "  script manually or re-run 'ateam worktree-setup' to retry.")
	fmt.Fprintln(w, "")
}
