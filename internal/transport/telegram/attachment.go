package telegram

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
)

const (
	// maxAttachmentBytes caps one inbound download (the Bot API's own getFile
	// ceiling is 20 MB).
	maxAttachmentBytes = 20 << 20
	// inboxMaxAge is how long a downloaded attachment is kept.
	inboxMaxAge = ownermsg.FileKeep
	// maxAttachmentNameLen caps the sanitized local file name, in bytes.
	maxAttachmentNameLen = 100
)

// attachmentKind reports which downloadable attachment msg carries: "document",
// "photo", or "" for none. An animation (a GIF arrives as both an animation and
// a document) is not an attachment, matching messageBody's detection order.
func attachmentKind(msg *message) string {
	switch {
	case msg.Animation != nil:
		return ""
	case len(msg.Photo) > 0:
		return "photo"
	case msg.Document != nil:
		return "document"
	}
	return ""
}

// attachmentLine downloads msg's attachment and returns the line appended to
// the reply body: "attachment: <kind>\t<abs path>", or
// "[attachment unavailable: <reason>]" on any failure. It never fails the
// message — the poll offset has already advanced, so a dropped message is lost.
func (t *Telegram) attachmentLine(msg *message, kind string) string {
	line, _, _ := t.attach(msg, kind)
	return line
}

// attach is attachmentLine that also returns what Reply.Owner carries: the
// saved path, or the reason there is none.
func (t *Telegram) attach(msg *message, kind string) (line, path, fileError string) {
	saved, err := t.downloadAttachment(msg, kind)
	path, fileError = t.downloaded(msg.MessageID, saved, err)
	if err != nil {
		return "[attachment unavailable: " + t.failureReason(err) + "]", path, fileError
	}
	return "attachment: " + kind + "\t" + path, path, fileError
}

// failureReason is err on one line without the bot token.
func (t *Telegram) failureReason(err error) string {
	reason := strings.Join(strings.Fields(err.Error()), " ")
	if t.token != "" {
		reason = strings.ReplaceAll(reason, t.token, "<redacted>")
	}
	return reason
}

// downloaded turns one download's outcome into Message.FilePath and
// Message.FileError, logging a failure.
func (t *Telegram) downloaded(messageID int, path string, err error) (string, string) {
	if err == nil {
		return path, ""
	}
	reason := t.failureReason(err)
	t.logf(1, "message %d: attachment unavailable: %s", messageID, reason)
	var tooBig tooLargeError
	if errors.As(err, &tooBig) || strings.Contains(reason, "file is too big") {
		return "", ownermsg.FileTooBig
	}
	return "", reason
}

// tooLargeError is a file over the Bot API's download limit.
type tooLargeError string

func (e tooLargeError) Error() string { return string(e) }

// downloadAttachment resolves msg's file via getFile, fetches it, and writes it
// to <inboxRoot>/<chat>-<msgid>/<sanitized name> (dir 0700, file 0600).
// Errors never contain the bot token: transport errors go through
// sanitizeTransportErr, and the file URL (which embeds the token) is never
// formatted into an error.
func (t *Telegram) downloadAttachment(msg *message, kind string) (string, error) {
	var fileID, name string
	var size int64
	switch kind {
	case "photo":
		best := msg.Photo[0]
		for _, p := range msg.Photo[1:] {
			if int64(p.Width)*int64(p.Height) > int64(best.Width)*int64(best.Height) ||
				(p.Width*p.Height == best.Width*best.Height && p.FileSize > best.FileSize) {
				best = p
			}
		}
		fileID, size, name = best.FileID, best.FileSize, "photo.jpg"
	default:
		fileID, size = msg.Document.FileID, msg.Document.FileSize
		name = sanitizeFileName(msg.Document.FileName, "document")
	}
	return t.saveFile(msg, fileID, name, size)
}

// saveFile downloads one file of msg's to
// <inboxRoot>/<chat>-<msgid><dirSuffix>/<name>. name must be a safe single path element.
func (t *Telegram) saveFile(msg *message, fileID, name string, size int64) (string, error) {
	if t.inboxRoot == "" {
		return "", fmt.Errorf("inbox not configured")
	}
	t.pruneInbox()
	if fileID == "" {
		return "", fmt.Errorf("no file_id")
	}
	if size > maxAttachmentBytes {
		return "", tooLargeError(fmt.Sprintf("file too large (%d bytes, limit %d)", size, maxAttachmentBytes))
	}

	filePath, err := t.getFilePath(fileID)
	if err != nil {
		return "", err
	}

	dir := filepath.Join(t.inboxRoot, strconv.FormatInt(msg.Chat.ID, 10)+"-"+strconv.Itoa(msg.MessageID)+msg.dirSuffix)
	if dir, err = filepath.Abs(dir); err != nil {
		return "", fmt.Errorf("resolve inbox dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create inbox dir: %w", err)
	}

	// file_path is Telegram-supplied: used only to build the request URL, never
	// the local name.
	resp, err := t.httpClient.Get(fmt.Sprintf("%s/file/bot%s/%s", t.baseURL, t.token, filePath))
	if err != nil {
		return "", t.sanitizeTransportErr(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}

	dest := filepath.Join(dir, name)
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("create file: %w", err)
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxAttachmentBytes+1))
	closeErr := f.Close()
	switch {
	case copyErr != nil:
		os.Remove(dest)
		return "", t.sanitizeTransportErr(copyErr)
	case n > maxAttachmentBytes:
		os.Remove(dest)
		return "", tooLargeError(fmt.Sprintf("file too large (over %d bytes)", maxAttachmentBytes))
	case closeErr != nil:
		os.Remove(dest)
		return "", fmt.Errorf("write file: %w", closeErr)
	}
	return dest, nil
}

// getFilePath calls getFile and returns the server-side file_path.
func (t *Telegram) getFilePath(fileID string) (string, error) {
	resp, err := t.httpClient.Get(t.apiURL("getFile") + "?file_id=" + url.QueryEscape(fileID))
	if err != nil {
		return "", t.sanitizeTransportErr(err)
	}
	defer resp.Body.Close()

	var r struct {
		OK     bool `json:"ok"`
		Result struct {
			FilePath string `json:"file_path"`
			FileSize int64  `json:"file_size"`
		} `json:"result"`
		Description string `json:"description"`
	}
	if err := decodeJSON(resp.Body, &r); err != nil {
		return "", fmt.Errorf("getFile: HTTP %d", resp.StatusCode)
	}
	if !r.OK {
		return "", fmt.Errorf("getFile: %s", r.Description)
	}
	if r.Result.FilePath == "" {
		return "", fmt.Errorf("getFile: no file_path")
	}
	if r.Result.FileSize > maxAttachmentBytes {
		return "", tooLargeError(fmt.Sprintf("file too large (%d bytes, limit %d)", r.Result.FileSize, maxAttachmentBytes))
	}
	return r.Result.FilePath, nil
}

// sanitizeFileName reduces a sender-supplied name to a safe single path
// element: base name only, no separators or control characters, length-capped,
// never "." / "..". Falls back to fallback when nothing usable remains.
func sanitizeFileName(raw, fallback string) string {
	raw = strings.ReplaceAll(raw, "\\", "/")
	name := filepath.Base(raw)
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == 0 || unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	for len(name) > maxAttachmentNameLen {
		_, sz := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-sz]
	}
	if name == "" || name == "." || name == ".." {
		return fallback
	}
	return name
}

// pruneInbox deletes inbox entries last modified more than inboxMaxAge ago.
// Best-effort: failures are logged and never block delivery.
func (t *Telegram) pruneInbox() {
	if t.inboxRoot == "" {
		return
	}
	entries, err := os.ReadDir(t.inboxRoot)
	if err != nil {
		if !os.IsNotExist(err) {
			t.logf(1, "inbox prune: %v", err)
		}
		return
	}
	cutoff := time.Now().Add(-inboxMaxAge)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(t.inboxRoot, e.Name())); err != nil {
			t.logf(1, "inbox prune: %v", err)
		}
	}
}
