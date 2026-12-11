package eval

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/bd"
)

const (
	gradeSession = "11112222-3333-4444-5555-666677778888"
	gradeRepoPR  = "https://github.com/acme/widgets/pull/7"
)

func gradeLine(t *testing.T, v map[string]any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b) + "\n"
}

func toolUse(ts, id, model, tool string, input map[string]any) string {
	b, _ := json.Marshal(map[string]any{
		"type": "assistant", "timestamp": ts,
		"message": map[string]any{
			"id": "m-" + id, "role": "assistant", "model": model,
			"usage":   map[string]any{"input_tokens": 100, "output_tokens": 50},
			"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": input}},
		},
	})
	return string(b) + "\n"
}

// seamsFor points Grade at a temp projects dir and a canned initiative bead,
// and fails the test if any judge, dispatch, or git write path is reached.
func seamsFor(t *testing.T, desc string) string {
	t.Helper()
	projects := t.TempDir()
	oldLoad, oldDir, oldJudge, oldDispatch := gradeLoadIssue, gradeProjectsDir, runJudge, runDispatch
	t.Cleanup(func() {
		gradeLoadIssue, gradeProjectsDir, runJudge, runDispatch = oldLoad, oldDir, oldJudge, oldDispatch
	})
	gradeLoadIssue = func(id string) (bd.Issue, error) {
		if id == "at-missing" {
			return bd.Issue{}, errors.New("not found")
		}
		return bd.Issue{ID: id, Description: desc}, nil
	}
	gradeProjectsDir = func() (string, error) { return projects, nil }
	runJudge = func(RunManifest, TaskSpec) (JudgeResult, error) {
		t.Fatal("Grade called the judge")
		return JudgeResult{}, nil
	}
	runDispatch = func([]string) (string, error) {
		t.Fatal("Grade dispatched a run")
		return "", nil
	}
	return projects
}

func writeLead(t *testing.T, projects string) {
	t.Helper()
	dir := filepath.Join(projects, "-proj")
	if err := os.MkdirAll(filepath.Join(dir, gradeSession, "subagents"), 0o755); err != nil {
		t.Fatal(err)
	}
	lead := toolUse("2026-12-01T10:00:00Z", "t1", "claude-opus-4-7", "Edit", map[string]any{"file_path": "/wt/a.go"}) +
		toolUse("2026-12-01T10:00:00Z", "t1", "claude-opus-4-7", "Edit", map[string]any{"file_path": "/wt/a.go"}) + // duplicate line of one turn
		toolUse("2026-12-01T10:01:00Z", "t2", "claude-opus-4-7", "Bash", map[string]any{"command": "git commit -m 'x'"}) +
		toolUse("2026-12-01T10:02:00Z", "t3", "claude-opus-4-7", "Bash", map[string]any{"command": "go test ./... 2>&1 | tail -5"}) +
		toolUse("2026-12-01T10:03:00Z", "t4", "claude-opus-4-7", "Read", map[string]any{"file_path": "/wt/a.go"}) +
		toolUse("2026-12-01T10:03:30Z", "t5", "claude-opus-4-7", "Write", map[string]any{"file_path": "/home/u/.claude/jobs/abc/tmp/note.txt"}) // scratch, not a repo write
	sub := toolUse("2026-12-01T10:04:00Z", "s1", "claude-opus-4-7", "Edit", map[string]any{"file_path": "/wt/b.go"})
	if err := os.WriteFile(filepath.Join(dir, gradeSession+".jsonl"), []byte(lead), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, gradeSession, "subagents", "agent-1.jsonl"), []byte(sub), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGradeLeadEditsCountsLeadOnly(t *testing.T) {
	projects := seamsFor(t, "problem: p\nsession: "+gradeSession+"\nsession: 99999999-0000-0000-0000-000000000000\n")
	writeLead(t, projects)

	var buf bytes.Buffer
	if err := Grade([]string{"at-x"}, &buf); err != nil {
		t.Fatalf("Grade: %v", err)
	}
	var res GradeResult
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatalf("output is not one JSON object: %v: %s", err, buf.String())
	}
	if res.LeadEdits.Count != 2 {
		t.Fatalf("leadEdits.count = %d, want 2 (lead Edit + lead git commit): %+v", res.LeadEdits.Count, res.LeadEdits.Events)
	}
	if got := res.LeadEdits.Events[0]; got.Tool != "Edit" || got.Ref != "/wt/a.go" || got.Session != gradeSession {
		t.Fatalf("event 0 = %+v", got)
	}
	if got := res.LeadEdits.Events[1]; got.Tool != "Bash" || !strings.Contains(got.Ref, "git commit") {
		t.Fatalf("event 1 = %+v", got)
	}
	if len(res.MissingTranscripts) != 1 || res.MissingTranscripts[0] != "99999999-0000-0000-0000-000000000000" {
		t.Fatalf("missingTranscripts = %v", res.MissingTranscripts)
	}
	if res.CostUSD <= 0 || res.Turns != 6 || res.ToolCalls != 6 || res.ElapsedSeconds != 240 {
		t.Fatalf("cost=%v turns=%d tools=%d elapsed=%d", res.CostUSD, res.Turns, res.ToolCalls, res.ElapsedSeconds)
	}
	if res.LaterCorrections.Checked {
		t.Fatalf("laterCorrections.checked = true with no repo")
	}
}

func TestGradeEmptyListsAreArraysAndFailedIDsJoin(t *testing.T) {
	seamsFor(t, "problem: p\n")
	var buf bytes.Buffer
	err := Grade([]string{"at-a", "at-missing", "at-b"}, &buf)
	if err == nil || !strings.Contains(err.Error(), "at-missing") || strings.Contains(err.Error(), "at-a") {
		t.Fatalf("err = %v, want one error naming only at-missing", err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d output lines, want 2: %q", len(lines), buf.String())
	}
	for _, key := range []string{`"sessions":[]`, `"missingTranscripts":[]`, `"unpricedModels":[]`, `"events":[]`, `"commits":[]`} {
		if !strings.Contains(lines[0], key) {
			t.Fatalf("output lacks %s: %s", key, lines[0])
		}
	}
}

func TestBashWritesRepo(t *testing.T) {
	yes := []string{
		"git commit -m x",
		"git -C /wt commit --amend",
		"sed -i '' 's/a/b/' f.go",
		"sed -n -i 's/a/b/' f.go",
		"perl -pi -e 's/a/b/' f.go",
		"perl -0pi -e 's/a/b/' f.go",
		"echo hi > notes.txt",
		"cat > internal/x.go <<'EOF'\npackage x\nEOF",
		"echo hi >> /wt/CHANGELOG.md",
		"printf x | tee out.txt",
		`echo hi > "docs/a b.md"`,
	}
	no := []string{
		"go test ./... 2>&1 | tail -5",
		"echo hi > /dev/null",
		"echo hi > /tmp/x",
		"echo hi > $CLAUDE_JOB_DIR/tmp/x",
		"echo hi > ~/.claude/jobs/x/note",
		`git log --format="%h > %s"`,
		"sed -n '1,5p' f.go",
		"rg -n 'a -> b' .",
		"cat <<'EOF'\nfoo > bar\ngit commit\nEOF",
		"echo 'git commit'",
		"make 2>&1",
	}
	for _, c := range yes {
		if !bashWritesRepo(c) {
			t.Errorf("bashWritesRepo(%q) = false, want true", c)
		}
	}
	for _, c := range no {
		if bashWritesRepo(c) {
			t.Errorf("bashWritesRepo(%q) = true, want false", c)
		}
	}
}

// gitIn runs git in dir for building a fixture repo.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir,
		"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestGradeLaterCorrections(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one\ntwo\nthree\n")
	write("b.txt", "keep\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "base")

	// The PR merge adds lines 4-5 of a.txt.
	write("a.txt", "one\ntwo\nthree\nadded4\nadded5\n")
	gitIn(t, repo, "commit", "-q", "-am", "feat: widgets (#7)")

	// Unrelated edit above the added lines: shifts them, is not a correction.
	write("a.txt", "zero\none\ntwo\nthree\nadded4\nadded5\n")
	gitIn(t, repo, "commit", "-q", "-am", "chore: header")
	// Edit to another file: not a correction.
	write("b.txt", "keep\nmore\n")
	gitIn(t, repo, "commit", "-q", "-am", "chore: b")
	// Edit to an added line (now line 6): a correction.
	write("a.txt", "zero\none\ntwo\nthree\nadded4\nfixed5\n")
	gitIn(t, repo, "commit", "-q", "-am", "fix: widgets follow-up")

	got := laterCorrections(repo, []string{gradeRepoPR})
	if !got.Checked {
		t.Fatalf("checked = false, want true")
	}
	if len(got.Commits) != 1 || got.Commits[0].Subject != "fix: widgets follow-up" ||
		len(got.Commits[0].Files) != 1 || got.Commits[0].Files[0] != "a.txt" {
		t.Fatalf("commits = %+v, want only the follow-up fix touching a.txt", got.Commits)
	}

	if unchecked := laterCorrections(repo, []string{"https://github.com/acme/widgets/pull/999"}); unchecked.Checked {
		t.Fatalf("checked = true for a PR with no merge commit")
	}
	if unchecked := laterCorrections(filepath.Join(repo, "nope"), []string{gradeRepoPR}); unchecked.Checked {
		t.Fatalf("checked = true for a missing repo")
	}
}
