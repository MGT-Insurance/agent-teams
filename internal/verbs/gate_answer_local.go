// clear-gate --answer outside a Dispatcher run: the message is one the relay on
// this machine recorded (internal/ownermsg).
package verbs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/initiative"
	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
)

// localAnswer is an accepted answer and the record it came from.
type localAnswer struct {
	record ownermsg.Record
	answer ownermsg.Answer
	// ask is the question's text, "" when none was recorded.
	ask string
}

func (a *localAnswer) gate() answeredGate {
	kind, pr, _ := strings.Cut(strings.TrimPrefix(a.answer.Label, "gate:"), ":")
	return answeredGate{Gate: a.answer.Label, Kind: kind, PR: pr}
}

// recordLocalAnswer checks that the message named by --answer answers one open
// question of this initiative and records that it does. Every refusal writes
// nothing. Running it again for an accepted message returns the same answer.
func (c *clearGateKong) recordLocalAnswer(ctx *cli.Context) (*localAnswer, error) {
	id := *c.Answer
	refuse := func(format string, args ...any) (*localAnswer, error) {
		return nil, fmt.Errorf("ateam clear-gate: "+format+"; no label or comment was changed", args...)
	}
	if !ownerMessageID.MatchString(id) {
		return nil, cli.Usagef("ateam clear-gate: --answer takes the message id from the inbox text (20 to 40 lowercase letters and digits), not %q", id)
	}
	switch c.Kind {
	case "", "question", "review", "live-test-review":
	default:
		return nil, cli.Usagef("ateam clear-gate: --kind is question, review or live-test-review, not %q", c.Kind)
	}
	pr := ""
	if c.PR != "" {
		canonical, ok := initiative.CanonicalPRURL(c.PR)
		if !ok {
			return nil, cli.Usagef("ateam clear-gate: --pr must be a full GitHub PR URL (https://github.com/<owner>/<repo>/pull/<number>), got %q", c.PR)
		}
		pr = canonical
	}

	record, err := ownermsg.Load(ctx.Home, id)
	if errors.Is(err, fs.ErrNotExist) {
		return refuse("the relay on this machine recorded no message %s", id)
	}
	if err != nil {
		return refuse("%v", err)
	}
	// A bad setting elsewhere in the config does not unset the owner id.
	config, _ := ownermsg.LoadConfig(ctx.Home)
	if config.OwnerID == 0 {
		return refuse("this session has no owner id, so the sender cannot be checked; the relay and the DRI session both need it: write %s/telegram/owner-id, or set AGENT_TEAMS_TELEGRAM_OWNER_ID for both", ctx.Home)
	}
	if record.Sender != config.OwnerID {
		return refuse("message %s is not from your human", id)
	}
	if record.Initiative != c.ID {
		return refuse("message %s was sent in the topic of %s, not %s", id, record.Initiative, c.ID)
	}
	if record.OwnWords() == "" {
		return refuse("message %s has none of your human's own words", id)
	}

	issue, err := bd.ShowIssue(ctx.BD, c.ID)
	if err != nil {
		return refuse("could not read %s: %v", c.ID, err)
	}
	var open, match []ownermsg.Question
	for _, q := range ownermsg.Open(ctx.Home, c.ID, issue.Labels) {
		switch q.Kind {
		case "question", "review", "live-test-review":
		default:
			continue
		}
		open = append(open, q)
		switch {
		case c.Kind != "":
			label := "gate:" + c.Kind
			if pr != "" {
				label += ":" + pr
			}
			if q.Label == label {
				match = append(match, q)
			}
		case pr == "" || q.PR == pr:
			match = append(match, q)
		}
	}

	previous, err := ownermsg.LoadAnswer(ctx.Home, id)
	if err != nil {
		return refuse("%v", err)
	}
	if previous != nil {
		a := &localAnswer{record: record, answer: *previous}
		gate := a.gate()
		other := (c.Kind != "" && c.Kind != gate.Kind) || (pr != "" && pr != gate.PR)
		stillOpen := false
		for _, q := range open {
			if q.Label != previous.Label {
				continue
			}
			if !q.Raised.Equal(previous.Raised) {
				return refuse("message %s answered an earlier raise of %s; it cannot answer this one", id, previous.Label)
			}
			stillOpen, a.ask = true, q.Ask
		}
		done := previous.Topic && previous.Steward
		if other || (!stillOpen && done && len(match) > 0) {
			return refuse("message %s already answered %s; it cannot answer another question", id, previous.Label)
		}
		return a, nil
	}

	// An edit is a new record of the same message, so what any version of it
	// answered binds them all.
	versions, err := ownermsg.Versions(ctx.Home, record.Chat, record.MessageID)
	if err != nil {
		return refuse("%v", err)
	}
	for _, v := range versions {
		earlier, err := ownermsg.LoadAnswer(ctx.Home, v.ID)
		if err != nil {
			return refuse("%v", err)
		}
		if earlier != nil && (len(match) != 1 || match[0].Label != earlier.Label || !match[0].Raised.Equal(earlier.Raised)) {
			return refuse("another version of this message already answered %s; it cannot answer another question", earlier.Label)
		}
	}

	if len(match) != 1 {
		if len(open) == 0 {
			return refuse("%s has no open question", c.ID)
		}
		var list strings.Builder
		for _, q := range open {
			flags := " --kind " + q.Kind
			if q.PR != "" {
				flags += " --pr " + q.PR
			}
			fmt.Fprintf(&list, "\n  %s %s: ateam clear-gate %s --answer %s%s", q.Label, mailHeaderField(q.Ask), c.ID, id, flags)
		}
		return refuse("that does not name exactly one open question; the open ones are:%s\n", list.String())
	}
	q := match[0]
	if q.Raised.IsZero() {
		return refuse("there is no record of when %s was raised; raise it again with ateam gate", q.Label)
	}
	if record.SentAt.Truncate(time.Second).Before(q.Raised.Truncate(time.Second)) {
		return refuse("message %s was sent before %s was raised", id, q.Label)
	}

	answer := ownermsg.Answer{Label: q.Label, Raised: q.Raised, At: time.Now().UTC()}
	created, err := ownermsg.CreateAnswer(ctx.Home, id, answer)
	if err != nil {
		return refuse("%v", err)
	}
	if !created {
		return refuse("message %s is being used by another clear-gate; run the command again", id)
	}
	return &localAnswer{record: record, answer: answer, ask: q.Ask}, nil
}

// finishLocalAnswer posts the topic line and tells the steward, each once. A
// failure warns: the gate is already cleared, and the same command retries.
func (c *clearGateKong) finishLocalAnswer(ctx *cli.Context, a *localAnswer) {
	id := a.record.ID
	fmt.Fprintf(ctx.Stdout, "%s of %s answered with message %s\n", a.answer.Label, c.ID, id)
	done := func(what string, err error, mark *bool) {
		if err == nil {
			*mark = true
			err = ownermsg.UpdateAnswer(ctx.Home, id, a.answer)
		}
		if err != nil {
			fmt.Fprintf(ctx.Stderr, "ateam clear-gate: warning: %s: %v; run the command again\n", what, err)
		}
	}
	if !a.answer.Topic {
		post := c.topicLine
		if post == nil {
			post = defaultTopicLine
		}
		done("the topic line was not posted", post(ctx, c.ID, fmt.Sprintf("Taken as your answer for %s.", c.ID)), &a.answer.Topic)
	}
	if !a.answer.Steward {
		var err error
		if hasSteward(ctx) {
			err = c.sendStewardAnswered(ctx, a)
		}
		done("the steward was not told", err, &a.answer.Steward)
	}
}

// sendStewardAnswered mails the steward-answered note, as notifyToSteward
// sends a gate.
func (c *clearGateKong) sendStewardAnswered(ctx *cli.Context, a *localAnswer) error {
	lines := []string{fmt.Sprintf("Your human answered %s of %s in its topic. The DRI has the answer: relay nothing and send no ack.", a.answer.Label, c.ID)}
	if a.ask != "" {
		lines = append(lines, "Question: "+mailHeaderField(a.ask))
	}
	for _, line := range strings.Split(ownermsg.LineBreaks.Replace(a.record.OwnWords()), "\n") {
		lines = append(lines, "own| "+line)
	}
	lines = append(lines, "Record the ledger verdict (steward-reply steps 3 and 4).")

	envelope, err := BuildStewardAnsweredEnvelope(c.ID, strings.Join(lines, "\n"))
	if err != nil {
		return err
	}
	file, err := writeEnvelopeToTemp(envelope)
	if err != nil {
		return err
	}
	defer os.Remove(file)

	send := c.stewardNote
	if send == nil {
		send = func(ctx *cli.Context, file string) error {
			return newLocalSend(StewardHandle, file, "gate", "").Run(ctx)
		}
	}
	return send(ctx, file)
}
