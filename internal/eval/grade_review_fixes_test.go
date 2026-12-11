package eval

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestActiveSecondsDropsLongGaps(t *testing.T) {
	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return base.Add(time.Duration(m) * time.Minute) }
	// Unsorted on purpose: 0-10 (600s) and 100-101 (60s) count; the 90-minute
	// gap does not.
	if got := activeSeconds([]time.Time{at(101), at(0), at(10), at(100)}); got != 660 {
		t.Fatalf("activeSeconds = %d, want 660", got)
	}
	// A 15-minute gap counts (boundary); a 16-minute gap does not.
	if got := activeSeconds([]time.Time{at(0), at(15), at(31)}); got != 900 {
		t.Fatalf("boundary activeSeconds = %d, want 900", got)
	}
	if got := activeSeconds(nil); got != 0 {
		t.Fatalf("empty activeSeconds = %d", got)
	}
}

func TestGradeActiveSecondsInOutput(t *testing.T) {
	projects := seamsFor(t, "problem: p\nsession: "+gradeSession+"\n")
	writeLead(t, projects)
	var buf bytes.Buffer
	if err := Grade([]string{"at-x"}, &buf); err != nil {
		t.Fatalf("Grade: %v", err)
	}
	var res GradeResult
	if err := json.Unmarshal(buf.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	if res.ElapsedSeconds != 240 || res.ActiveSeconds != 240 {
		t.Fatalf("elapsed=%d active=%d, want 240/240", res.ElapsedSeconds, res.ActiveSeconds)
	}
	if !strings.Contains(buf.String(), `"activeSeconds":240`) {
		t.Fatalf("output lacks activeSeconds: %s", buf.String())
	}
}

func TestGradeLaterCorrectionsIgnoresVersionBumps(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("plugins/x/.claude-plugin/plugin.json", "{\n \"version\": \"0.1.0\"\n}\n")
	write("plugins/x/bin/ateam.version", "0.1.0\n")
	write("code.go", "a\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "base")

	write("plugins/x/.claude-plugin/plugin.json", "{\n \"version\": \"0.2.0\"\n}\n")
	write("plugins/x/bin/ateam.version", "0.2.0\n")
	write("code.go", "a\nnew\n")
	gitIn(t, repo, "commit", "-q", "-am", "feat (#7)")

	// A later release bump rewrites the version lines the PR added.
	write("plugins/x/.claude-plugin/plugin.json", "{\n \"version\": \"0.3.0\"\n}\n")
	write("plugins/x/bin/ateam.version", "0.3.0\n")
	gitIn(t, repo, "commit", "-q", "-am", "release bump")

	got := laterCorrections(repo, []string{gradeRepoPR})
	if !got.Checked || len(got.Commits) != 0 {
		t.Fatalf("checked=%v commits=%+v, want checked and no corrections for a version-only bump", got.Checked, got.Commits)
	}

	write("code.go", "a\nfixed\n")
	gitIn(t, repo, "commit", "-q", "-am", "fix")
	got = laterCorrections(repo, []string{gradeRepoPR})
	if len(got.Commits) != 1 || got.Commits[0].Subject != "fix" {
		t.Fatalf("commits = %+v, want only the real fix", got.Commits)
	}
}

func TestGradeLaterCorrectionsKeepsPartialResults(t *testing.T) {
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q", "-b", "main")
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("one\n")
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "base")
	write("one\nadded\n")
	gitIn(t, repo, "commit", "-q", "-am", "feat (#7)")
	write("one\nchanged\n")
	gitIn(t, repo, "commit", "-q", "-am", "fix")

	missing := "https://github.com/acme/widgets/pull/999"
	got := laterCorrections(repo, []string{missing, gradeRepoPR})
	if got.Checked {
		t.Fatalf("checked = true with an unmatched PR")
	}
	if len(got.UnmatchedPRs) != 1 || got.UnmatchedPRs[0] != missing {
		t.Fatalf("unmatchedPRs = %v, want [%s]", got.UnmatchedPRs, missing)
	}
	if len(got.Commits) != 1 || got.Commits[0].Subject != "fix" {
		t.Fatalf("commits = %+v, want the fix found for PR 7 kept", got.Commits)
	}

	old := gradeGit
	t.Cleanup(func() { gradeGit = old })
	gradeGit = func(r string, args ...string) (string, error) {
		if len(args) > 2 && args[0] == "log" && args[1] == "--first-parent" && args[2] == "--reverse" {
			return "", errors.New("boom")
		}
		return old(r, args...)
	}
	got = laterCorrections(repo, []string{gradeRepoPR})
	if got.Checked || !strings.Contains(got.Error, "boom") {
		t.Fatalf("checked=%v error=%q, want unchecked with the git error", got.Checked, got.Error)
	}
}
