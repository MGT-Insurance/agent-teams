package verbs

import (
	"errors"
	"os"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/transport"
)

type poSendCall struct{ handle, sender, body string }

type fakePOSend struct {
	calls []poSendCall
	err   error
}

func (f *fakePOSend) send(handle, file, sender string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		panic(err)
	}
	f.calls = append(f.calls, poSendCall{handle, sender, string(data)})
	return f.err
}

func relayPOIssue() bd.Issue {
	return bd.Issue{ID: "po-1", Status: "open", Description: "po-area: pricing\ncharter: /c/pricing.md\nworktree: /w/po-pricing\n"}
}

func runPOReply(t *testing.T, iss bd.Issue, claims claimsLocallyFunc, ps *fakePOSend, fs *fakeSend, fa *fakeAck) {
	t.Helper()
	bdq := newFakeBDQuery()
	bdq.results["thread:7"] = []bd.Issue{iss}
	cmd := &relayKong{
		bdQuery:             bdq.query,
		send:                fs.send,
		ack:                 fa.ack,
		poMailSend:          ps.send,
		claimsLocally:       claims,
		isFallbackResponder: alwaysFallbackResponder,
		knownStewardTopic:   neverKnownStewardTopic,
	}
	reply := transport.Reply{ThreadRef: "7", Text: "ship it\n[attachment: a.png]", MessageRef: "m1"}
	if err := cmd.handleReply(newRelayCtx(t), reply); err != nil {
		t.Fatal(err)
	}
}

func TestRelayPO_TopicReplyMailsPOOnly(t *testing.T) {
	ps, fs, fa := &fakePOSend{}, &fakeSend{}, &fakeAck{}
	runPOReply(t, relayPOIssue(), alwaysClaimsLocally, ps, fs, fa)
	if len(ps.calls) != 1 {
		t.Fatalf("want 1 PO mail, got %d", len(ps.calls))
	}
	c := ps.calls[0]
	if c.handle != "po-pricing" || c.sender != "telegram" {
		t.Errorf("handle/sender = %q/%q", c.handle, c.sender)
	}
	if want := "kind: po-message\nfrom: telegram\n---\nship it\n[attachment: a.png]"; c.body != want {
		t.Errorf("body = %q, want %q", c.body, want)
	}
	if len(fs.calls) != 0 {
		t.Errorf("steward must get nothing, got %d sends", len(fs.calls))
	}
	if len(fa.refs) != 1 || fa.refs[0] != "m1" {
		t.Errorf("want ack of m1, got %v", fa.refs)
	}
}

func TestRelayPO_HomeAbsentSkipped(t *testing.T) {
	ps, fs, fa := &fakePOSend{}, &fakeSend{}, &fakeAck{}
	runPOReply(t, relayPOIssue(), func(bd.Issue) bool { return false }, ps, fs, fa)
	if len(ps.calls) != 0 || len(fs.calls) != 0 {
		t.Errorf("unclaimed PO topic must send nothing: po=%d steward=%d", len(ps.calls), len(fs.calls))
	}
}

func TestRelayPO_SendFailureNoAck(t *testing.T) {
	ps, fs, fa := &fakePOSend{err: errors.New("boom")}, &fakeSend{}, &fakeAck{}
	runPOReply(t, relayPOIssue(), alwaysClaimsLocally, ps, fs, fa)
	if len(fa.refs) != 0 {
		t.Errorf("failed send must not ack, got %v", fa.refs)
	}
}

func TestRelayPO_DRITopicUnchanged(t *testing.T) {
	ps, fs, fa := &fakePOSend{}, &fakeSend{}, &fakeAck{}
	runPOReply(t, bd.Issue{ID: "at-001", Status: "open"}, alwaysClaimsLocally, ps, fs, fa)
	if len(ps.calls) != 0 {
		t.Errorf("DRI topic must not mail a PO")
	}
	if len(fs.calls) != 1 || fs.envelopes[0].InitiativeID != "at-001" || fs.envelopes[0].Body != "ship it\n[attachment: a.png]" {
		t.Errorf("DRI reply must be the steward-reply envelope, got %+v", fs.envelopes)
	}
}
