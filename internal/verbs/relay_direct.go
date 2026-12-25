// Direct topics: a message of the owner's in a work initiative's topic is
// recorded by the relay's handler and mailed to the initiative by one worker.
package verbs

import (
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
	"github.com/mgt-insurance/agent-teams/internal/transport"
)

// directInterval is how often the worker retries records that are not sent.
const directInterval = 30 * time.Second

// A record is handed to the steward after directTries failed sends, the first
// of them at least directPatience ago: every new record wakes a pass, so the
// count alone can be reached in seconds.
const (
	directTries    = 5
	directPatience = 10 * time.Minute
)

// sendFailures is the failed sends of one initiative's records, since the last
// time none of them was stuck.
type sendFailures struct {
	count int
	since time.Time
}

// directDelivery is the worker's state. The func fields are test seams; nil
// means the production one.
type directDelivery struct {
	newSend  func(id, file, dedupKey string) *sendKong
	notify   func(ctx *cli.Context, id, line string) error
	hungWake hungWakeSendFunc
	now      func() time.Time

	// wake tells the worker a record was saved. Nil outside Run.
	wake chan struct{}

	mu sync.Mutex
	// fresh holds the records this process saved and has not yet tried to
	// mail: no mail can exist for them, so none is looked up.
	fresh map[string]bool

	// Only the worker uses these: failed sends of each record, and the records
	// whose topic was told that they are stuck.
	failures map[string]sendFailures
	said     map[string]bool
}

// dropOnlyDirect reports whether reply is one that only the direct path may
// deliver. Every other path asks, and drops it.
func dropOnlyDirect(ctx *cli.Context, reply transport.Reply) bool {
	if reply.OnlyDirect {
		transport.Logf(ctx.Stderr, 2, "dropping an edit or a kind that only direct topics deliver (thread %q)", reply.ThreadRef)
	}
	return reply.OnlyDirect
}

// takeDirect records reply.Owner for initiative id. It returns true when
// nothing else is to be done with the reply, and false when the record could
// not be written.
func (c *relayKong) takeDirect(ctx *cli.Context, id string, reply transport.Reply) bool {
	m := *reply.Owner
	if m.Edited {
		previous, err := ownermsg.Latest(ctx.Home, m.Chat, m.MessageID)
		if err != nil {
			transport.Logf(ctx.Stderr, 2, "read earlier versions of the message: %v", err)
		}
		if previous != nil && sameContent(previous.Message, m) {
			transport.Logf(ctx.Stderr, 2, "dropping an edit that changes nothing (%s)", id)
			return true
		}
	}

	record := ownermsg.Record{
		ID:         ownermsg.NewID(m.Chat, m.MessageID, m.UpdateID),
		Initiative: id,
		Ref:        reply.MessageRef,
		Message:    m,
	}
	created, err := ownermsg.Save(ctx.Home, record)
	if err != nil {
		transport.Logf(ctx.Stderr, 2, "could not record the owner's message for %s: %v — not sending it directly", id, err)
		return false
	}
	if !created {
		transport.Logf(ctx.Stderr, 2, "message %s is already recorded", record.ID)
		return true
	}
	c.direct.mu.Lock()
	if c.direct.fresh == nil {
		c.direct.fresh = map[string]bool{}
	}
	c.direct.fresh[record.ID] = true
	c.direct.mu.Unlock()
	select {
	case c.direct.wake <- struct{}{}:
	default:
	}
	transport.Logf(ctx.Stderr, 2, "recorded the owner's message %s for %s", record.ID, id)
	return true
}

// sameContent reports whether b says nothing a did not: Telegram sends an edit
// for a link preview too. What is left out, being the edit wording in an edit.
func sameContent(a, b ownermsg.Message) bool {
	reply := func(m ownermsg.Message) string {
		if m.ReplyTo == nil {
			return ""
		}
		return *m.ReplyTo
	}
	return a.Text == b.Text && a.Forwarded == b.Forwarded && reply(a) == reply(b) &&
		slices.Equal(a.Other, b.Other) && a.FileKey == b.FileKey
}

// startDirect prunes old records and starts the worker. The returned func
// stops it and waits for it.
func (c *relayKong) startDirect(ctx *cli.Context) func() {
	if err := ownermsg.Prune(ctx.Home); err != nil {
		transport.Logf(ctx.Stderr, 0, "prune owner messages: %v", err)
	}
	c.direct.wake = make(chan struct{}, 1)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(directInterval)
		defer ticker.Stop()
		for {
			c.directPass(ctx, stop)
			select {
			case <-stop:
				return
			case <-c.direct.wake:
			case <-ticker.C:
			}
		}
	}()
	return func() {
		close(stop)
		<-done
	}
}

// directPass mails every record that has no sent marker, oldest first. After a
// failure it leaves that initiative's later records, so they stay in order.
func (c *relayKong) directPass(ctx *cli.Context, stop <-chan struct{}) {
	records, err := ownermsg.Unsent(ctx.Home)
	if err != nil {
		transport.Logf(ctx.Stderr, 0, "read owner messages: %v", err)
	}
	failed := map[string]bool{}
	for _, r := range records {
		select {
		case <-stop:
			return
		default:
		}
		if failed[r.Initiative] {
			continue
		}
		c.direct.mu.Lock()
		fresh := c.direct.fresh[r.ID]
		delete(c.direct.fresh, r.ID)
		c.direct.mu.Unlock()
		if err := c.deliver(ctx, r, fresh); err != nil {
			transport.Logf(ctx.Stderr, 0, "message %s for %s is not sent yet: %v", r.ID, r.Initiative, err)
			failed[r.Initiative] = !c.outOfPatience(r.Initiative) || !c.giveUp(ctx, r)
		} else {
			delete(c.direct.failures, r.Initiative)
		}
	}
	// The clock ran on through this pass, so records handed over go together.
	for initiative := range c.direct.failures {
		if !failed[initiative] {
			delete(c.direct.failures, initiative)
		}
	}
}

// outOfPatience counts one more failed send for initiative id and reports
// whether it is time to stop retrying its records.
func (c *relayKong) outOfPatience(id string) bool {
	now := time.Now
	if c.direct.now != nil {
		now = c.direct.now
	}
	if c.direct.failures == nil {
		c.direct.failures, c.direct.said = map[string]sendFailures{}, map[string]bool{}
	}
	f := c.direct.failures[id]
	if f.count == 0 {
		f.since = now()
	}
	f.count++
	c.direct.failures[id] = f
	return f.count >= directTries && now().Sub(f.since) >= directPatience
}

// giveUp hands a record that keeps failing to the steward, as a reply relayed
// without direct topics would have gone, and says so in the topic. It returns
// false while the record stays to be retried: with no steward to read it, or
// when that send fails too. A record whose mail is already stored is not handed
// over, which would deliver it twice; it is marked sent.
func (c *relayKong) giveUp(ctx *cli.Context, r ownermsg.Record) bool {
	say := func(line string) {
		if err := c.topicLine(ctx, r.Initiative, line); err != nil {
			transport.Logf(ctx.Stderr, 0, "post to the topic of %s: %v", r.Initiative, err)
		}
	}
	mail, err := readOwnerMail(ctx, r.ID)
	if err != nil {
		transport.Logf(ctx.Stderr, 0, "message %s for %s: %v", r.ID, r.Initiative, err)
		return false
	}
	if mail.ID != "" {
		id := mail.ID
		if mail.Assignee == StewardHandle {
			id = ""
		}
		if err := ownermsg.MarkSent(ctx.Home, r.ID, id); err != nil {
			transport.Logf(ctx.Stderr, 0, "mark message %s sent: %v", r.ID, err)
			return false
		}
		if id != "" && mail.Status != "closed" {
			c.reportNotWoken(ctx, r.Initiative, "the relay could not finish delivering the message", hasSteward(ctx))
		}
		return true
	}
	if !hasSteward(ctx) {
		if !c.direct.said[r.ID] {
			c.direct.said[r.ID] = true
			say(fmt.Sprintf("I could not deliver your message to the DRI for %s. I will keep trying.", r.Initiative))
		}
		return false
	}
	envelope, err := BuildStewardReplyEnvelope(r.Initiative, stewardBody(r))
	if err == nil {
		err = c.mailSteward(ctx, r, envelope)
	}
	if err != nil {
		transport.Logf(ctx.Stderr, 0, "message %s for %s could not go to the steward: %v", r.ID, r.Initiative, err)
		return false
	}
	say(fmt.Sprintf("I could not deliver your message to the DRI for %s, so I gave it to the steward.", r.Initiative))
	return true
}

// stewardBody is what an envelope to the steward carries for r: the owner's
// words when that is all there is, else the whole marked text.
func stewardBody(r ownermsg.Record) string {
	if words := r.OwnWords(); words != "" && r.What == "" {
		return words
	}
	return ownermsg.Text(r, []ownermsg.Question{}, true)
}

// mailSteward mails an envelope about r to the steward, under r's dedup key so
// that a later pass finds it, and writes the sent marker.
func (c *relayKong) mailSteward(ctx *cli.Context, r ownermsg.Record, envelope string) error {
	file, err := writeEnvelopeToTemp(envelope)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	send := c.newDirectSend(StewardHandle, file, ownermsg.DedupKey(r.ID))
	send.Sender = "human"
	sendErr := send.Run(ctx)
	if send.storedID == "" {
		if sendErr == nil {
			sendErr = fmt.Errorf("no message was stored")
		}
		return sendErr
	}
	c.ackForward(ctx, r.Ref)
	return ownermsg.MarkSent(ctx.Home, r.ID, "")
}

func (c *relayKong) newDirectSend(recipient, file, dedupKey string) *sendKong {
	if c.direct.newSend != nil {
		return c.direct.newSend(recipient, file, dedupKey)
	}
	return defaultDirectSend(recipient, file, dedupKey)
}

func (c *relayKong) topicLine(ctx *cli.Context, id, line string) error {
	if c.direct.notify != nil {
		return c.direct.notify(ctx, id, line)
	}
	return defaultTopicLine(ctx, id, line)
}

// deliver mails one record to its initiative and writes its marker, which is
// last so a crash never repeats the mail. An error means try again.
func (c *relayKong) deliver(ctx *cli.Context, r ownermsg.Record, fresh bool) error {
	// The mail of an earlier pass that is still unread: only wake for it.
	existing := ""
	if !fresh {
		mail, err := readOwnerMail(ctx, r.ID)
		if err != nil {
			return err
		}
		switch {
		case mail.ID == "":
		case mail.Assignee == StewardHandle:
			return ownermsg.MarkSent(ctx.Home, r.ID, "")
		case mail.Status == "closed":
			return ownermsg.MarkSent(ctx.Home, r.ID, mail.ID)
		default:
			existing = mail.ID
		}
	}

	issue, err := bd.ShowIssue(ctx.BD, r.Initiative)
	if err != nil {
		return fmt.Errorf("look up the initiative: %w", err)
	}
	if issue.Status == "closed" {
		return c.deliverClosed(ctx, r)
	}

	steward := hasSteward(ctx)
	text := ownermsg.Text(r, ownermsg.MarkTaken(ctx.Home, r, ownermsg.Open(ctx.Home, r.Initiative, issue.Labels)), steward)
	file, err := writeEnvelopeToTemp(text)
	if err != nil {
		return err
	}
	defer os.Remove(file)

	send := c.newDirectSend(r.Initiative, file, ownermsg.DedupKey(r.ID))
	send.existingID = existing
	sendErr := send.Run(ctx)
	if send.storedID == "" {
		if sendErr == nil {
			sendErr = fmt.Errorf("no message was stored")
		}
		return sendErr
	}
	if sendErr != nil {
		transport.Logf(ctx.Stderr, 0, "message %s is stored for %s: %v", r.ID, r.Initiative, sendErr)
	}

	c.ackForward(ctx, r.Ref)
	if send.notWoken != "" {
		c.reportNotWoken(ctx, r.Initiative, send.notWoken, steward)
	}
	return ownermsg.MarkSent(ctx.Home, r.ID, send.storedID)
}

// readOwnerMail looks for the mail of record id among open and closed ones,
// and returns the zero Issue when there is none. One the steward was given wins,
// then an unread one.
func readOwnerMail(ctx *cli.Context, id string) (bd.Issue, error) {
	var messages []bd.Issue
	if err := ctx.BD.RunJSON(&messages, "list", "--include-infra", "--all", "--label=dedup:"+ownermsg.DedupKey(id), "--json"); err != nil {
		return bd.Issue{}, fmt.Errorf("look up its mail: %w", err)
	}
	var found bd.Issue
	for _, m := range filterMessageType(messages) {
		if m.Assignee == StewardHandle {
			return m, nil
		}
		if found.ID == "" || m.Status != "closed" {
			found = m
		}
	}
	return found, nil
}

// deliverClosed hands a message for a closed initiative to the steward.
func (c *relayKong) deliverClosed(ctx *cli.Context, r ownermsg.Record) error {
	envelope, err := BuildStewardClosedInitiativeEnvelope(r.Initiative, stewardBody(r))
	if err != nil {
		return err
	}
	return c.mailSteward(ctx, r, envelope)
}

// reportNotWoken tells the steward and the topic that the message waits in the
// inbox. A failure of either is only logged: the mail is stored.
func (c *relayKong) reportNotWoken(ctx *cli.Context, id, reason string, steward bool) {
	line := fmt.Sprintf("I could not start the DRI for %s, so your message waits in its inbox.", id)
	if steward {
		wake := c.direct.hungWake
		if wake == nil {
			wake = defaultHungWakeSend
		}
		body := fmt.Sprintf("The relay could not start the DRI for %s (%s). A message from your human waits in its inbox; there is nothing to relay.", id, mailHeaderField(reason))
		if err := sendHungWakeEnvelope(ctx, wake, id, body); err != nil {
			transport.Logf(ctx.Stderr, 0, "tell the steward that %s could not be started: %v", id, err)
		} else {
			line += " I told the steward."
		}
	}
	if err := c.topicLine(ctx, id, line); err != nil {
		transport.Logf(ctx.Stderr, 0, "post to the topic of %s: %v", id, err)
	}
}

// defaultDirectSend is the in-process `ateam mail send` of an owner message.
func defaultDirectSend(id, file, dedupKey string) *sendKong {
	return newLocalSend(id, file, ownermsg.MailSender, dedupKey)
}

// defaultTopicLine posts line in the initiative's topic through notifyKong, so
// there is no new send site.
func defaultTopicLine(ctx *cli.Context, id, line string) error {
	file, err := writeEnvelopeToTemp(line)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	return (&notifyKong{ID: id, File: file, transportFor: transport.For, labelAdd: defaultLabelAdd}).Run(ctx)
}
