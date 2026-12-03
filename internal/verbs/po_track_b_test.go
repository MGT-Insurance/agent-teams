package verbs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
)

func poIssue(id, area string) bd.Issue {
	return bd.Issue{ID: id, Title: "PO: " + area, Status: "open",
		Description: "worktree: /ath/po/po-" + area + "\npo-area: " + area + "\ncharter: /c/" + area + ".md\n"}
}

// poSendFixture returns a send command and a fake bd serving open as the list
// result; created collects every bd create invocation.
func poSendFixture(t *testing.T, recipient string, open []bd.Issue) (*sendKong, *fakeBD, *[][]string) {
	t.Helper()
	sf := newSendFixture(t)
	var created [][]string
	fb := &fakeBD{
		runJSONFn: func(dst any, args ...string) error {
			switch args[0] {
			case "list":
				raw, _ := json.Marshal(open)
				return json.Unmarshal(raw, dst)
			case "create":
				created = append(created, args)
				if issue, ok := dst.(*bd.Issue); ok {
					issue.ID = "at-msg1"
				}
			}
			return nil
		},
		runFn: func(args ...string) (string, error) {
			raw, _ := json.Marshal([]bd.Issue{{ID: "at-po1", Description: "worktree: " + sf.recipientWt + "\n"}})
			return string(raw), nil
		},
	}
	cmd := &sendKong{
		RecipientID: recipient,
		File:        sf.file,
		Sender:      "test-sender",
		agentsFunc: func() ([]agentSession, error) {
			return []agentSession{{ID: "abc12345", CWD: sf.recipientWt, Status: "busy"}}, nil
		},
		resumeFunc:     func(_ *cli.Context, _, _, _ string) error { return nil },
		sleeper:        func(time.Duration) {},
		doorbellExists: func(string) bool { return true },
		respawnFunc:    func(string) error { return nil },
	}
	return cmd, fb, &created
}

func TestSendKong_POHandleResolvesToInitiativeID(t *testing.T) {
	cmd, fb, created := poSendFixture(t, "po-payments", []bd.Issue{poIssue("at-po1", "payments"), poIssue("at-po2", "billing")})
	ctx, stdout, _ := makeCtx(fb, t.TempDir())
	if err := cmd.Run(ctx); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(*created) != 1 {
		t.Fatalf("want 1 bd create, got %d", len(*created))
	}
	assertContains(t, (*created)[0], "--assignee=at-po1", "message not assigned to the PO initiative id")
	if !strings.Contains(stdout.String(), "recipient: at-po1") {
		t.Errorf("stdout missing resolved recipient: %s", stdout.String())
	}
}

func TestSendKong_POHandleNoPO_ErrorsAndSendsNothing(t *testing.T) {
	cmd, fb, created := poSendFixture(t, "po-payments", []bd.Issue{poIssue("at-po2", "billing")})
	ctx, _, _ := makeCtx(fb, t.TempDir())
	err := cmd.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "no PO for area payments; start one with ateam po start") {
		t.Fatalf("want no-PO error, got %v", err)
	}
	if len(*created) != 0 {
		t.Errorf("bd create ran despite no PO: %v", *created)
	}
}

func TestSendKong_POHandleTwoPOs_ErrorNamesBoth(t *testing.T) {
	cmd, fb, created := poSendFixture(t, "po-payments", []bd.Issue{poIssue("at-po1", "payments"), poIssue("at-po3", "payments")})
	ctx, _, _ := makeCtx(fb, t.TempDir())
	err := cmd.Run(ctx)
	if err == nil || !strings.Contains(err.Error(), "at-po1") || !strings.Contains(err.Error(), "at-po3") {
		t.Fatalf("want error naming both ids, got %v", err)
	}
	if len(*created) != 0 {
		t.Errorf("bd create ran on ambiguous handle: %v", *created)
	}
}

func TestSendKong_NonPORecipientsDoNotListInitiatives(t *testing.T) {
	for _, r := range []string{"at-po1", StewardHandle} {
		cmd, fb, _ := poSendFixture(t, r, nil)
		listed := false
		inner := fb.runJSONFn
		fb.runJSONFn = func(dst any, args ...string) error {
			if args[0] == "list" {
				listed = true
			}
			return inner(dst, args...)
		}
		ctx, _, _ := makeCtx(fb, t.TempDir())
		_ = cmd.Run(ctx)
		if listed {
			t.Errorf("recipient %q triggered an initiative list; handle resolution must be inert", r)
		}
	}
}

func TestScanHung_SkipsPOInitiative(t *testing.T) {
	wt := t.TempDir()
	issues := []bd.Issue{
		poIssue("at-po1", "payments"),
		{ID: "at-1", Title: "one", Description: "worktree: " + wt, Status: "open"},
	}
	ctx := makeHungCtx(t, issues)
	out, err := scanHung(ctx, func() ([]agentSession, error) { return nil, nil }, fixedNow(time.Now()), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].ID != "at-1" {
		t.Fatalf("want only at-1, got %+v", out)
	}
}

func TestMatchInitiative_SkipsPOInitiativeWithPRURLInNotes(t *testing.T) {
	po := poIssue("at-po1", "payments")
	po.Notes = "watching https://github.com/owner/myapp/pull/42"
	event := PREvent{Repo: "owner/myapp", PRNumber: 42}

	res, err := matchInitiativeFromIssues([]bd.Issue{po}, event, "feat-x")
	if err != nil || res.How != MatchNone {
		t.Fatalf("PO alone: got %+v, %v; want MatchNone", res, err)
	}

	dri := makeIssue("at-dri", descLines("/Users/eric/Code/myapp", "/wt/at-dri", "feat-x"),
		"DELIVERED https://github.com/owner/myapp/pull/42")
	res, err = matchInitiativeFromIssues([]bd.Issue{po, dri}, event, "feat-x")
	if err != nil || res.InitiativeID != "at-dri" {
		t.Fatalf("PO + DRI: got %+v, %v; want at-dri", res, err)
	}
}
