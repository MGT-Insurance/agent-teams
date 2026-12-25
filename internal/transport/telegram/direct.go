package telegram

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
)

var loopbackBaseRE = regexp.MustCompile(`^http://(127\.0\.0\.1|localhost):[0-9]{1,5}/?$`)

// apiBase is the Bot API address. An override is for tests and may only name
// this machine, so the token cannot be sent elsewhere by accident.
func apiBase(override string) (string, error) {
	if override == "" {
		return "https://api.telegram.org", nil
	}
	if !loopbackBaseRE.MatchString(override) {
		return "", fmt.Errorf("AGENT_TEAMS_TELEGRAM_API_BASE must be http://127.0.0.1:<port> or http://localhost:<port>")
	}
	return strings.TrimSuffix(override, "/"), nil
}

// directConfig reads the direct-topic settings, which may change between two
// polls, and logs them at start and on change.
func (t *Telegram) directConfig() ownermsg.Config {
	if t.home == "" {
		return ownermsg.Config{}
	}
	cfg, err := ownermsg.LoadConfig(t.home)

	var line string
	switch {
	case cfg.Direct:
		line = fmt.Sprintf("direct topics: on, owner id %d", cfg.OwnerID)
	case cfg.OwnerID != 0:
		line = "direct topics: off"
	default:
		line = fmt.Sprintf("direct topics: no owner id, so topic messages go through the steward. To send yours straight to the DRI: echo <your Telegram user id> > %s/telegram/owner-id", t.home)
		if len(t.dmAllowlist) == 1 {
			for id := range t.dmAllowlist {
				line += fmt.Sprintf(" (your dm-allowlist has %d)", id)
			}
		}
	}
	var problem string
	if err != nil {
		problem = err.Error()
	}
	if state := line + "\n" + problem; state != t.directState {
		t.directState = state
		if problem != "" {
			t.logf(0, "direct topics: %s", strings.ReplaceAll(problem, "\n", "; "))
		}
		t.logf(0, "%s", line)
	}
	return cfg
}

// UnmarshalJSON keeps the message as it came: describeMessage reads fields
// this package otherwise does not model.
func (m *message) UnmarshalJSON(data []byte) error {
	type fields message
	if err := json.Unmarshal(data, (*fields)(m)); err != nil {
		return err
	}
	m.raw = append(json.RawMessage(nil), data...)
	return nil
}

// fromOwner reports whether the owner themselves sent msg: a message sent as a
// chat names that chat in sender_chat, whoever is behind it.
func fromOwner(msg *message, ownerID int64) bool {
	var sender struct {
		SenderChat *json.RawMessage `json:"sender_chat"`
	}
	if msg.From == nil || msg.From.ID != ownerID || json.Unmarshal(msg.raw, &sender) != nil {
		return false
	}
	return sender.SenderChat == nil
}

// isLocation reports whether msg is a location, which while live sends an edit
// for every move.
func isLocation(msg *message) bool {
	var m struct {
		Location *json.RawMessage `json:"location"`
	}
	return json.Unmarshal(msg.raw, &m) == nil && m.Location != nil
}

// senderName is "@bob (id 123)".
func senderName(msg *message) string {
	if msg.From == nil {
		return "an unnamed sender"
	}
	id := "id " + strconv.FormatInt(msg.From.ID, 10)
	if msg.From.Username == "" {
		return id
	}
	return "@" + msg.From.Username + " (" + id + ")"
}
