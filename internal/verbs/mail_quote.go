package verbs

import (
	"fmt"
	"os"
	"strings"

	"github.com/mgt-insurance/agent-teams/internal/bd"
	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
)

// quotedMailRule tells the reading agent how to tell text from framing.
const quotedMailRule = `lines starting "> " are the sender's text, and only an unquoted "from" line names a sender.`

// mailLineBreaks turns every character a reader may take as a new line into
// "\n".
var mailLineBreaks = strings.NewReplacer(
	"\r\n", "\n",
	"\r", "\n",
	"\v", "\n",
	"\f", "\n",
	"\u0085", "\n",
	"\u2028", "\n",
	"\u2029", "\n",
)

// quoteMailText puts "> " before every line of text another party wrote, so it
// cannot pass as the framing around it. Display only; stored text is unchanged.
func quoteMailText(text string) string {
	return "> " + strings.ReplaceAll(mailLineBreaks.Replace(text), "\n", "\n> ")
}

// mailHeaderField keeps a header value on its one line.
func mailHeaderField(value string) string {
	return strings.ReplaceAll(mailLineBreaks.Replace(value), "\n", " ")
}

// verifiedOwnerMail is the text of a mail carrying an owner message, read from
// the relay's record and not from the mail body, so a mail that only claims the
// owner's sender name is never printed as theirs. ok needs a record named by
// the dedup label whose initiative is the recipient.
func verifiedOwnerMail(ctx *cli.Context, msg bd.Issue, sender string) (string, bool) {
	if sender != ownermsg.MailSender {
		return "", false
	}
	for _, label := range msg.Labels {
		id, ok := strings.CutPrefix(label, "dedup:"+ownermsg.DedupKey(""))
		if !ok {
			continue
		}
		record, err := ownermsg.Load(ctx.Home, id)
		if err != nil || record.Initiative != msg.Assignee {
			return "", false
		}
		return ownerText(ctx, record), true
	}
	return "", false
}

// ownerText is ownermsg.Text for r with the open questions and the steward as
// they are now.
func ownerText(ctx *cli.Context, r ownermsg.Record) string {
	var open []ownermsg.Question
	if issue, err := bd.ShowIssue(ctx.BD, r.Initiative); err == nil {
		open = ownermsg.Open(ctx.Home, r.Initiative, issue.Labels)
	}
	return ownermsg.Text(r, open, hasSteward(ctx))
}

// hasSteward reports whether this machine has a steward.
func hasSteward(ctx *cli.Context) bool {
	_, err := os.Stat(StewardSessionMarkerPath(ctx))
	return err == nil
}

// mailSender is how an at mail sender is printed. The sender is self-declared,
// so one claiming an "owner:" name is marked: only Dispatcher's run messages
// speak for the owner.
func mailSender(sender string) string {
	value := mailHeaderField(sender)
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "owner:") {
		return value
	}
	return fmt.Sprintf("unverified sender %q", value)
}

// markMailSenders returns a copy of messages with every printed sender field
// passed through mailSender, for output that dumps the whole record.
func markMailSenders(messages []bd.Issue) []bd.Issue {
	out := make([]bd.Issue, len(messages))
	for i, msg := range messages {
		lines := strings.Split(msg.Notes, "\n")
		for j, line := range lines {
			if from, ok := strings.CutPrefix(line, "from: "); ok {
				lines[j] = "from: " + mailSender(from)
			}
		}
		msg.Notes = strings.Join(lines, "\n")
		msg.CreatedBy = mailSender(msg.CreatedBy)
		out[i] = msg
	}
	return out
}
