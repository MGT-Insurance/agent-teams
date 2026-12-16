package verbs

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
)

func poGitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimRight(string(out), "\n")
}

type charterFixture struct {
	t        *testing.T
	ws       string // $ATH, a git work tree on main
	remote   string // bare origin
	ctx      *cli.Context
	out, err *bytes.Buffer
	registry string              // the registered charter path
	msgs     map[string]bd.Issue // message beads served for `bd show <id> --json`
}

const seededStatus = "M  staged.txt\n M tracked.txt\n?? untracked.txt"

// newCharterFixture builds a temp workspace repo on main whose origin is a
// temp bare remote, seeded with an untracked file, a modified tracked file
// and a staged unrelated file. Nothing touches the real ~/.agent-teams.
func newCharterFixture(t *testing.T) *charterFixture {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	t.Setenv("ATEAM_ROLE", "")
	f := &charterFixture{t: t, ws: filepath.Join(root, "ws"), remote: filepath.Join(root, "remote.git")}
	t.Setenv("AGENT_TEAMS_HOME", f.ws)
	if err := os.MkdirAll(f.ws, 0o755); err != nil {
		t.Fatal(err)
	}
	poGitT(t, root, "init", "-q", "--bare", "-b", "main", f.remote)
	poGitT(t, f.ws, "init", "-q", "-b", "main")
	poGitT(t, f.ws, "remote", "add", "origin", f.remote)
	writeFileT(t, filepath.Join(f.ws, "tracked.txt"), "one\n")
	writeFileT(t, filepath.Join(f.ws, "staged.txt"), "one\n")
	poGitT(t, f.ws, "add", "-A")
	poGitT(t, f.ws, "commit", "-q", "-m", "init")
	poGitT(t, f.ws, "push", "-q", "origin", "HEAD:refs/heads/main")
	writeFileT(t, filepath.Join(f.ws, "tracked.txt"), "two\n")
	writeFileT(t, filepath.Join(f.ws, "staged.txt"), "two\n")
	poGitT(t, f.ws, "add", "staged.txt")
	writeFileT(t, filepath.Join(f.ws, "untracked.txt"), "x\n")

	f.registry = filepath.Join(f.ws, "po-charters", "quoting.md")
	f.useRegistry(f.registry)
	return f
}

func (f *charterFixture) useRegistry(charter string) {
	issue := bd.Issue{ID: "at-po1", Status: "open", Description: "po-area: quoting\ncharter: " + charter + "\n"}
	fbd := &fakeBD{runJSONFn: func(dst any, args ...string) error {
		if len(args) > 0 && args[0] == "show" {
			var found []bd.Issue
			if m, ok := f.msgs[args[1]]; ok {
				found = append(found, m)
			}
			raw, _ := json.Marshal(found)
			return json.Unmarshal(raw, dst)
		}
		raw, _ := json.Marshal([]bd.Issue{issue})
		return json.Unmarshal(raw, dst)
	}}
	f.ctx, f.out, f.err = makeCtx(fbd, f.ws)
}

func sampleCharterBytes(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("../po/testdata/sample-charter.md")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type mailOpts struct{ po, area, charter, change, file string }

func (f *charterFixture) mail(o mailOpts) string {
	if o.po == "" {
		o.po = "po-quoting"
	}
	if o.area == "" {
		o.area = "quoting"
	}
	if o.charter == "" {
		o.charter = f.registry
	}
	if o.change == "" {
		o.change = "new"
	}
	if o.file == "" {
		o.file = sampleCharterBytes(f.t)
	}
	body := "kind: po-charter\npo: " + o.po + "\narea: " + o.area + "\ncharter: " + o.charter +
		"\nchange: " + o.change + "\nsummary: first cut\n--------\n\n" + o.file
	p := filepath.Join(f.t.TempDir(), "mail.txt")
	writeFileT(f.t, p, body)
	return p
}

func (f *charterFixture) run(mail string) error {
	return (&poCharterWriteKong{Mail: mail}).Run(f.ctx)
}

func (f *charterFixture) head() string { return poGitT(f.t, f.ws, "rev-parse", "HEAD") }

// seededLines returns the porcelain lines of the three seeded files.
func (f *charterFixture) seededLines() string {
	var keep []string
	for _, l := range strings.Split(poGitT(f.t, f.ws, "status", "--porcelain"), "\n") {
		if !strings.Contains(l, "po-charters") {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n")
}

func TestCharterWrite_NewCommitsOnlyCharterAndPublishes(t *testing.T) {
	f := newCharterFixture(t)
	if got := f.seededLines(); got != seededStatus {
		t.Fatalf("seed status = %q", got)
	}
	if err := f.run(f.mail(mailOpts{})); err != nil {
		t.Fatal(err)
	}
	if got := poGitT(t, f.ws, "show", "--name-only", "--format=", "HEAD"); got != "po-charters/quoting.md" {
		t.Errorf("commit files = %q", got)
	}
	if got := f.seededLines(); got != seededStatus {
		t.Errorf("seeded status changed: %q", got)
	}
	if remote, local := poGitT(t, f.remote, "rev-parse", "refs/heads/main"), f.head(); remote != local {
		t.Errorf("remote main %s != local %s", remote, local)
	}
	got, _ := os.ReadFile(f.registry)
	if string(got) != sampleCharterBytes(t) {
		t.Errorf("charter bytes differ")
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	short := poGitT(t, f.ws, "rev-parse", "--short", "HEAD")
	if len(lines) != 5 || lines[0] != "charter: "+f.registry || !strings.HasPrefix(lines[1], "sha256: ") || len(lines[1]) != len("sha256: ")+8 ||
		lines[2] != "written: new" || lines[3] != "commit: "+short || lines[4] != "published: origin/main" {
		t.Errorf("output = %q", lines)
	}
	if msg := poGitT(t, f.ws, "log", "-1", "--format=%B"); !strings.HasPrefix(msg, "po-charter: quoting new "+strings.TrimPrefix(lines[1], "sha256: ")+"\n\nfirst cut") {
		t.Errorf("message = %q", msg)
	}
}

func TestCharterWrite_EditCommitsOnlyCharterNoPrev(t *testing.T) {
	f := newCharterFixture(t)
	if err := f.run(f.mail(mailOpts{})); err != nil {
		t.Fatal(err)
	}
	before := f.head()
	edited := strings.Replace(sampleCharterBytes(t), "Make quoting fast", "Make quoting very fast", 1)
	if edited == sampleCharterBytes(t) {
		t.Fatal("fixture edit did not change the file")
	}
	f.out.Reset()
	if err := f.run(f.mail(mailOpts{change: "edit", file: edited})); err != nil {
		t.Fatal(err)
	}
	if f.head() == before {
		t.Fatal("no new commit")
	}
	if got := poGitT(t, f.ws, "show", "--name-only", "--format=", "HEAD"); got != "po-charters/quoting.md" {
		t.Errorf("commit files = %q", got)
	}
	if got := f.seededLines(); got != seededStatus {
		t.Errorf("seeded status changed: %q", got)
	}
	if b, _ := os.ReadFile(f.registry); string(b) != edited {
		t.Error("charter not updated")
	}
	if m, _ := filepath.Glob(filepath.Join(f.ws, "po-charters", "*")); len(m) != 1 {
		t.Errorf("extra files in po-charters: %v", m)
	}
	if !strings.Contains(f.out.String(), "written: edit\n") {
		t.Errorf("output = %q", f.out.String())
	}
}

func TestCharterWrite_Refusals(t *testing.T) {
	invalid := "---\narea: quoting\nsignals: []\n---\n"
	cases := []struct {
		name  string
		setup func(f *charterFixture) mailOpts
		want  string
	}{
		{"new but exists", func(f *charterFixture) mailOpts {
			poGitT(t, f.ws, "checkout", "-q", "-b", "tmp")
			poGitT(t, f.ws, "checkout", "-q", "main")
			_ = os.MkdirAll(filepath.Dir(f.registry), 0o755)
			writeFileT(t, f.registry, sampleCharterBytes(t))
			return mailOpts{}
		}, "already exists"},
		{"edit but absent", func(f *charterFixture) mailOpts { return mailOpts{change: "edit"} }, "does not exist"},
		{"po mismatch", func(f *charterFixture) mailOpts { return mailOpts{po: "po-other"} }, "mail po"},
		{"area without registered PO", func(f *charterFixture) mailOpts {
			return mailOpts{area: "billing", po: "po-billing", file: strings.Replace(sampleCharterBytes(t), "area: quoting", "area: billing", 1)}
		}, "no open PO initiative"},
		{"mail charter path differs", func(f *charterFixture) mailOpts {
			return mailOpts{charter: filepath.Join(f.ws, "po-charters", "other.md")}
		}, "registered charter"},
		{"registered charter outside charters dir", func(f *charterFixture) mailOpts {
			out := filepath.Join(t.TempDir(), "quoting.md")
			f.useRegistry(out)
			return mailOpts{charter: out}
		}, "is not " + "%WS%"},
		{"invalid charter", func(f *charterFixture) mailOpts { return mailOpts{file: invalid} }, "invalid"},
		{"charter area differs", func(f *charterFixture) mailOpts {
			return mailOpts{file: strings.Replace(sampleCharterBytes(t), "area: quoting", "area: billing", 1)}
		}, "area"},
		{"role po", func(f *charterFixture) mailOpts { t.Setenv("ATEAM_ROLE", "po"); return mailOpts{} }, "ATEAM_ROLE"},
		{"not a git repo", func(f *charterFixture) mailOpts {
			if err := os.RemoveAll(filepath.Join(f.ws, ".git")); err != nil {
				t.Fatal(err)
			}
			return mailOpts{}
		}, "not a git work tree"},
		{"head not main", func(f *charterFixture) mailOpts {
			poGitT(t, f.ws, "checkout", "-q", "-b", "feature")
			return mailOpts{}
		}, "not main"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCharterFixture(t)
			o := tc.setup(f)
			var head string
			if _, err := os.Stat(filepath.Join(f.ws, ".git")); err == nil {
				head = f.head()
			}
			priorBytes, priorErr := os.ReadFile(f.registry)
			err := f.run(f.mail(o))
			if err == nil {
				t.Fatal("want refusal")
			}
			want := strings.ReplaceAll(tc.want, "%WS%", filepath.Join(f.ws, "po-charters", "quoting.md"))
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %v, want containing %q", err, want)
			}
			if strings.Contains(err.Error(), "\n") {
				t.Errorf("refusal is not one line: %q", err)
			}
			if f.out.Len() != 0 {
				t.Errorf("stdout on refusal = %q", f.out.String())
			}
			now, nowErr := os.ReadFile(f.registry)
			if (priorErr == nil) != (nowErr == nil) || string(priorBytes) != string(now) {
				t.Errorf("charter file changed")
			}
			if head != "" && f.head() != head {
				t.Errorf("new commit on refusal")
			}
		})
	}
}

func TestCharterWrite_CommitFailureRestores(t *testing.T) {
	for _, change := range []string{"new", "edit"} {
		t.Run(change, func(t *testing.T) {
			f := newCharterFixture(t)
			var prior []byte
			if change == "edit" {
				if err := f.run(f.mail(mailOpts{})); err != nil {
					t.Fatal(err)
				}
				prior, _ = os.ReadFile(f.registry)
			}
			head := f.head()
			f.out.Reset()
			writeFileT(t, filepath.Join(f.ws, ".git", "index.lock"), "")
			edited := strings.Replace(sampleCharterBytes(t), "Make quoting fast", "Make quoting very fast", 1)
			err := f.run(f.mail(mailOpts{change: change, file: edited}))
			if err == nil || !strings.Contains(err.Error(), "commit failed") {
				t.Fatalf("err = %v", err)
			}
			got, rerr := os.ReadFile(f.registry)
			if change == "new" && rerr == nil {
				t.Error("new charter file left behind")
			}
			if change == "edit" && string(got) != string(prior) {
				t.Error("edit not restored to prior bytes")
			}
			if f.head() != head || f.out.Len() != 0 {
				t.Errorf("head moved or output printed")
			}
		})
	}
}

func TestCharterWrite_PublishFailureExitsZero(t *testing.T) {
	f := newCharterFixture(t)
	// Fetch succeeds (so the sync step passes), then the push is rejected by a
	// pre-receive hook on the remote.
	hook := filepath.Join(f.remote, "hooks", "pre-receive")
	writeFileT(t, hook, "#!/bin/sh\necho nope >&2\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	remoteBefore := poGitT(t, f.remote, "rev-parse", "refs/heads/main")
	before := f.head()

	if err := f.run(f.mail(mailOpts{})); err != nil {
		t.Fatalf("publish failure must exit 0: %v", err)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[4], "published: failed: ") {
		t.Errorf("output = %q", lines)
	}
	if f.head() == before {
		t.Error("local commit missing")
	}
	if got := poGitT(t, f.remote, "rev-parse", "refs/heads/main"); got != remoteBefore {
		t.Error("remote changed despite failed push")
	}
}

// addMsg stores the mail at path as a message bead and returns its id.
func (f *charterFixture) addMsg(mailPath, notes, typ string) string {
	body, err := os.ReadFile(mailPath)
	if err != nil {
		f.t.Fatal(err)
	}
	if f.msgs == nil {
		f.msgs = map[string]bd.Issue{}
	}
	id := "at-wisp-m" + strings.Repeat("x", len(f.msgs)+1)
	f.msgs[id] = bd.Issue{ID: id, IssueType: typ, Assignee: StewardHandle, Notes: notes, Description: string(body)}
	return id
}

func TestCharterWrite_MailIDWritesTheBeadBody(t *testing.T) {
	f := newCharterFixture(t)
	id := f.addMsg(f.mail(mailOpts{}), "from: po-quoting", "message")
	if err := (&poCharterWriteKong{MailID: id}).Run(f.ctx); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f.registry); string(b) != sampleCharterBytes(t) {
		t.Error("charter bytes differ from the bead body")
	}
	if got := poGitT(t, f.ws, "show", "--name-only", "--format=", "HEAD"); got != "po-charters/quoting.md" {
		t.Errorf("commit files = %q", got)
	}
}

func TestCharterWrite_MailIDRefusals(t *testing.T) {
	cases := []struct {
		name string
		kong func(f *charterFixture) *poCharterWriteKong
		want string
	}{
		{"both", func(f *charterFixture) *poCharterWriteKong {
			return &poCharterWriteKong{Mail: "x", MailID: "y"}
		}, "exactly one"},
		{"neither", func(f *charterFixture) *poCharterWriteKong { return &poCharterWriteKong{} }, "--mail <file> or --mail-id"},
		{"unknown id", func(f *charterFixture) *poCharterWriteKong { return &poCharterWriteKong{MailID: "at-nope"} }, "not found"},
		{"wrong sender", func(f *charterFixture) *poCharterWriteKong {
			return &poCharterWriteKong{MailID: f.addMsg(f.mail(mailOpts{}), "from: eric", "message")}
		}, `is from "eric", not po-quoting`},
		{"no sender", func(f *charterFixture) *poCharterWriteKong {
			return &poCharterWriteKong{MailID: f.addMsg(f.mail(mailOpts{}), "", "message")}
		}, "is from"},
		{"other area sender", func(f *charterFixture) *poCharterWriteKong {
			return &poCharterWriteKong{MailID: f.addMsg(f.mail(mailOpts{}), "from: po-other", "message")}
		}, `is from "po-other"`},
		{"not addressed to steward", func(f *charterFixture) *poCharterWriteKong {
			id := f.addMsg(f.mail(mailOpts{}), "from: po-quoting", "message")
			m := f.msgs[id]
			m.Assignee = "at-other"
			f.msgs[id] = m
			return &poCharterWriteKong{MailID: id}
		}, `addressed to "at-other", not steward`},
		{"not a message", func(f *charterFixture) *poCharterWriteKong {
			return &poCharterWriteKong{MailID: f.addMsg(f.mail(mailOpts{}), "from: po-quoting", "task")}
		}, "is not a message"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCharterFixture(t)
			head := f.head()
			err := tc.kong(f).Run(f.ctx)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if _, serr := os.Stat(f.registry); serr == nil || f.head() != head {
				t.Error("something was written or committed")
			}
		})
	}
}

// pushFromOther advances the remote main from a second clone and returns the
// new remote SHA.
func pushFromOther(t *testing.T, f *charterFixture, file string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	poGitT(t, filepath.Dir(other), "clone", "-q", f.remote, other)
	writeFileT(t, filepath.Join(other, file), "x\n")
	poGitT(t, other, "add", "-A")
	poGitT(t, other, "commit", "-q", "-m", "advance")
	poGitT(t, other, "push", "-q", "origin", "HEAD:refs/heads/main")
	return poGitT(t, f.remote, "rev-parse", "refs/heads/main")
}

func TestCharterWrite_BehindOriginFastForwardsThenPushes(t *testing.T) {
	f := newCharterFixture(t)
	remote := pushFromOther(t, f, "x.txt")
	if err := f.run(f.mail(mailOpts{})); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	if len(lines) != 5 || lines[4] != "published: origin/main" {
		t.Errorf("stdout = %q", lines)
	}
	if !strings.Contains(f.err.String(), "synced: origin/main") {
		t.Errorf("stderr = %q", f.err.String())
	}
	if got := poGitT(t, f.ws, "rev-parse", "HEAD~1"); got != remote {
		t.Errorf("charter commit not on top of origin: %s vs %s", got, remote)
	}
	if got := poGitT(t, f.remote, "rev-parse", "refs/heads/main"); got != f.head() {
		t.Error("remote not advanced to the charter commit")
	}
	if got := f.seededLines(); got != seededStatus {
		t.Errorf("unrelated files disturbed: %q", got)
	}
}

func TestCharterWrite_DivergedRefusesNothingWritten(t *testing.T) {
	f := newCharterFixture(t)
	pushFromOther(t, f, "x.txt")
	poGitT(t, f.ws, "commit", "-q", "--allow-empty", "-m", "local only")
	head := f.head()
	err := f.run(f.mail(mailOpts{}))
	if err == nil || !strings.Contains(err.Error(), "workspace main has diverged from origin/main; sync ~/.agent-teams first") {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(f.registry); serr == nil || f.head() != head {
		t.Error("something was written or committed")
	}
}

func TestCharterWrite_OfflineFetchProceeds(t *testing.T) {
	f := newCharterFixture(t)
	if err := os.RemoveAll(f.remote); err != nil {
		t.Fatal(err)
	}
	if err := f.run(f.mail(mailOpts{})); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(f.out.String(), "\n"), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[4], "published: failed: ") {
		t.Errorf("stdout = %q", lines)
	}
}

func TestCharterWrite_EditUnchangedRefuses(t *testing.T) {
	f := newCharterFixture(t)
	if err := f.run(f.mail(mailOpts{})); err != nil {
		t.Fatal(err)
	}
	head := f.head()
	err := f.run(f.mail(mailOpts{change: "edit"}))
	if err == nil || !strings.Contains(err.Error(), "refused: charter unchanged") {
		t.Fatalf("err = %v", err)
	}
	if f.head() != head {
		t.Error("committed on a no-change edit")
	}
}

func TestCharterWrite_FastForwardFailureRefusesDistinctly(t *testing.T) {
	f := newCharterFixture(t)
	other := filepath.Join(t.TempDir(), "other")
	poGitT(t, filepath.Dir(other), "clone", "-q", f.remote, other)
	writeFileT(t, filepath.Join(other, "tracked.txt"), "from origin\n")
	poGitT(t, other, "commit", "-q", "-am", "advance")
	poGitT(t, other, "push", "-q", "origin", "HEAD:refs/heads/main")
	head := f.head()
	// tracked.txt is dirty locally (fixture) and origin changed it too.
	err := f.run(f.mail(mailOpts{}))
	if err == nil || !strings.Contains(err.Error(), "refused: could not fast-forward main from origin/main: ") || strings.Contains(err.Error(), "diverged") {
		t.Fatalf("err = %v", err)
	}
	if _, serr := os.Stat(f.registry); serr == nil || f.head() != head {
		t.Error("something was written or committed")
	}
}
