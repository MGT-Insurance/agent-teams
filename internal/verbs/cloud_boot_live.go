package verbs

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"time"
)

// cloudLiveWindow is how recent a file write must be to count as live work.
const cloudLiveWindow = 120 * time.Second

// cloudLive is one poll's reading of the evidence that the run is working
// even though the lead and the agents listing look idle.
type cloudLive struct {
	// HelpersBusy counts helper transcripts written since the loop started
	// whose last message is not a finished assistant turn.
	HelpersBusy int
	// NewestWrite is the newest mtime among the lead transcript, the helper
	// transcripts, and the background-task output files. Zero means none.
	NewestWrite time.Time
}

// cloudLiveFunc reads live-work evidence. since is when the poll loop started:
// a helper transcript older than that never counts as busy.
type cloudLiveFunc func(cwd, sid string, since time.Time) (cloudLive, error)

// defaultCloudLive reads the real transcripts and task output. Missing files
// are normal. It never fails, but the seam has an error so a fake can.
func defaultCloudLive(cwd, sid string, since time.Time) (cloudLive, error) {
	files := cloudActivityFiles(cwd, sid)
	var live cloudLive
	note := func(t time.Time) {
		if t.After(live.NewestWrite) {
			live.NewestWrite = t
		}
	}
	if files.Lead != "" {
		if fi, err := os.Stat(files.Lead); err == nil {
			note(fi.ModTime())
		}
	}
	for _, p := range files.Helpers {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		note(fi.ModTime())
		if !fi.ModTime().Before(since) && transcriptEndsMidTurn(p) {
			live.HelpersBusy++
		}
	}
	for _, p := range files.TaskOutputs {
		if fi, err := os.Stat(p); err == nil {
			note(fi.ModTime())
		}
	}
	return live, nil
}

// transcriptEndsMidTurn reports whether the last user or assistant record in
// the tail of path is anything but an assistant message that ended its turn.
// Other record types (api-request, queue-operation, ...) are skipped. An
// oversized last record, where the tail window parses no message, counts as
// busy. A file with no message at all, or an unreadable one, is not busy.
func transcriptEndsMidTurn(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	off := int64(0)
	if fi.Size() > cloudBootTranscriptTailBytes {
		off = fi.Size() - cloudBootTranscriptTailBytes
	}
	buf := make([]byte, fi.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil && err != io.EOF {
		return false
	}
	lines := bytes.Split(buf, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if len(bytes.TrimSpace(lines[i])) == 0 {
			continue
		}
		var rec struct {
			Type    string `json:"type"`
			Message struct {
				StopReason string `json:"stop_reason"`
			} `json:"message"`
		}
		if json.Unmarshal(lines[i], &rec) != nil {
			continue // malformed, or a partial first line of the tail window
		}
		if rec.Type != "assistant" && rec.Type != "user" {
			continue
		}
		return !(rec.Type == "assistant" && rec.Message.StopReason == "end_turn")
	}
	return off > 0
}
