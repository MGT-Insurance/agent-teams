// Package ownermsg holds what the Telegram transport, the relay, the inbox and
// clear-gate share about messages of the owner's that go straight to a local
// DRI: the settings, the record files that prove the relay saw a message, the
// open gate questions and the text the DRI reads.
//
// A record is written only by the relay, after its chat check and sender id
// check. It does not stop a process running as the same user from writing one.
package ownermsg

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// MailSender is the sender of the mail that carries an owner message.
	MailSender = "owner:telegram"

	// FileTooBig is the Message.FileError of a file over Telegram's download
	// limit for bots. Any other FileError is a reason in words.
	FileTooBig = "over 20 MB"

	// FileKeep is how long a saved file stays on disk.
	FileKeep = 7 * 24 * time.Hour

	sentKeep = 30 * 24 * time.Hour
)

// DedupKey is the dedup label value of the mail that carries record id.
func DedupKey(id string) string { return "owner-" + id }

var (
	messageIDRE    = regexp.MustCompile(`^[a-z0-9]{20,40}$`)
	initiativeIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	recordFileRE   = regexp.MustCompile(`^([a-z0-9]{20,40})\.json$`)
)

// Config is the direct-topic settings. Direct is false when OwnerID is 0.
type Config struct {
	OwnerID int64
	Direct  bool
}

// LoadConfig reads the settings, environment first, then file. A bad value is
// returned as an error beside a usable Config: a bad owner id counts as not
// set, and a bad direct-topics value counts as off.
func LoadConfig(home string) (Config, error) {
	var cfg Config
	var errs []error

	owner, err := setting(home, "AGENT_TEAMS_TELEGRAM_OWNER_ID", "owner-id")
	if err != nil {
		errs = append(errs, err)
	}
	if owner != "" {
		n, perr := strconv.ParseInt(owner, 10, 64)
		if perr != nil || n <= 0 {
			errs = append(errs, fmt.Errorf("ownermsg: the owner id must be one positive integer, not %q", owner))
		} else {
			cfg.OwnerID = n
		}
	}

	direct, err := setting(home, "AGENT_TEAMS_TELEGRAM_DIRECT_TOPICS", "direct-topics")
	if err != nil {
		// An unreadable setting may say off.
		return cfg, errors.Join(append(errs, err)...)
	}
	switch direct {
	case "", "on":
		cfg.Direct = cfg.OwnerID != 0
	case "off":
	default:
		errs = append(errs, fmt.Errorf("ownermsg: direct-topics must be on or off, not %q; counting it as off", direct))
	}
	return cfg, errors.Join(errs...)
}

// setting is the value of env, else the trimmed content of
// <home>/telegram/<file>, else "".
func setting(home, env, file string) (string, error) {
	if v := strings.TrimSpace(os.Getenv(env)); v != "" {
		return v, nil
	}
	data, err := os.ReadFile(filepath.Join(home, "telegram", file))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("ownermsg: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// Message is one message of the owner's, built by the transport.
type Message struct {
	Chat      string `json:"chat"`
	MessageID int    `json:"message_id"`
	UpdateID  int    `json:"update_id"`
	Sender    int64  `json:"sender"`
	// SentAt is when the message was first sent; VersionAt is its edit time,
	// else SentAt.
	SentAt    time.Time `json:"sent_at"`
	VersionAt time.Time `json:"version_at"`
	// Text is the owner's own words, "" for a forward or a via-bot message.
	Text string `json:"text,omitempty"`
	// What completes "It is ___.", the edit wording included; "" for plain text.
	What      string  `json:"what,omitempty"`
	Forwarded bool    `json:"forwarded,omitempty"`
	Edited    bool    `json:"edited,omitempty"`
	ReplyTo   *string `json:"reply_to,omitempty"`
	// Other is content that is not the owner's words.
	Other []string `json:"other,omitempty"`
	// FileKey identifies the file's content (Telegram's file_unique_id), so an
	// edit that swaps the file is told from one that changes nothing.
	FileKey   string `json:"file_key,omitempty"`
	FilePath  string `json:"file_path,omitempty"`
	FileError string `json:"file_error,omitempty"`
}

// OwnWords is the owner's own words, "" when the message has none.
func (m Message) OwnWords() string {
	if m.Forwarded || strings.TrimSpace(m.Text) == "" {
		return ""
	}
	return m.Text
}

// Record is a message the relay accepted for one initiative. It is never
// rewritten.
type Record struct {
	ID         string `json:"id"`
	Initiative string `json:"initiative"`
	// Ref is the transport's opaque handle of the message, kept so the relay
	// can still react to it after a restart.
	Ref string `json:"ref,omitempty"`
	Message
}

// NewID is the id of one version of a message.
func NewID(chat string, messageID, updateID int) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s:%d:%d", chat, messageID, updateID))
	return "tg" + hex.EncodeToString(sum[:])[:24]
}

func recordDir(home string) string { return filepath.Join(home, "telegram", "owner") }

// recordPath is <home>/telegram/owner/<id><suffix>. The id comes from command
// lines, so it is checked before it becomes a file name.
func recordPath(home, id, suffix string) (string, error) {
	if !messageIDRE.MatchString(id) {
		return "", fmt.Errorf("ownermsg: %q is not a message id", id)
	}
	return filepath.Join(recordDir(home), id+suffix), nil
}

// Save writes r unless a record with its id is already there.
func Save(home string, r Record) (created bool, err error) {
	path, err := recordPath(home, r.ID, ".json")
	if err != nil {
		return false, err
	}
	if !initiativeIDRE.MatchString(r.Initiative) {
		return false, fmt.Errorf("ownermsg: %q is not an initiative id", r.Initiative)
	}
	return createJSON(path, r)
}

// Load reads one record. The error wraps fs.ErrNotExist when there is none.
func Load(home, id string) (Record, error) {
	var r Record
	path, err := recordPath(home, id, ".json")
	if err != nil {
		return r, err
	}
	if err := readJSON(path, &r); err != nil {
		return Record{}, err
	}
	if r.ID != id || !initiativeIDRE.MatchString(r.Initiative) {
		return Record{}, fmt.Errorf("ownermsg: %s does not hold record %s", path, id)
	}
	return r, nil
}

// records reads every record. A file that cannot be read is skipped and named
// in the error, so one bad file does not hide the others.
func records(home string) ([]Record, error) {
	entries, err := os.ReadDir(recordDir(home))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("ownermsg: %w", err)
	}
	var out []Record
	var errs []error
	for _, e := range entries {
		m := recordFileRE.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		r, err := Load(home, m[1])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, r)
	}
	return out, errors.Join(errs...)
}

// Used reports whether the relay has ever recorded a message here.
func Used(home string) bool {
	_, err := os.Stat(recordDir(home))
	return err == nil
}

// Versions is every recorded version of one message, in no order.
func Versions(home, chat string, messageID int) ([]Record, error) {
	all, err := records(home)
	var out []Record
	for _, r := range all {
		if r.Chat == chat && r.MessageID == messageID {
			out = append(out, r)
		}
	}
	return out, err
}

// Latest is the newest recorded version of one message, or nil.
func Latest(home, chat string, messageID int) (*Record, error) {
	versions, err := Versions(home, chat, messageID)
	var latest *Record
	for _, r := range versions {
		if latest == nil || r.VersionAt.After(latest.VersionAt) ||
			(r.VersionAt.Equal(latest.VersionAt) && r.UpdateID > latest.UpdateID) {
			latest = &r
		}
	}
	return latest, err
}

// Unsent is the records with no sent marker, by VersionAt, then message id,
// then update id. It can return records and an error together.
func Unsent(home string) ([]Record, error) {
	all, err := records(home)
	var out []Record
	for _, r := range all {
		marker, perr := recordPath(home, r.ID, ".sent.json")
		if perr != nil {
			continue
		}
		if _, serr := os.Stat(marker); errors.Is(serr, fs.ErrNotExist) {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if !a.VersionAt.Equal(b.VersionAt) {
			return a.VersionAt.Before(b.VersionAt)
		}
		if a.MessageID != b.MessageID {
			return a.MessageID < b.MessageID
		}
		return a.UpdateID < b.UpdateID
	})
	return out, err
}

type sentMarker struct {
	At   time.Time `json:"at"`
	Mail string    `json:"mail"`
}

// MarkSent writes the marker that stops a record being mailed again.
func MarkSent(home, id, mail string) error {
	path, err := recordPath(home, id, ".sent.json")
	if err != nil {
		return err
	}
	return replaceJSON(path, sentMarker{At: time.Now().UTC(), Mail: mail})
}

// SentMail is the mail named by a record's sent marker. sent is false when
// there is no marker yet; the mail is "" when the message went to the steward.
func SentMail(home, id string) (mail string, sent bool, err error) {
	path, err := recordPath(home, id, ".sent.json")
	if err != nil {
		return "", false, err
	}
	var marker sentMarker
	if err := readJSON(path, &marker); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	return marker.Mail, true, nil
}

// Answer says which question a message answered and which follow-ups are done.
// Only clear-gate writes it.
type Answer struct {
	Label   string    `json:"label"`
	Raised  time.Time `json:"raised"`
	At      time.Time `json:"at"`
	Topic   bool      `json:"topic"`
	Steward bool      `json:"steward"`
}

// LoadAnswer reads a message's answer, nil when it has answered nothing.
func LoadAnswer(home, id string) (*Answer, error) {
	path, err := recordPath(home, id, ".answer.json")
	if err != nil {
		return nil, err
	}
	var a Answer
	if err := readJSON(path, &a); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return &a, nil
}

// CreateAnswer writes a message's answer unless it already has one.
func CreateAnswer(home, id string, a Answer) (created bool, err error) {
	path, err := recordPath(home, id, ".answer.json")
	if err != nil {
		return false, err
	}
	return createJSON(path, a)
}

// UpdateAnswer replaces a message's answer.
func UpdateAnswer(home, id string, a Answer) error {
	path, err := recordPath(home, id, ".answer.json")
	if err != nil {
		return err
	}
	return replaceJSON(path, a)
}

// Prune removes sent records over 30 days old, with their markers.
func Prune(home string) error {
	all, err := records(home)
	errs := []error{err}
	for _, r := range all {
		var marker sentMarker
		markerPath, perr := recordPath(home, r.ID, ".sent.json")
		if perr != nil || readJSON(markerPath, &marker) != nil || time.Since(marker.At) < sentKeep {
			continue
		}
		// The record goes first: a record without its marker is mailed again.
		for _, suffix := range []string{".json", ".answer.json", ".sent.json"} {
			path, _ := recordPath(home, r.ID, suffix)
			if rerr := os.Remove(path); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
				errs = append(errs, rerr)
				break
			}
		}
	}
	return errors.Join(errs...)
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("ownermsg: %w", err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("ownermsg: %s: %w", path, err)
	}
	return nil
}

// tempJSON writes v to a new 0600 file beside path and returns its name.
func tempJSON(path string, v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("ownermsg: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("ownermsg: %w", err)
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", fmt.Errorf("ownermsg: %w", err)
	}
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Sync(), f.Close()); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("ownermsg: %w", err)
	}
	return f.Name(), nil
}

// createJSON links the finished file into place, so an existing one is never
// replaced and no reader sees half a file.
func createJSON(path string, v any) (bool, error) {
	tmp, err := tempJSON(path, v)
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp)
	if err := os.Link(tmp, path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return false, nil
		}
		return false, fmt.Errorf("ownermsg: %w", err)
	}
	return true, nil
}

func replaceJSON(path string, v any) error {
	tmp, err := tempJSON(path, v)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("ownermsg: %w", err)
	}
	return nil
}
