package verbs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
)

// fakeWTGit implements wtGitRunner for tests.
type fakeWTGit struct {
	repoRootFn  func(dir string) (string, error)
	commonDirFn func(dir string) (string, error)
	gitDirFn    func(dir string) (string, error)
}

func (f *fakeWTGit) GitDir(dir string) (string, error) {
	if f.gitDirFn != nil {
		return f.gitDirFn(dir)
	}
	gd := filepath.Join(dir, ".git")
	if err := os.MkdirAll(gd, 0o755); err != nil {
		return "", err
	}
	return gd, nil
}

func (f *fakeWTGit) RepoRoot(dir string) (string, error) {
	if f.repoRootFn != nil {
		return f.repoRootFn(dir)
	}
	return dir, nil
}

func (f *fakeWTGit) CommonDir(dir string) (string, error) {
	if f.commonDirFn != nil {
		return f.commonDirFn(dir)
	}
	// Simulate a worktree: commonDir is <repoRoot>/.git
	return filepath.Join(dir, ".git"), nil
}

// makeWTCtx builds a cli.Context with captured stdout/stderr for worktree-setup tests.
func makeWTCtx(home string) (*cli.Context, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	return &cli.Context{
		Home:   home,
		Stdout: &stdout,
		Stderr: &stderr,
	}, &stdout, &stderr
}

// writeHookFile creates the worktree-hooks/<repoKey> file in home pointing at scriptPath.
func writeHookFile(t *testing.T, home, repoKey, scriptPath string) {
	t.Helper()
	hooksDir := filepath.Join(home, "worktree-hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatalf("create worktree-hooks dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, repoKey), []byte(scriptPath+"\n"), 0o600); err != nil {
		t.Fatalf("write hook file: %v", err)
	}
}

// writeTinyScript writes a shell script to path with the given content and makes it executable.
func writeTinyScript(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write script %s: %v", path, err)
	}
}

// ---- (a) no hook configured --------------------------------------------------

func TestWorktreeSetup_NoHookConfigured(t *testing.T) {
	home := t.TempDir()
	repoRoot := t.TempDir()
	wtDir := t.TempDir()

	fg := &fakeWTGit{
		repoRootFn:  func(dir string) (string, error) { return repoRoot, nil },
		commonDirFn: func(dir string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
	}

	ctx, stdout, stderr := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}

	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("expected nil, got: %v", err)
	}

	out := stdout.String()
	repoKey := filepath.Base(repoRoot)
	// Slugify may transform the key; use contains for simplicity
	if !strings.Contains(out, "no worktree-setup hook configured for") {
		t.Errorf("expected 'no worktree-setup hook configured' in stdout, got: %q", out)
	}
	_ = repoKey
	if stderr.String() != "" {
		t.Errorf("expected empty stderr, got: %q", stderr.String())
	}
}

// ---- (b) hook present, script succeeds ---------------------------------------

func TestWorktreeSetup_ScriptSucceeds(t *testing.T) {
	home := t.TempDir()
	repoRoot := t.TempDir()
	wtDir := t.TempDir()
	scriptDir := t.TempDir()

	scriptPath := filepath.Join(scriptDir, "setup.sh")
	argsFile := filepath.Join(scriptDir, "args.txt")

	// Script writes its args to a file so we can assert them.
	writeTinyScript(t, scriptPath, "#!/bin/sh\necho \"$1 $2\" > "+argsFile+"\n")

	fg := &fakeWTGit{
		repoRootFn:  func(dir string) (string, error) { return repoRoot, nil },
		commonDirFn: func(dir string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
	}

	// repoKey = Slugify(basename(srcCheckout)); here srcCheckout = filepath.Dir(commonDir) = repoRoot
	repoKey := slugifyBasename(repoRoot)
	writeHookFile(t, home, repoKey, scriptPath)

	ctx, _, stderr := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}

	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("expected nil, got: %v", err)
	}
	if stderr.String() != "" {
		t.Errorf("expected empty stderr on success, got: %q", stderr.String())
	}

	// Assert script received correct args.
	argsData, readErr := os.ReadFile(argsFile)
	if readErr != nil {
		t.Fatalf("args file not written by script: %v", readErr)
	}
	gotArgs := strings.TrimSpace(string(argsData))
	// wtDir may not be absolute before Run resolves it; use filepath.Clean for comparison
	absWtDir, _ := filepath.Abs(wtDir)
	wantSrcCheckout := filepath.Dir(filepath.Join(repoRoot, ".git"))
	wantArgs := absWtDir + " " + wantSrcCheckout
	if gotArgs != wantArgs {
		t.Errorf("script args = %q, want %q", gotArgs, wantArgs)
	}
}

// ---- repo-key comes from main checkout, not the worktree toplevel ------------
//
// Regression: RepoRoot(wtPath) of a git worktree returns the worktree's own
// path (e.g. /x/at-yrd-go), NOT the main checkout (/x/agent-teams). A hook
// registered as "agent-teams" would never match a key derived from "at-yrd-go".
// The key MUST come from srcCheckout = filepath.Dir(commonDir).

func TestWorktreeSetup_RepoKeyFromMainCheckout(t *testing.T) {
	home := t.TempDir()
	scriptDir := t.TempDir()
	wtDir := t.TempDir()

	// Simulate: worktree toplevel is /x/at-yrd-go, but commonDir points back to
	// the main checkout at /x/agent-teams/.git — as happens with real worktrees.
	mainCheckout := t.TempDir() // represents /x/agent-teams
	worktreeRoot := t.TempDir() // represents /x/at-yrd-go (different basename)

	scriptPath := filepath.Join(scriptDir, "setup.sh")
	argsFile := filepath.Join(scriptDir, "args.txt")
	writeTinyScript(t, scriptPath, "#!/bin/sh\necho \"$1 $2\" > "+argsFile+"\n")

	fg := &fakeWTGit{
		repoRootFn:  func(dir string) (string, error) { return worktreeRoot, nil },
		commonDirFn: func(dir string) (string, error) { return filepath.Join(mainCheckout, ".git"), nil },
	}

	// Register hook under the MAIN checkout's key, not the worktree's.
	mainKey := slugifyBasename(mainCheckout)
	writeHookFile(t, home, mainKey, scriptPath)

	ctx, stdout, stderr := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}

	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("expected nil, got: %v", err)
	}
	// If the key had been derived from worktreeRoot instead, the hook file
	// wouldn't be found and stdout would contain "no worktree-setup hook configured".
	if strings.Contains(stdout.String(), "no worktree-setup hook configured") {
		t.Errorf("hook was not found: key was derived from worktree root instead of main checkout\nstdout: %q", stdout.String())
	}
	if stderr.String() != "" {
		t.Errorf("expected empty stderr on success, got: %q", stderr.String())
	}

	// Verify script received wtDir (absolute) and mainCheckout as args.
	argsData, readErr := os.ReadFile(argsFile)
	if readErr != nil {
		t.Fatalf("args file not written by script: %v", readErr)
	}
	gotArgs := strings.TrimSpace(string(argsData))
	absWtDir, _ := filepath.Abs(wtDir)
	wantArgs := absWtDir + " " + mainCheckout
	if gotArgs != wantArgs {
		t.Errorf("script args = %q, want %q", gotArgs, wantArgs)
	}
}

// ---- (c) hook present, script fails (non-zero exit) --------------------------

func TestWorktreeSetup_ScriptFails(t *testing.T) {
	home := t.TempDir()
	repoRoot := t.TempDir()
	wtDir := t.TempDir()
	scriptDir := t.TempDir()

	scriptPath := filepath.Join(scriptDir, "fail.sh")
	writeTinyScript(t, scriptPath, "#!/bin/sh\nexit 42\n")

	fg := &fakeWTGit{
		repoRootFn:  func(dir string) (string, error) { return repoRoot, nil },
		commonDirFn: func(dir string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
	}

	repoKey := slugifyBasename(repoRoot)
	writeHookFile(t, home, repoKey, scriptPath)

	ctx, _, stderr := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}

	// A hook that ran and failed must propagate as a nonzero exit — the
	// worktree may not be fully provisioned.
	result, err := cmd.run(ctx)
	if err == nil {
		t.Fatal("expected non-nil error when hook script exits nonzero, got nil")
	}
	// A *cli.SilentError with Code 1 — must land on exit 1, distinct from the
	// usage-error path's exit 2, and silent so main does not double-print.
	if code := cli.ExitCode(err); code != 1 {
		t.Errorf("expected exit 1, got %d", code)
	}
	absWtDir, absErr := filepath.Abs(wtDir)
	if absErr != nil {
		t.Fatalf("abs worktree path: %v", absErr)
	}
	if result.Path != absWtDir || result.Hook != scriptPath || result.Outcome != "exit-42" {
		t.Fatalf("failed-hook result = %+v, want path=%q hook=%q outcome=exit-42", result, absWtDir, scriptPath)
	}

	errOut := stderr.String()
	if !strings.Contains(errOut, "WARNING") {
		t.Errorf("expected LOUD warning in stderr, got: %q", errOut)
	}
	if !strings.Contains(errOut, scriptPath) {
		t.Errorf("expected script path in warning, got: %q", errOut)
	}
	if !strings.Contains(errOut, "42") {
		t.Errorf("expected exit code 42 in warning, got: %q", errOut)
	}
}

// ---- (d) script path configured but missing ----------------------------------

func TestWorktreeSetup_ConfiguredScriptMissing(t *testing.T) {
	home := t.TempDir()
	repoRoot := t.TempDir()
	wtDir := t.TempDir()

	missingScript := filepath.Join(t.TempDir(), "nonexistent.sh")

	fg := &fakeWTGit{
		repoRootFn:  func(dir string) (string, error) { return repoRoot, nil },
		commonDirFn: func(dir string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
	}

	repoKey := slugifyBasename(repoRoot)
	writeHookFile(t, home, repoKey, missingScript)

	ctx, _, stderr := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}

	result, err := cmd.run(ctx)
	if err == nil {
		t.Fatal("expected configured missing script to return exit 1")
	}
	if code := cli.ExitCode(err); code != 1 {
		t.Fatalf("configured missing script exit code = %d, want 1", code)
	}
	absWtDir, err := filepath.Abs(wtDir)
	if err != nil {
		t.Fatalf("abs worktree path: %v", err)
	}
	if result.Path != absWtDir || result.Hook != missingScript || result.Outcome != "missing" {
		t.Fatalf("missing-hook result = %+v, want path=%q hook=%q outcome=missing", result, absWtDir, missingScript)
	}

	errOut := stderr.String()
	if !strings.Contains(errOut, "WARNING") {
		t.Errorf("expected LOUD warning in stderr for missing script, got: %q", errOut)
	}
	if !strings.Contains(errOut, missingScript) {
		t.Errorf("expected missing script path in warning, got: %q", errOut)
	}
}

func TestWorktreeSetup_UnexpectedHookFilesystemErrorsHardFail(t *testing.T) {
	tests := []struct {
		name      string
		configure func(t *testing.T, home, repoKey string) string
		wantError string
	}{
		{
			name: "hook registry is a directory",
			configure: func(t *testing.T, home, repoKey string) string {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(home, "worktree-hooks", repoKey), 0o755); err != nil {
					t.Fatal(err)
				}
				return ""
			},
			wantError: "cannot read configured hook",
		},
		{
			name: "hook script stat is not ENOENT",
			configure: func(t *testing.T, home, repoKey string) string {
				t.Helper()
				path := filepath.Join(t.TempDir(), "not-a-directory")
				if err := os.WriteFile(path, []byte("not a directory"), 0o600); err != nil {
					t.Fatal(err)
				}
				writeHookFile(t, home, repoKey, filepath.Join(path, "child"))
				return ""
			},
			wantError: "cannot stat configured hook script",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			repoRoot := t.TempDir()
			wtDir := t.TempDir()
			repoKey := slugifyBasename(repoRoot)
			tt.configure(t, home, repoKey)

			ctx, stdout, stderr := makeWTCtx(home)
			cmd := &worktreeSetupKong{
				git: &fakeWTGit{
					repoRootFn:  func(string) (string, error) { return repoRoot, nil },
					commonDirFn: func(string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
				},
				runner: func(string, []string, interface{ Write([]byte) (int, error) }, interface{ Write([]byte) (int, error) }) error {
					t.Fatal("runner must not start after an unexpected hook filesystem error")
					return nil
				},
				WtPath: wtDir,
			}

			result, err := cmd.run(ctx)
			if err == nil || !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("run error = %v, want hard error containing %q", err, tt.wantError)
			}
			if result != (worktreeSetupResult{}) {
				t.Fatalf("unexpected filesystem error result = %+v, want no configured-hook failure result", result)
			}
			if stdout.Len() != 0 || stderr.Len() != 0 {
				t.Fatalf("unexpected filesystem error output stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
		})
	}
}

// ---- (e) wtPath is not a git worktree ----------------------------------------

func TestWorktreeSetup_NotAGitWorktree(t *testing.T) {
	home := t.TempDir()
	wtDir := t.TempDir()

	fg := &fakeWTGit{
		repoRootFn: func(dir string) (string, error) {
			return "", fmt.Errorf("not inside a git repo: %s", dir)
		},
	}

	ctx, _, _ := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}

	err := cmd.Run(ctx)
	if err == nil {
		t.Fatal("expected UsageError for non-worktree path, got nil")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Errorf("expected exit 2 (UsageError), got %d", code)
	}
	if !strings.Contains(err.Error(), "not a git worktree") {
		t.Errorf("expected 'not a git worktree' in error, got: %v", err)
	}
}

// ---- (e2) CommonDir fails also returns UsageError ---------------------------

func TestWorktreeSetup_CommonDirFails(t *testing.T) {
	home := t.TempDir()
	wtDir := t.TempDir()
	repoRoot := t.TempDir()

	fg := &fakeWTGit{
		repoRootFn: func(dir string) (string, error) { return repoRoot, nil },
		commonDirFn: func(dir string) (string, error) {
			return "", fmt.Errorf("git-common-dir failed")
		},
	}

	ctx, _, _ := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}

	err := cmd.Run(ctx)
	if err == nil {
		t.Fatal("expected UsageError when CommonDir fails, got nil")
	}
	if code := cli.ExitCode(err); code != 2 {
		t.Errorf("expected exit 2 (UsageError), got %d", code)
	}
}

// ---- default wtPath (cwd) ---------------------------------------------------

func TestWorktreeSetup_DefaultCwd(t *testing.T) {
	home := t.TempDir()
	repoRoot := t.TempDir()

	fg := &fakeWTGit{
		repoRootFn:  func(dir string) (string, error) { return repoRoot, nil },
		commonDirFn: func(dir string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
	}

	// No hook configured — just verifies default-cwd path reaches the hook-check.
	ctx, stdout, _ := makeWTCtx(home)
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner} // WtPath="" = use cwd

	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("expected nil, got: %v", err)
	}
	if !strings.Contains(stdout.String(), "no worktree-setup hook configured for") {
		t.Errorf("expected no-hook message in stdout, got: %q", stdout.String())
	}
}

// ---- ctx == nil guard -------------------------------------------------------

func TestWorktreeSetup_NilCtx(t *testing.T) {
	fg := &fakeWTGit{}
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner}
	if err := cmd.Run(nil); err == nil {
		t.Fatal("expected error for nil ctx, got nil")
	}
}

// slugifyBasename is a test helper that mimics gitutil.Slugify(filepath.Base(p))
// without importing gitutil (same package, so we use the unexported path directly).
// We keep it local to avoid coupling the test to gitutil internals.
func slugifyBasename(p string) string {
	base := filepath.Base(p)
	// Replicate the Slugify logic: lowercase, non-alnum runs → "-", cap 50.
	var sb strings.Builder
	inSep := false
	for _, r := range strings.ToLower(base) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if inSep && sb.Len() > 0 {
				sb.WriteByte('-')
			}
			sb.WriteRune(r)
			inSep = false
		} else {
			inSep = true
		}
	}
	s := sb.String()
	if len(s) > 50 {
		s = s[:50]
		if i := strings.LastIndexByte(s, '-'); i > 0 {
			s = s[:i]
		}
	}
	return s
}

// ---- lock serialization and background report mode ---------------------------

// wtSetupFixture wires a configured hook script for one temp worktree.
func wtSetupFixture(t *testing.T, script string) (home, wtDir string, fg *fakeWTGit) {
	t.Helper()
	home = t.TempDir()
	repoRoot := t.TempDir()
	wtDir = t.TempDir()
	scriptPath := filepath.Join(t.TempDir(), "setup.sh")
	writeTinyScript(t, scriptPath, "#!/bin/sh\n"+script+"\n")
	writeHookFile(t, home, slugifyBasename(repoRoot), scriptPath)
	fg = &fakeWTGit{
		repoRootFn:  func(string) (string, error) { return repoRoot, nil },
		commonDirFn: func(string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
	}
	return home, wtDir, fg
}

func TestWorktreeSetup_ConcurrentRunsSerialize(t *testing.T) {
	counter := filepath.Join(t.TempDir(), "counter")
	home, wtDir, fg := wtSetupFixture(t, "echo start >> "+counter+"; sleep 1; echo end >> "+counter)

	var errs [2]*bytes.Buffer
	done := make(chan error, 2)
	for i := range errs {
		ctx, _, stderr := makeWTCtx(home)
		errs[i] = stderr
		cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}
		go func() { done <- cmd.Run(ctx) }()
		time.Sleep(300 * time.Millisecond)
	}
	for range errs {
		if err := <-done; err != nil {
			t.Fatalf("run: %v", err)
		}
	}

	data, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(data)); strings.Join(got, ",") != "start,end,start,end" {
		t.Errorf("runs overlapped: %v", got)
	}
	waiting := 0
	for _, e := range errs {
		waiting += strings.Count(e.String(), "another setup is running for")
	}
	if waiting != 1 {
		t.Errorf("waiting line count = %d, want 1", waiting)
	}
}

func TestWorktreeSetup_NoHookTakesNoLock(t *testing.T) {
	home := t.TempDir()
	wtDir := t.TempDir()
	repoRoot := t.TempDir()
	fg := &fakeWTGit{
		repoRootFn:  func(string) (string, error) { return repoRoot, nil },
		commonDirFn: func(string) (string, error) { return filepath.Join(repoRoot, ".git"), nil },
	}
	ctx, _, _ := makeWTCtx(home)
	if err := (&worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir}).Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(wtDir, ".git", worktreeSetupLockName)); !os.IsNotExist(err) {
		t.Errorf("lock file exists without a configured hook (stat err = %v)", err)
	}
}

func mustHookPath(t *testing.T, home string) string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(home, "worktree-hooks"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("hook file: %v %v", entries, err)
	}
	data, _ := os.ReadFile(filepath.Join(home, "worktree-hooks", entries[0].Name()))
	return strings.TrimSpace(string(data))
}

func TestWorktreeSetup_InitiativeFailureReports(t *testing.T) {
	home, wtDir, fg := wtSetupFixture(t, "echo hook-output-marker; echo hook-err-marker >&2; exit 42")
	var notes, mails []string
	cmd := &worktreeSetupKong{
		git: fg, runner: defaultCmdRunner, WtPath: wtDir, Initiative: "at-x",
		note: func(_ *cli.Context, id, text string) error { notes = append(notes, id+"|"+text); return nil },
		mail: func(_ *cli.Context, id, text string) error { mails = append(mails, id+"|"+text); return nil },
	}
	ctx, stdout, stderr := makeWTCtx(home)
	err := cmd.Run(ctx)
	var se *cli.SilentError
	if !errors.As(err, &se) || se.Code != 1 {
		t.Fatalf("want SilentError code 1, got %v", err)
	}
	if strings.Contains(stdout.String()+stderr.String(), "hook-") {
		t.Errorf("hook output reached the terminal: %q %q", stdout.String(), stderr.String())
	}
	logPath := filepath.Join(wtDir, ".git", worktreeSetupLogName)
	log, rerr := os.ReadFile(logPath)
	if rerr != nil {
		t.Fatal(rerr)
	}
	if !strings.Contains(string(log), "hook-output-marker") || !strings.Contains(string(log), "hook-err-marker") {
		t.Errorf("log missing hook output: %q", log)
	}
	if fi, _ := os.Stat(logPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("log mode = %v, want 0600", fi.Mode().Perm())
	}
	warn := worktreeSetupResult{Path: wtDir, Hook: mustHookPath(t, home), Outcome: "exit-42"}.warningLine()
	if len(notes) != 1 || notes[0] != "at-x|"+warn {
		t.Errorf("notes = %q, want one %q", notes, warn)
	}
	if len(mails) != 1 || !strings.Contains(mails[0], warn) || !strings.Contains(mails[0], "log: "+logPath) ||
		!strings.Contains(mails[0], "run: ateam worktree-setup "+wtDir) {
		t.Errorf("mails = %q", mails)
	}
}

func TestWorktreeSetup_InitiativeReportErrorsKeepExitAndSuccessReportsNothing(t *testing.T) {
	home, wtDir, fg := wtSetupFixture(t, "exit 7")
	boom := func(*cli.Context, string, string) error { return errors.New("boom") }
	cmd := &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir, Initiative: "at-x", note: boom, mail: boom}
	ctx, _, _ := makeWTCtx(home)
	var se *cli.SilentError
	if err := cmd.Run(ctx); !errors.As(err, &se) || se.Code != 1 {
		t.Fatalf("want SilentError code 1, got %v", err)
	}
	log, _ := os.ReadFile(filepath.Join(wtDir, ".git", worktreeSetupLogName))
	if !strings.Contains(string(log), "note failed: boom") || !strings.Contains(string(log), "mail failed: boom") {
		t.Errorf("seam errors not logged: %q", log)
	}

	home, wtDir, fg = wtSetupFixture(t, "exit 0")
	called := 0
	count := func(*cli.Context, string, string) error { called++; return nil }
	cmd = &worktreeSetupKong{git: fg, runner: defaultCmdRunner, WtPath: wtDir, Initiative: "at-x", note: count, mail: count}
	ctx, _, _ = makeWTCtx(home)
	if err := cmd.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if called != 0 {
		t.Errorf("success path reported %d times", called)
	}
}

func TestWorktreeSetup_InitiativePreconditionErrorReports(t *testing.T) {
	home, wtDir, fg := wtSetupFixture(t, "exit 0")
	fg.gitDirFn = func(string) (string, error) { return "", errors.New("git-dir boom") }
	var notes, mails []string
	cmd := &worktreeSetupKong{
		git: fg, runner: defaultCmdRunner, WtPath: wtDir, Initiative: "at-x",
		note: func(_ *cli.Context, id, text string) error { notes = append(notes, id+"|"+text); return nil },
		mail: func(_ *cli.Context, id, text string) error { mails = append(mails, id+"|"+text); return nil },
	}
	ctx, _, _ := makeWTCtx(home)
	err := cmd.Run(ctx)
	if err == nil {
		t.Fatal("want the GitDir error returned, got nil")
	}
	warn := worktreeSetupResult{Path: wtDir, Outcome: "error"}.warningLine()
	if len(notes) != 1 || notes[0] != "at-x|"+warn {
		t.Errorf("notes = %q, want one %q", notes, warn)
	}
	if len(mails) != 1 || !strings.Contains(mails[0], warn) {
		t.Errorf("mails = %q", mails)
	}
}
