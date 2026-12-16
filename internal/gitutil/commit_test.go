package gitutil

import (
	"errors"
	"strings"
	"testing"
)

type recExec struct {
	calls [][]string
	fail  string // subcommand ("commit") to fail
}

func (e *recExec) run(name string, args ...string) ([]byte, []byte, error) {
	e.calls = append(e.calls, append([]string{name}, args...))
	if e.fail != "" && contains(args, e.fail) {
		return nil, []byte("boom\nfatal: nope\n"), errors.New("exit 1")
	}
	return []byte("abc1234\n"), nil, nil
}

func contains(a []string, s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

func TestCommitPaths_Argv(t *testing.T) {
	e := &recExec{}
	sha, err := NewWithExec(e.run).CommitPaths("/r", "msg", "po-charters/q.md")
	if err != nil || sha != "abc1234" {
		t.Fatalf("sha=%q err=%v", sha, err)
	}
	want := []string{
		"git -C /r add -- po-charters/q.md",
		"git -C /r -c commit.gpgsign=false commit --no-verify -m msg -- po-charters/q.md",
		"git -C /r rev-parse --short HEAD",
	}
	if len(e.calls) != len(want) {
		t.Fatalf("calls = %v", e.calls)
	}
	for i, w := range want {
		if got := strings.Join(e.calls[i], " "); got != w {
			t.Errorf("call %d = %q, want %q", i, got, w)
		}
	}
}

func TestCommitPaths_CommitFailureUnstages(t *testing.T) {
	e := &recExec{fail: "commit"}
	_, err := NewWithExec(e.run).CommitPaths("/r", "m", "p")
	if err == nil || !strings.Contains(err.Error(), "fatal: nope") {
		t.Fatalf("err = %v", err)
	}
	if last := strings.Join(e.calls[len(e.calls)-1], " "); last != "git -C /r reset -q -- p" {
		t.Errorf("last call = %q", last)
	}
}

func TestCurrentBranchAndPushHeadArgv(t *testing.T) {
	e := &recExec{}
	r := NewWithExec(e.run)
	if b, err := r.CurrentBranch("/r"); err != nil || b != "abc1234" {
		t.Fatalf("%q %v", b, err)
	}
	if err := r.PushHead("/r", "origin", "refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(e.calls[1], " "); got != "git -C /r push --no-verify origin HEAD:refs/heads/main" {
		t.Errorf("push = %q", got)
	}
}
