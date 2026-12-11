package eval

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// taskCheckFixture lays out a repo root with eval/tasks/<id>.json, a hidden
// test file, and a reference report, and fakes the git and shell seams.
type taskCheckFixture struct {
	taskPath string
	gitCalls []string
	worktree []string // worktrees added and not yet removed
	shellAt  []string // commit each shell command ran at
	exits    map[string]int
	copied   map[string]string // commit -> content of the copied hidden file
}

func newTaskCheckFixture(t *testing.T, report string, exits map[string]int) *taskCheckFixture {
	t.Helper()
	root := t.TempDir()
	clone := t.TempDir() // an existing directory resolves in place as the fixture clone
	tasks := filepath.Join(root, "eval", "tasks")
	for path, content := range map[string]string{
		filepath.Join(tasks, "x-1", "hidden", "h_test.go.txt"): "package p\n",
		filepath.Join(tasks, "x-1", "reference-report.md"):     report,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	spec := map[string]any{
		"id": "x-1", "archetype": "triage", "runShape": "plan-only", "taskType": "triage",
		"fixtureRepo": clone, "fixtureRef": "start", "fixCommit": "fix",
		"problem": "p", "buildCheck": "true", "acceptanceCriteria": []string{"a"},
		"passCheck": map[string]any{
			"command":     "go test",
			"hiddenTests": []map[string]string{{"from": "eval/tasks/x-1/hidden/h_test.go.txt", "to": "pkg/h_test.go"}},
			"report": map[string]any{
				"required":      []string{`routing\.go`, `(?i)checked out`},
				"referencePath": "eval/tasks/x-1/reference-report.md",
			},
		},
	}
	data, _ := json.Marshal(spec)
	f := &taskCheckFixture{taskPath: filepath.Join(tasks, "x-1.json"), exits: exits, copied: map[string]string{}}
	if err := os.WriteFile(f.taskPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	shas := map[string]string{"start": "aaaa", "fix": "bbbb"}
	prevGit, prevShell := taskCheckGit, taskCheckShell
	t.Cleanup(func() { taskCheckGit, taskCheckShell = prevGit, prevShell })
	taskCheckGit = func(dir string, args ...string) (string, error) {
		f.gitCalls = append(f.gitCalls, strings.Join(args, " "))
		switch {
		case args[0] == "rev-parse":
			return shas[strings.TrimSuffix(args[2], "^{commit}")], nil
		case len(args) > 2 && args[0] == "worktree" && args[1] == "add":
			wt := args[3]
			f.worktree = append(f.worktree, wt)
			if err := os.MkdirAll(wt, 0o755); err != nil {
				return "", err
			}
		case len(args) > 2 && args[0] == "worktree" && args[1] == "remove":
			f.worktree = nil
		}
		return "", nil
	}
	taskCheckShell = func(dir, command string) (int, string, error) {
		commit := ""
		for _, c := range f.gitCalls {
			if strings.HasPrefix(c, "worktree add --detach "+dir+" ") {
				commit = strings.Fields(c)[len(strings.Fields(c))-1]
			}
		}
		f.shellAt = append(f.shellAt, commit)
		if b, err := os.ReadFile(filepath.Join(dir, "pkg", "h_test.go")); err == nil {
			f.copied[commit] = string(b)
		}
		return f.exits[commit], "", nil
	}
	return f
}

const goodReport = "The routing.go predicate fails when another branch is checked out.\n"

func TestTaskCheck_Holds(t *testing.T) {
	f := newTaskCheckFixture(t, goodReport, map[string]int{"aaaa": 1, "bbbb": 0})
	var out bytes.Buffer
	if err := TaskCheck(f.taskPath, &out); err != nil {
		t.Fatalf("TaskCheck: %v", err)
	}
	var res TaskCheckResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("output is not one JSON object: %v: %q", err, out.String())
	}
	want := TaskCheckResult{
		Task:   "x-1",
		Start:  TaskCheckCommit{Commit: "aaaa", Exit: 1},
		Fix:    TaskCheckCommit{Commit: "bbbb", Exit: 0},
		Report: TaskCheckReport{Checked: true, OK: true},
		OK:     true,
	}
	if res != want {
		t.Errorf("result = %+v, want %+v", res, want)
	}
	if len(f.worktree) != 0 {
		t.Errorf("worktrees left behind: %v", f.worktree)
	}
	for _, c := range []string{"aaaa", "bbbb"} {
		if f.copied[c] != "package p\n" {
			t.Errorf("hidden test not copied into worktree at %s: %q", c, f.copied[c])
		}
	}
}

func TestTaskCheck_FailsWhenCheckPassesAtStart(t *testing.T) {
	f := newTaskCheckFixture(t, goodReport, map[string]int{"aaaa": 0, "bbbb": 0})
	var out bytes.Buffer
	if err := TaskCheck(f.taskPath, &out); err == nil {
		t.Fatal("want error when the check already passes at the start commit")
	}
	var res TaskCheckResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatalf("result not written before the error: %v", err)
	}
	if res.OK || res.Start.Exit != 0 {
		t.Errorf("result = %+v, want ok=false with start.exit 0", res)
	}
	if len(f.worktree) != 0 {
		t.Errorf("worktrees left behind: %v", f.worktree)
	}
}

func TestTaskCheck_FailsWhenCheckFailsAtFix(t *testing.T) {
	f := newTaskCheckFixture(t, goodReport, map[string]int{"aaaa": 1, "bbbb": 1})
	var out bytes.Buffer
	if err := TaskCheck(f.taskPath, &out); err == nil {
		t.Fatal("want error when the check fails at the fix commit")
	}
}

func TestTaskCheck_FailsOnEmptyReport(t *testing.T) {
	f := newTaskCheckFixture(t, "", map[string]int{"aaaa": 1, "bbbb": 0})
	var out bytes.Buffer
	if err := TaskCheck(f.taskPath, &out); err == nil {
		t.Fatal("want error when the reference report is empty")
	}
	var res TaskCheckResult
	if err := json.Unmarshal(out.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.OK || !res.Report.Checked || res.Report.OK {
		t.Errorf("result = %+v, want report checked and not ok", res)
	}
}

func TestReportHolds_PatternsThatMatchEmpty(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "r.md"), []byte("anything\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ok, err := reportHolds(root, &ReportCheck{Required: []string{`x*`, `(?i)a?`}, ReferencePath: "r.md"})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("patterns that all match an empty report must not hold")
	}
}
