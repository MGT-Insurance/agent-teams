package verbs

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/cli"
	"github.com/mgt-insurance/agent-teams/internal/runtools"
)

// ownerMessageID is the shape of the id Dispatcher gives a message of the
// owner's. It is checked before the id goes into a request or a file name.
var ownerMessageID = regexp.MustCompile(`^[a-z0-9]{20,40}$`)

const telegramAnswerTimeout = 60 * time.Second

// plainClearHint is printed after a clear-gate without --answer in a cloud run,
// where clearing the labels tells Dispatcher nothing.
const plainClearHint = "If a message from your human answered this gate, run again with --answer <message id>: otherwise nobody else is told and the question stays open."

// recordAnswer tells Dispatcher that the message named by --answer answers this
// initiative's open gate. It writes nothing locally, so the caller clears the
// gate only when it returns nil.
func (c *clearGateKong) recordAnswer(ctx *cli.Context) error {
	id := *c.Answer
	if !ownerMessageID.MatchString(id) {
		return cli.Usagef("ateam clear-gate: --answer takes the message id from the inbox text (20 to 40 lowercase letters and digits), not %q", id)
	}
	client, ok := runtools.FromEnv()
	if !ok {
		return cli.Usagef("ateam clear-gate: --answer only works in a Dispatcher cloud run")
	}
	if own := os.Getenv("DSP_META_INITIATIVE"); c.ID != own {
		return cli.Usagef("ateam clear-gate: --answer only works for this run's own initiative (%q), not %q", own, c.ID)
	}
	do := (&http.Client{Timeout: telegramAnswerTimeout}).Do
	// Naming the same message again for its own gate is a 200, so a retry
	// after a lost response is safe.
	data, err := client.Call(do, "telegram_answer", map[string]string{"op": "telegram_answer", "message": id}, 1)
	if err != nil {
		return fmt.Errorf("ateam clear-gate: %s; no label or comment was changed", mailHeaderField(err.Error()))
	}
	var r struct {
		Gate string `json:"gate"`
	}
	if err := json.Unmarshal(data, &r); err != nil || r.Gate == "" {
		return fmt.Errorf("ateam clear-gate: run-tools telegram_answer: unexpected response; no label or comment was changed")
	}
	fmt.Fprintf(ctx.Stdout, "gate %s answered with message %s; the product owner and the steward are told\n", mailHeaderField(r.Gate), id)
	return nil
}
