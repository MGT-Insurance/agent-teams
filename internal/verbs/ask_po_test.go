package verbs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mgt-insurance/agent-teams/internal/cli"
)

// askPOSend runs `mail send <recipient>` with a body file holding text, inside
// a run when sup is set. It returns stdout, the bd calls and the error.
func askPOSend(t *testing.T, sup, recipient, text string) (string, int, error) {
	t.Helper()
	bead := ""
	if sup != "" {
		bead = "dsp-1"
	}
	t.Setenv("DSP_BEAD", bead)
	t.Setenv("DSP_SUP", sup)
	ctx, calls := newCtx(t, nil)
	err := (&sendKong{RecipientID: recipient, File: makeTempFile(t, text)}).Run(ctx)
	return ctx.Stdout.(*bytes.Buffer).String(), len(*calls), err
}

func assertNoOutbox(t *testing.T, sup string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(sup, "outbox.jsonl")); !os.IsNotExist(err) {
		t.Errorf("outbox exists (stat err %v); want nothing sent", err)
	}
}

func TestSendAskPO_InRunWritesContractLine(t *testing.T) {
	sup := t.TempDir()
	out, calls, err := askPOSend(t, sup, "po", "list them or skip them?")
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	lines := outboxLines(t, sup)
	if want := `{"op":"ask-po","body":"list them or skip them?"}`; len(lines) != 1 || lines[0] != want {
		t.Errorf("outbox = %q, want one line %s", lines, want)
	}
	want := "sent to your product owner through the run outbox; keep working, the answer arrives as mail. It is advice. Do not reply with thanks.\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if calls != 0 {
		t.Errorf("bd calls = %d, want 0", calls)
	}
}

func TestSendAskPO_CutsLongQuestion(t *testing.T) {
	got := newAskPoOp(strings.Repeat("é", maxGateOutboxAskRunes+1)).Body
	if n := len([]rune(got)); n != maxGateOutboxAskRunes {
		t.Errorf("body runes = %d, want %d", n, maxGateOutboxAskRunes)
	}
}

func TestSendAskPO_InRunRefusals(t *testing.T) {
	for _, c := range []struct{ name, recipient, text, want string }{
		{"empty file", "po", "", "is empty; nothing sent"},
		{"laptop PO handle", "po-payments", "q", `address your product owner as "po", not "po-payments"; nothing sent`},
	} {
		t.Run(c.name, func(t *testing.T) {
			sup := t.TempDir()
			_, calls, err := askPOSend(t, sup, c.recipient, c.text)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
			assertNoOutbox(t, sup)
			if calls != 0 {
				t.Errorf("bd calls = %d, want 0", calls)
			}
		})
	}
}

func TestSendAskPO_OutsideRunIsUsageError(t *testing.T) {
	_, calls, err := askPOSend(t, "", "po", "q")
	var usage *cli.UsageError
	if !errors.As(err, &usage) {
		t.Fatalf("err = %v, want a usage error", err)
	}
	if want := `"po" works only in a cloud run; for a local PO use po-<area>; nothing sent`; !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want it to contain %q", err, want)
	}
	if calls != 0 {
		t.Errorf("bd calls = %d, want 0", calls)
	}
}
