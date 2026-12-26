package verbs

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
)

const answerPR = "https://github.com/o/r/pull/1"

// answerRig is a laptop with initiative at-abc, a steward and owner id 42.
type answerRig struct {
	ctx      *cli.Context
	bd       *fakeMailBD
	lines    []string
	notes    []string
	topicErr error
	noteErr  error
}

func newAnswerRig(t *testing.T, labels ...string) *answerRig {
	t.Helper()
	t.Setenv("DSP_BEAD", "")
	t.Setenv("AGENT_TEAMS_TELEGRAM_OWNER_ID", "42")
	r := &answerRig{ctx: newRelayCtx(t), bd: newFakeMailBD("at-abc", "open")}
	r.ctx.BD = r.bd
	marker := StewardSessionMarkerPath(r.ctx)
	if err := os.MkdirAll(filepath.Dir(marker), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.bd.recipient.Labels = []string{"human"}
	for _, label := range labels {
		r.raise(t, label, time.Now().Add(-time.Minute))
	}
	return r
}

func (r *answerRig) raise(t *testing.T, label string, at time.Time) {
	t.Helper()
	if !slices.Contains(r.bd.recipient.Labels, label) {
		r.bd.recipient.Labels = append(r.bd.recipient.Labels, label)
	}
	if err := ownermsg.RecordGate(r.ctx.Home, "at-abc", ownermsg.Question{Label: label, Ask: "Ship it?", Raised: at}); err != nil {
		t.Fatal(err)
	}
}

// message records one message and returns its id.
func (r *answerRig) message(t *testing.T, n int, change func(*ownermsg.Record)) string {
	t.Helper()
	record := ownermsg.Record{
		ID:         ownermsg.NewID("-1", n, n),
		Initiative: "at-abc",
		Message:    ownermsg.Message{Chat: "-1", MessageID: n, Sender: 42, SentAt: time.Now(), Text: "yes"},
	}
	if change != nil {
		change(&record)
	}
	if _, err := ownermsg.Save(r.ctx.Home, record); err != nil {
		t.Fatal(err)
	}
	return record.ID
}

func (r *answerRig) clear(id, pr, kind string) error {
	return (&clearGateKong{
		ID: "at-abc", PR: pr, Kind: kind, Answer: &id,
		topicLine: func(_ *cli.Context, _, line string) error {
			if r.topicErr == nil {
				r.lines = append(r.lines, line)
			}
			return r.topicErr
		},
		stewardNote: func(_ *cli.Context, file string) error {
			data, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			if r.noteErr == nil {
				r.notes = append(r.notes, string(data))
			}
			return r.noteErr
		},
	}).Run(r.ctx)
}

func TestClearGateLocalAnswer(t *testing.T) {
	r := newAnswerRig(t, "gate:question")
	id := r.message(t, 1, nil)
	if err := r.clear(id, "", ""); err != nil {
		t.Fatal(err)
	}
	if len(r.bd.recipient.Labels) != 0 {
		t.Fatal(r.bd.recipient.Labels)
	}
	if !slices.Equal(r.lines, []string{"Taken as your answer for at-abc."}) || len(r.notes) != 1 {
		t.Fatal(r.lines, r.notes)
	}
	initiativeID, body, ok := ParseStewardAnsweredEnvelope(r.notes[0])
	want := "Your human answered gate:question of at-abc in its topic. The DRI has the answer: relay nothing and send no ack.\n" +
		"Question: Ship it?\nown| yes\nRecord the ledger verdict (steward-reply steps 3 and 4)."
	if !ok || initiativeID != "at-abc" || body != want {
		t.Fatalf("%q", r.notes[0])
	}
	// Again: nothing is posted twice.
	if err := r.clear(id, "", ""); err != nil {
		t.Fatal(err)
	}
	if len(r.lines) != 1 || len(r.notes) != 1 {
		t.Fatal(r.lines, r.notes)
	}
	// A later question is not answered by the same message.
	r.raise(t, "gate:review", time.Now().Add(-time.Minute))
	if err := r.clear(id, "", ""); err == nil || !strings.Contains(err.Error(), "already answered gate:question") {
		t.Fatal(err)
	}
	// Nor is a new raise of the same question.
	r.bd.recipient.Labels = []string{"human"}
	r.raise(t, "gate:question", time.Now().Add(time.Second))
	if err := r.clear(id, "", ""); err == nil || !strings.Contains(err.Error(), "earlier raise") {
		t.Fatal(err)
	}
}

func TestClearGateLocalAnswer_Refusals(t *testing.T) {
	cases := map[string]struct {
		change   func(*ownermsg.Record)
		pr, kind string
		setup    func(r *answerRig)
		want     string
	}{
		"not the owner":    {change: func(m *ownermsg.Record) { m.Sender = 7 }, want: "not from your human"},
		"other initiative": {change: func(m *ownermsg.Record) { m.Initiative = "at-xyz" }, want: "in the topic of at-xyz"},
		"forward":          {change: func(m *ownermsg.Record) { m.Forwarded, m.Text = true, "" }, want: "own words"},
		"older":            {change: func(m *ownermsg.Record) { m.SentAt = time.Now().Add(-time.Hour) }, want: "was sent before"},
		"two open": {setup: func(r *answerRig) {
			r.bd.recipient.Labels = append(r.bd.recipient.Labels, "gate:review:"+answerPR)
		}, want: "ateam clear-gate at-abc --answer tg"},
		"no such kind": {kind: "review", want: "exactly one"},
		"no time":      {setup: func(r *answerRig) { r.bd.recipient.Labels = []string{"human", "gate:review"} }, want: "raise it again"},
		"none open":    {setup: func(r *answerRig) { r.bd.recipient.Labels = nil }, want: "no open question"},
	}
	for name, c := range cases {
		r := newAnswerRig(t, "gate:question")
		if c.setup != nil {
			c.setup(r)
		}
		before := slices.Clone(r.bd.recipient.Labels)
		id := r.message(t, 1, c.change)
		err := r.clear(id, c.pr, c.kind)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
		answer, _ := ownermsg.LoadAnswer(r.ctx.Home, id)
		if answer != nil || !slices.Equal(before, r.bd.recipient.Labels) || len(r.lines)+len(r.notes) != 0 {
			t.Errorf("%s: something was written", name)
		}
	}
}

func TestClearGateLocalAnswer_ExactLabel(t *testing.T) {
	all := []string{"gate:question", "gate:question:" + answerPR, "gate:review:" + answerPR}
	cases := []struct{ pr, kind, cleared string }{
		{"", "question", "gate:question"},
		{answerPR, "question", "gate:question:" + answerPR},
		{answerPR, "review", "gate:review:" + answerPR},
	}
	for _, c := range cases {
		r := newAnswerRig(t, all...)
		if err := r.clear(r.message(t, 1, nil), c.pr, c.kind); err != nil {
			t.Fatal(err)
		}
		want := []string{"human"}
		for _, l := range all {
			if l != c.cleared {
				want = append(want, l)
			}
		}
		if !slices.Equal(r.bd.recipient.Labels, want) {
			t.Errorf("%+v left %v", c, r.bd.recipient.Labels)
		}
	}
}

func TestClearGateLocalAnswer_RerunRedoesOnlyWhatIsMissing(t *testing.T) {
	r := newAnswerRig(t, "gate:question")
	id := r.message(t, 1, nil)
	r.noteErr = errors.New("mail down")
	if err := r.clear(id, "", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(relayStderr(r.ctx), "run the command again") || len(r.lines) != 1 || len(r.notes) != 0 {
		t.Fatal(relayStderr(r.ctx), r.lines, r.notes)
	}
	r.noteErr = nil
	if err := r.clear(id, "", ""); err != nil {
		t.Fatal(err)
	}
	if len(r.lines) != 1 || len(r.notes) != 1 {
		t.Fatal(r.lines, r.notes)
	}
}

func TestGateRecordsItsTime(t *testing.T) {
	r := newAnswerRig(t)
	before := time.Now().Add(-time.Second)
	if err := (&gateKong{ID: "at-abc", Kind: "question", Decision: "Ship it?"}).Run(r.ctx); err != nil {
		t.Fatal(err)
	}
	open := ownermsg.Open(r.ctx.Home, "at-abc", r.bd.recipient.Labels)
	if len(open) != 1 || open[0].Ask != "Ship it?" || open[0].Raised.Before(before) {
		t.Fatal(open)
	}
}

func TestClose_UnreadOwnerMail(t *testing.T) {
	fbd := &unreadMailCloseFakeBD{
		issue:    bd.Issue{ID: "at-abc"},
		messages: []bd.Issue{{ID: "at-m1", IssueType: "message", Notes: "from: owner:telegram"}},
	}
	ctx, _, _ := makeCtx(fbd, t.TempDir())
	if err := ownermsg.MarkSent(ctx.Home, ownermsg.NewID("-1", 1, 1), "at-m1"); err != nil {
		t.Fatal(err)
	}
	err := (&closeKong{ID: "at-abc"}).Run(ctx)
	if err == nil || fbd.closeCalled || !strings.Contains(err.Error(), "ateam mail inbox") || !strings.Contains(err.Error(), "at-m1") {
		t.Fatal(err)
	}
}
