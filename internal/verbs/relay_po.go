package verbs

import (
	"os"
	"os/exec"

	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/initiative"
	"github.com/mgt-insurance/agent-teams/internal/transport"
)

// poMailSendFunc mails the file's contents to handle with the given sender.
// Injected so tests need no `ateam` subprocess.
type poMailSendFunc func(handle, file, sender string) error

// poTelegramSender is the --sender of the relay's mail to a PO (internal/po/
// doc.go section 9 item 4).
const poTelegramSender = "telegram"

// defaultPOMailSend execs `ateam mail send <handle> --file <file> --sender
// <sender>`, the same subprocess shape as defaultRelaySend.
func defaultPOMailSend(handle, file, sender string) error {
	cmd := exec.Command("ateam", "mail", "send", handle, "--file", file, "--sender", sender)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// buildPOMessage renders the relay's message to a PO: "kind: po-message" /
// "from: telegram" / "---" / the human's text.
func buildPOMessage(text string) string {
	return "kind: po-message\nfrom: " + poTelegramSender + "\n---\n" + text
}

// handlePOReply mails one reply from a PO's own topic to po-<area> and acks
// it on success. Nothing goes to the steward. Log-only on failure, like every
// other send path in relay.go.
func (c *relayKong) handlePOReply(ctx *cli.Context, reply transport.Reply, area string) {
	send := c.poMailSend
	if send == nil {
		send = defaultPOMailSend
	}
	handle := initiative.POHandlePrefix + area
	tmpPath, err := writeEnvelopeToTemp(buildPOMessage(reply.Text))
	if err != nil {
		transport.Logf(ctx.Stderr, 2, "%v — skipping", err)
		return
	}
	defer os.Remove(tmpPath)
	if err := send(handle, tmpPath, poTelegramSender); err != nil {
		transport.Logf(ctx.Stderr, 2, "ateam mail send %s failed: %v — skipping", handle, err)
		return
	}
	c.ackForward(ctx, reply.MessageRef)
}
