package verbs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
)

// mailFor is the mails in f assigned to id.
func mailFor(f *fakeMailBD, id string) []*bd.Issue {
	var out []*bd.Issue
	for _, m := range f.messages {
		if m.Assignee == id {
			out = append(out, m)
		}
	}
	return out
}

// stewardDeliveries is how many messages reached the steward, whichever way
// they were sent.
func (r *directRig) stewardDeliveries() int {
	return len(r.steward.calls) + len(mailFor(r.mail, StewardHandle))
}

func withSteward(t *testing.T, ctx *cli.Context) {
	t.Helper()
	marker := StewardSessionMarkerPath(ctx)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClearGateLocalAnswer_AnEditCannotAnswerASecondQuestion(t *testing.T) {
	r := newAnswerRig(t, "gate:question", "gate:review")
	first := r.message(t, 1, nil)
	if err := r.clear(first, "", "question"); err != nil {
		t.Fatal(err)
	}
	edit := r.message(t, 2, func(m *ownermsg.Record) { m.MessageID, m.Edited = 1, true })
	for _, kind := range []string{"", "review"} {
		err := r.clear(edit, "", kind)
		if err == nil || !strings.Contains(err.Error(), "already answered gate:question") {
			t.Fatalf("kind %q: %v", kind, err)
		}
	}
	if !hasLabel(r.bd.recipient.Labels, "gate:review") {
		t.Fatal("the second question was cleared")
	}
}

func TestDirectSend_NotWokenWhenNobodyCanBeSeen(t *testing.T) {
	cases := map[string]struct {
		setup  func(r *directRig)
		agents agentsJSONFunc
	}{
		"agents error": {agents: func() ([]agentSession, error) { return nil, errors.New("timed out") }},
		"hosted, listed but not running": {
			setup: func(r *directRig) {
				t.Setenv("AGENT_TEAMS_HOST", "me")
				writeHosted(t, r.ctx.Home)
				r.mail.recipient.Description += "\nwhere: host:me"
			},
		},
	}
	for name, c := range cases {
		r := newDirectRig(t)
		if c.setup != nil {
			c.setup(r)
		}
		agents := c.agents
		if agents == nil {
			worktree := strings.TrimPrefix(strings.SplitN(r.mail.recipient.Description, "\n", 2)[0], "worktree: ")
			agents = func() ([]agentSession, error) { return []agentSession{{ID: "s1", CWD: worktree}}, nil }
		}
		base := r.c.direct.newSend
		r.c.direct.newSend = func(id, file, key string) *sendKong {
			s := base(id, file, key)
			s.agentsFunc = agents
			return s
		}
		withSteward(t, r.ctx)
		r.handle(t, ownerReply(1, "yes"))
		r.pass()
		if len(r.lines) != 1 || !strings.Contains(r.lines[0], "could not start") || len(r.wakes) != 1 {
			t.Errorf("%s: lines %v, wakes %v, out %s", name, r.lines, r.wakes, relayStdout(r.ctx))
		}
	}
}

func writeHosted(t *testing.T, home string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	metadata := `{"dolt_mode":"server","dolt_server_host":"db.example.com"}`
	if err := os.WriteFile(filepath.Join(home, ".beads", "metadata.json"), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
}

// goneBD is a store where one initiative can no longer be read.
type goneBD struct{ *fakeMailBD }

func (g goneBD) Run(args ...string) (string, error) {
	if len(args) > 1 && args[0] == "show" && args[1] == "at-abc" {
		return "", errors.New("Issue at-abc not found")
	}
	return g.fakeMailBD.Run(args...)
}

func TestRelayDirect_AMessageThatCannotBeSentGoesToTheStewardOnce(t *testing.T) {
	r := newDirectRig(t)
	withSteward(t, r.ctx)
	r.handle(t, ownerReply(1, "yes"))
	r.ctx.BD = goneBD{r.mail}
	now := time.Now()
	r.c.direct.now = func() time.Time { return now }
	// Many passes in seconds, as a burst of new messages causes.
	for range 12 {
		r.pass()
		now = now.Add(time.Second)
	}
	if r.stewardDeliveries() != 0 || len(r.lines) != 0 {
		t.Fatal("handed over too early", r.lines)
	}
	now = now.Add(directPatience)
	r.pass()
	want := "I could not deliver your message to the DRI for at-abc, so I gave it to the steward."
	if r.stewardDeliveries() != 1 || len(r.lines) != 1 || r.lines[0] != want || len(r.unsent(t)) != 0 {
		t.Fatal(r.stewardDeliveries(), r.lines, r.unsent(t))
	}
}

func TestRelayDirect_ABrokenInitiativeHoldsOnlyItsOwnAndHandsThemOverTogether(t *testing.T) {
	r := newDirectRig(t)
	withSteward(t, r.ctx)
	for n := 1; n <= 3; n++ {
		r.handle(t, ownerReply(n, "yes"))
	}
	// Another initiative's message, behind all of them.
	other := *ownerReply(4, "go").Owner
	id := ownermsg.NewID(other.Chat, other.MessageID, other.UpdateID)
	if _, err := ownermsg.Save(r.ctx.Home, ownermsg.Record{ID: id, Initiative: "at-other", Message: other}); err != nil {
		t.Fatal(err)
	}
	r.ctx.BD = goneBD{r.mail}
	now := time.Now()
	r.c.direct.now = func() time.Time { return now }
	r.pass()
	if len(mailFor(r.mail, "at-other")) != 1 || len(r.unsent(t)) != 3 {
		t.Fatal("the other initiative waited", r.unsent(t))
	}
	for range 4 {
		r.pass()
	}
	now = now.Add(directPatience)
	r.pass()
	if r.stewardDeliveries() != 3 || len(r.unsent(t)) != 0 {
		t.Fatal(r.stewardDeliveries(), r.unsent(t))
	}
	// A later message starts its own clock.
	r.handle(t, ownerReply(5, "again"))
	r.pass()
	if r.stewardDeliveries() != 3 || len(r.unsent(t)) != 1 {
		t.Fatal(r.stewardDeliveries(), r.unsent(t))
	}
}

func TestRelayDirect_WithNoStewardAStuckMessageIsKeptAndSaidOnce(t *testing.T) {
	r := newDirectRig(t)
	r.handle(t, ownerReply(1, "yes"))
	r.ctx.BD = goneBD{r.mail}
	now := time.Now()
	r.c.direct.now = func() time.Time { return now }
	for range 12 {
		r.pass()
		now = now.Add(time.Minute)
	}
	if r.stewardDeliveries() != 0 || len(r.lines) != 1 || len(r.unsent(t)) != 1 {
		t.Fatal(r.stewardDeliveries(), r.lines, r.unsent(t))
	}
}

// A mail stored by an earlier pass must not also be given to the steward.
func TestRelayDirect_GivingUpLeavesAStoredMailWithTheDRI(t *testing.T) {
	for _, status := range []string{"open", "closed"} {
		r := newDirectRig(t)
		withSteward(t, r.ctx)
		r.handle(t, ownerReply(1, "yes"))
		r.c.direct.fresh = nil
		key := "dedup:" + ownermsg.DedupKey(ownermsg.NewID("-1", 1, 1))
		r.mail.messages["at-old"] = &bd.Issue{ID: "at-old", IssueType: "message", Assignee: "at-abc", Status: status, Labels: []string{key}}
		if status == "closed" {
			// Read already: deliver marks it without giving up.
			r.pass()
		} else {
			r.ctx.BD = goneBD{r.mail}
			now := time.Now()
			r.c.direct.now = func() time.Time { return now }
			for range 6 {
				r.pass()
				now = now.Add(directPatience)
			}
		}
		if r.stewardDeliveries() != 0 || len(r.unsent(t)) != 0 {
			t.Errorf("%s: steward %d, lines %v, unsent %d", status, r.stewardDeliveries(), r.lines, len(r.unsent(t)))
		}
		if mail, _, _ := ownermsg.SentMail(r.ctx.Home, ownermsg.NewID("-1", 1, 1)); mail != "at-old" {
			t.Errorf("%s: marker names %q", status, mail)
		}
	}
}

func TestInbox_AnEditOfAnAnsweredMessageOffersNoOtherQuestion(t *testing.T) {
	r := newAnswerRig(t, "gate:question", "gate:review")
	if err := r.clear(r.message(t, 1, nil), "", "question"); err != nil {
		t.Fatal(err)
	}
	edit := r.message(t, 2, func(m *ownermsg.Record) { m.MessageID, m.Edited = 1, true })
	record, err := ownermsg.Load(r.ctx.Home, edit)
	if err != nil {
		t.Fatal(err)
	}
	got := ownerText(r.ctx, record)
	want := "Another version of this message already answered gate:question, so it cannot answer this one."
	if !strings.Contains(got, want) || strings.Contains(got, "--answer") {
		t.Fatal(got)
	}
}

func TestInbox_AnOldMessageCannotBeReplayed(t *testing.T) {
	r := newDirectRig(t)
	r.handle(t, ownerReply(1, "yes"))
	id := ownermsg.NewID("-1", 1, 1)
	if err := ownermsg.MarkSent(r.ctx.Home, id, "at-m1"); err != nil {
		t.Fatal(err)
	}
	mail := bd.Issue{ID: "at-m1", Assignee: "at-abc", Notes: "from: owner:telegram", Labels: []string{"dedup:" + ownermsg.DedupKey(id)}}
	if _, ok := verifiedOwnerMail(r.ctx, mail, ownermsg.MailSender); !ok {
		t.Fatal("the mail the relay sent is not verified")
	}
	mail.ID = "at-m2"
	if _, ok := verifiedOwnerMail(r.ctx, mail, ownermsg.MailSender); ok {
		t.Fatal("a second mail naming the same record is verified")
	}
}

func TestRelayDirect_ClosedPathCrashBeforeTheMarkerSendsOnce(t *testing.T) {
	r := newDirectRig(t)
	r.handle(t, ownerReply(1, "yes"))
	r.mail.recipient.Status = "closed"
	r.pass()
	if err := os.Remove(filepath.Join(r.ctx.Home, "telegram", "owner", ownermsg.NewID("-1", 1, 1)+".sent.json")); err != nil {
		t.Fatal(err)
	}
	r.c.direct.fresh = nil
	r.pass()
	if r.stewardDeliveries() != 1 || len(r.unsent(t)) != 0 {
		t.Fatal(r.stewardDeliveries(), r.unsent(t))
	}
}

// readAfterLookupBD closes the mail right after the relay first looks it up, as
// a DRI reading it at that moment does.
type readAfterLookupBD struct {
	*fakeMailBD
	read *bool
}

func (b readAfterLookupBD) RunJSON(dst any, args ...string) error {
	err := b.fakeMailBD.RunJSON(dst, args...)
	if args[0] == "list" && !*b.read {
		*b.read = true
		for _, m := range b.messages {
			m.Status = "closed"
		}
	}
	return err
}

func TestRelayDirect_MailReadDuringTheRestartLookupIsNotMailedAgain(t *testing.T) {
	r := newDirectRig(t)
	r.handle(t, ownerReply(1, "yes"))
	r.c.direct.fresh = nil
	key := "dedup:" + ownermsg.DedupKey(ownermsg.NewID("-1", 1, 1))
	r.mail.messages["at-old"] = &bd.Issue{ID: "at-old", IssueType: "message", Assignee: "at-abc", Status: "open", Labels: []string{key}}
	read := false
	r.ctx.BD = readAfterLookupBD{r.mail, &read}
	r.pass()
	if len(r.mail.messages) != 1 || len(r.unsent(t)) != 0 {
		t.Fatal(len(r.mail.messages), r.unsent(t))
	}
}

func TestClearGateLocalAnswer_NoOwnerIDSaysBothProcessesNeedIt(t *testing.T) {
	r := newAnswerRig(t, "gate:question")
	id := r.message(t, 1, nil)
	t.Setenv("AGENT_TEAMS_TELEGRAM_OWNER_ID", "")
	err := r.clear(id, "", "")
	if err == nil || !strings.Contains(err.Error(), "AGENT_TEAMS_TELEGRAM_OWNER_ID") || !strings.Contains(err.Error(), "relay") {
		t.Fatal(err)
	}
}
