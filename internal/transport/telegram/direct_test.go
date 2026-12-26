package telegram

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
	"github.com/mgt-insurance/agent-teams/internal/transport"
)

const (
	directChat    = "-100500"
	directOwner   = 111
	directStrange = 222
)

// directServer answers one getUpdates batch per entry of batches, then empty
// ones, plus getFile and the file download. before runs ahead of each poll.
type directServer struct {
	batches [][]map[string]any
	before  func(poll int)

	mu      sync.Mutex
	poll    int
	allowed []string
	files   []string
}

func (s *directServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/getUpdates"):
		s.allowed = append(s.allowed, r.URL.Query().Get("allowed_updates"))
		result := []map[string]any{}
		if s.poll < len(s.batches) {
			result = s.batches[s.poll]
		}
		s.poll++
		if s.before != nil {
			s.before(s.poll)
		}
		jsonResponse(w, 200, map[string]any{"ok": true, "result": result})
	case strings.HasSuffix(r.URL.Path, "/getMe"):
		jsonResponse(w, 200, map[string]any{"ok": true, "result": map[string]any{"username": "relaybot"}})
	case strings.HasSuffix(r.URL.Path, "/getFile"):
		id := r.URL.Query().Get("file_id")
		s.files = append(s.files, id)
		if id == "gone" {
			jsonResponse(w, 400, map[string]any{"ok": false, "description": "Bad Request: wrong file id test-token"})
			return
		}
		jsonResponse(w, 200, map[string]any{"ok": true, "result": map[string]any{"file_path": "f/" + id}})
	case strings.Contains(r.URL.Path, "/file/"):
		_, _ = w.Write([]byte("content"))
	default:
		http.NotFound(w, r)
	}
}

func directHome(t *testing.T, ownerID string) string {
	t.Helper()
	t.Setenv("AGENT_TEAMS_TELEGRAM_OWNER_ID", "")
	t.Setenv("AGENT_TEAMS_TELEGRAM_DIRECT_TOPICS", "")
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "telegram"), 0o700); err != nil {
		t.Fatal(err)
	}
	if ownerID != "" {
		writeOwner(t, home, ownerID)
	}
	return home
}

func writeOwner(t *testing.T, home, id string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "telegram", "owner-id"), []byte(id+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// receive returns the first n replies.
func receive(t *testing.T, s *directServer, home string, n int) ([]transport.Reply, *bytes.Buffer) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	tg := newTestTelegram(t, srv, directChat)
	tg.home = home
	var log bytes.Buffer
	tg.logOut = &log
	var got []transport.Reply
	stop := fmt.Errorf("stop")
	_ = tg.Receive(func(r transport.Reply) error {
		got = append(got, r)
		if len(got) == n {
			return stop
		}
		return nil
	})
	return got, &log
}

func topicUpdate(id int, sender int, fields map[string]any) map[string]any {
	msg := map[string]any{
		"message_id": id, "message_thread_id": 7, "is_topic_message": true, "date": 1000 + id,
		"chat": map[string]any{"id": -100500, "type": "supergroup"},
		"from": map[string]any{"id": sender, "username": "bob"},
	}
	for k, v := range fields {
		msg[k] = v
	}
	return map[string]any{"update_id": id, "message": msg}
}

func editUpdate(id int, sender int, fields map[string]any) map[string]any {
	u := topicUpdate(id, sender, fields)
	u["message"].(map[string]any)["edit_date"] = 2000 + id
	return map[string]any{"update_id": id, "edited_message": u["message"]}
}

// marker is a plain text that ends a batch, so a test can see that everything
// before it was dropped.
func marker(id int) map[string]any {
	return topicUpdate(id, directOwner, map[string]any{"text": "marker"})
}

func TestDirectKinds(t *testing.T) {
	media := func(extra map[string]any) map[string]any {
		m := map[string]any{"file_id": "F", "file_size": 2048}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	tests := []struct {
		name       string
		fields     map[string]any
		what       string
		text       string
		other      []string
		file       string // base name of the saved file
		onlyDirect bool
	}{
		{name: "text", fields: map[string]any{"text": "yes"}, text: "yes"},
		{name: "link", fields: map[string]any{"text": "see", "entities": []any{map[string]any{"type": "text_link", "url": "https://example.com"}}}, text: "see", other: []string{"link: https://example.com"}},
		{name: "photo", fields: map[string]any{"caption": "here", "photo": []any{media(map[string]any{"width": 1280, "height": 960})}}, what: "a photo (1280x960)", text: "here", file: "photo.jpg"},
		{name: "document", fields: map[string]any{"document": media(map[string]any{"file_name": "a.csv", "mime_type": "text/csv"})}, what: "a file (2 KB)", other: []string{"file name: a.csv", "type: text/csv"}, file: "a.csv"},
		{name: "gif", fields: map[string]any{"animation": media(nil), "document": media(nil)}, what: "a GIF (2 KB)", file: "animation.mp4", onlyDirect: true},
		{name: "video", fields: map[string]any{"video": media(map[string]any{"duration": 3})}, what: "a video (3 s, 2 KB)", file: "video.mp4", onlyDirect: true},
		{name: "round video", fields: map[string]any{"video_note": media(nil)}, what: "a round video (2 KB)", file: "video_note.mp4", onlyDirect: true},
		{name: "voice", fields: map[string]any{"voice": media(map[string]any{"duration": 5})}, what: "a voice message (5 s, 2 KB)", file: "voice.ogg", onlyDirect: true},
		{name: "audio", fields: map[string]any{"audio": media(map[string]any{"title": "T", "performer": "P"})}, what: "an audio file (2 KB)", other: []string{"title: T", "performer: P"}, file: "audio.mp3", onlyDirect: true},
		{name: "sticker", fields: map[string]any{"sticker": media(map[string]any{"emoji": "x"})}, what: "a sticker (2 KB)", other: []string{"emoji: x"}, file: "sticker.webp", onlyDirect: true},
		{name: "place", fields: map[string]any{"location": map[string]any{"latitude": 1.5, "longitude": 2}, "venue": map[string]any{"title": "Cafe", "address": "1 St", "location": map[string]any{"latitude": 1.5, "longitude": 2}}}, what: "a place", other: []string{"name: Cafe", "address: 1 St", "position: 1.5, 2"}, onlyDirect: true},
		{name: "location", fields: map[string]any{"location": map[string]any{"latitude": 51.5, "longitude": -0.1}}, what: "a location", other: []string{"position: 51.5, -0.1"}, onlyDirect: true},
		{name: "contact", fields: map[string]any{"contact": map[string]any{"first_name": "A", "phone_number": "5"}}, what: "a contact", other: []string{"first name: A", "phone: 5"}, onlyDirect: true},
		{name: "poll", fields: map[string]any{"poll": map[string]any{"question": "Q", "options": []any{map[string]any{"text": "o1"}}}}, what: "a poll", other: []string{"question: Q", "option: o1"}, onlyDirect: true},
		{name: "dice", fields: map[string]any{"dice": map[string]any{"emoji": "d", "value": 4}}, what: "a dice roll", other: []string{"emoji: d", "value: 4"}, onlyDirect: true},
		{name: "unknown", fields: map[string]any{"story": map[string]any{}, "media_group_id": "g"}, what: "a kind of message the relay cannot read (story), one of several sent together", onlyDirect: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := directHome(t, "111")
			s := &directServer{batches: [][]map[string]any{{topicUpdate(1, directOwner, tc.fields), marker(2)}}}
			got, _ := receive(t, s, home, 1)
			r := got[0]
			if r.Owner == nil || r.NotOwner != "" {
				t.Fatalf("owner = %+v, not owner = %q", r.Owner, r.NotOwner)
			}
			o := r.Owner
			if o.What != tc.what || o.Text != tc.text || !slices.Equal(o.Other, tc.other) || r.OnlyDirect != tc.onlyDirect {
				t.Errorf("what %q text %q other %q onlyDirect %v", o.What, o.Text, o.Other, r.OnlyDirect)
			}
			if o.Chat != directChat || o.MessageID != 1 || o.UpdateID != 1 || o.Sender != directOwner ||
				!o.SentAt.Equal(time.Unix(1001, 0)) || !o.VersionAt.Equal(o.SentAt) || o.FileError != "" {
				t.Errorf("ids or times: %+v", o)
			}
			if (tc.file == "") != (o.FilePath == "") || (tc.file != "" && filepath.Base(o.FilePath) != tc.file) {
				t.Errorf("file path %q, want %q", o.FilePath, tc.file)
			}
			wantDownloads := 0
			if tc.file != "" {
				wantDownloads = 1
			}
			if len(s.files) != wantDownloads {
				t.Errorf("downloads: %v", s.files)
			}

			// The same message from a stranger.
			s = &directServer{batches: [][]map[string]any{{topicUpdate(1, directStrange, tc.fields), marker(2)}}}
			got, _ = receive(t, s, home, 1)
			if tc.onlyDirect {
				if got[0].Text != "marker" {
					t.Errorf("a stranger's content-less message was not dropped: %+v", got[0])
				}
			} else if got[0].Owner != nil || got[0].NotOwner != "@bob (id 222)" || got[0].OnlyDirect {
				t.Errorf("stranger: %+v", got[0])
			}
		})
	}
}

func TestDirectForwardReplyAndSenderChat(t *testing.T) {
	home := directHome(t, "111")
	s := &directServer{batches: [][]map[string]any{{
		topicUpdate(1, directOwner, map[string]any{"text": "own| yes", "forward_origin": map[string]any{}}),
		topicUpdate(2, directOwner, map[string]any{"text": "no", "reply_to_message": map[string]any{"message_id": 5, "text": strings.Repeat("a", 400)}}),
		topicUpdate(3, directOwner, map[string]any{"text": "root", "reply_to_message": map[string]any{"message_id": 7, "forum_topic_created": map[string]any{}}}),
		topicUpdate(4, directOwner, map[string]any{"text": "as the group", "sender_chat": map[string]any{"id": -100500}}),
		topicUpdate(5, directOwner, map[string]any{"forum_topic_edited": map[string]any{}}),
		marker(6),
	}}}
	got, _ := receive(t, s, home, 5)
	if o := got[0].Owner; !o.Forwarded || o.Text != "" || !slices.Equal(o.Other, []string{"own| yes"}) {
		t.Errorf("forward: %+v", o)
	}
	if o := got[1].Owner; o.ReplyTo == nil || len(*o.ReplyTo) != 300 {
		t.Errorf("reply: %+v", o)
	}
	if got[2].Owner.ReplyTo != nil {
		t.Errorf("a reply to the topic's first message counted: %q", *got[2].Owner.ReplyTo)
	}
	if got[3].Owner != nil || got[3].NotOwner == "" {
		t.Errorf("sender_chat: %+v", got[3])
	}
	if got[4].Text != "marker" {
		t.Errorf("service message was delivered: %+v", got[4])
	}
}

func TestDirectEdits(t *testing.T) {
	home := directHome(t, "111")
	s := &directServer{batches: [][]map[string]any{{
		editUpdate(1, directStrange, map[string]any{"text": "theirs"}),
		editUpdate(2, directOwner, map[string]any{"location": map[string]any{"latitude": 1, "longitude": 2}}),
		editUpdate(3, directOwner, map[string]any{"text": "new words"}),
	}}}
	got, _ := receive(t, s, home, 1)
	r := got[0]
	if r.Owner.FileKey != "" {
		t.Errorf("a text edit has file key %q", r.Owner.FileKey)
	}
	if r.Text != "new words" || !r.OnlyDirect || r.Owner == nil || !r.Owner.Edited ||
		r.Owner.What != "an edit of an earlier message; this is the whole new version" ||
		!r.Owner.SentAt.Equal(time.Unix(1003, 0)) || !r.Owner.VersionAt.Equal(time.Unix(2003, 0)) {
		t.Errorf("edit: %+v %+v", r, r.Owner)
	}
	if s.allowed[0] != `["message","edited_message"]` {
		t.Errorf("allowed_updates = %s", s.allowed[0])
	}
}

// An edit that only swaps the file differs in FileKey, which is Telegram's
// unique id and not the file id, which may change between updates.
func TestDirectFileKey(t *testing.T) {
	home := directHome(t, "111")
	photo := func(id, unique string) map[string]any {
		return map[string]any{"photo": []any{map[string]any{"file_id": id, "file_unique_id": unique, "width": 10, "height": 10}}}
	}
	s := &directServer{batches: [][]map[string]any{{
		topicUpdate(1, directOwner, photo("a", "u1")),
		editUpdate(2, directOwner, photo("b", "u1")),
		editUpdate(3, directOwner, photo("c", "u2")),
		topicUpdate(4, directOwner, map[string]any{"voice": map[string]any{"file_id": "v"}}),
	}}}
	got, _ := receive(t, s, home, 4)
	for i, want := range []string{"u1", "u1", "u2", "v"} {
		if key := got[i].Owner.FileKey; key != want {
			t.Errorf("reply %d: file key %q, want %q", i, key, want)
		}
	}
}

// Each version of the owner's message keeps its own file; anyone else's, and
// every message while direct is off, keeps the folder it had.
func TestDirectFileFolders(t *testing.T) {
	photo := map[string]any{"photo": []any{map[string]any{"file_id": "p", "width": 10, "height": 10}}}
	edit := editUpdate(2, directOwner, photo)
	edit["edited_message"].(map[string]any)["message_id"] = 1
	s := &directServer{batches: [][]map[string]any{{
		topicUpdate(1, directOwner, photo), edit, topicUpdate(3, directStrange, photo),
	}}}
	got, _ := receive(t, s, directHome(t, "111"), 3)
	folder := func(path string) string { return filepath.Base(filepath.Dir(path)) }
	for i, want := range []string{directChat + "-1-1", directChat + "-1-2"} {
		path := got[i].Owner.FilePath
		if folder(path) != want || !strings.HasSuffix(got[i].Text, "\t"+path) {
			t.Errorf("version %d: path %q, text %q", i, path, got[i].Text)
		}
	}
	if !strings.HasSuffix(got[2].Text, "/"+directChat+"-3/photo.jpg") {
		t.Errorf("stranger's text = %q", got[2].Text)
	}

	s = &directServer{batches: [][]map[string]any{{topicUpdate(1, directOwner, photo)}}}
	got, _ = receive(t, s, directHome(t, ""), 1)
	if !strings.HasSuffix(got[0].Text, "/"+directChat+"-1/photo.jpg") {
		t.Errorf("direct off: text = %q", got[0].Text)
	}
}

func TestDirectOffIsAsBefore(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T) string{
		"no owner id": func(t *testing.T) string { return directHome(t, "") },
		"setting off": func(t *testing.T) string {
			home := directHome(t, "111")
			t.Setenv("AGENT_TEAMS_TELEGRAM_DIRECT_TOPICS", "off")
			return home
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := &directServer{batches: [][]map[string]any{{
				topicUpdate(1, directOwner, map[string]any{"voice": map[string]any{"file_id": "F"}}),
				editUpdate(2, directOwner, map[string]any{"text": "edit"}),
				topicUpdate(3, directOwner, map[string]any{"text": "hello"}),
			}}}
			got, _ := receive(t, s, setup(t), 1)
			want := transport.Reply{Text: "hello", ThreadRef: "7", MessageRef: directChat + ":3"}
			if fmt.Sprintf("%#v", got[0]) != fmt.Sprintf("%#v", want) {
				t.Errorf("reply = %#v", got[0])
			}
			if s.allowed[0] != `["message"]` || len(s.files) != 0 {
				t.Errorf("allowed %v files %v", s.allowed, s.files)
			}
		})
	}
}

func TestDirectConfigChangesBetweenPolls(t *testing.T) {
	home := directHome(t, "")
	s := &directServer{batches: [][]map[string]any{
		{marker(1)},
		{marker(2)},
		{marker(3)},
		{marker(4)},
	}}
	// The owner id is written during the first poll and removed during the
	// third; each takes effect on the next.
	s.before = func(poll int) {
		switch poll {
		case 1:
			writeOwner(t, home, "111")
		case 3:
			_ = os.Remove(filepath.Join(home, "telegram", "owner-id"))
		}
	}
	got, log := receive(t, s, home, 4)
	for i, want := range []bool{false, true, true, false} {
		if (got[i].Owner != nil) != want {
			t.Errorf("reply %d: owner set = %v, want %v", i, got[i].Owner != nil, want)
		}
	}
	if n := strings.Count(log.String(), "direct topics: no owner id"); n != 2 {
		t.Errorf("no-owner line logged %d times:\n%s", n, log.String())
	}
	if n := strings.Count(log.String(), "direct topics: on, owner id 111"); n != 1 {
		t.Errorf("on line logged %d times:\n%s", n, log.String())
	}
}

func TestDirectFileErrors(t *testing.T) {
	home := directHome(t, "111")
	s := &directServer{batches: [][]map[string]any{{
		topicUpdate(1, directOwner, map[string]any{"voice": map[string]any{"file_id": "gone"}}),
		topicUpdate(2, directOwner, map[string]any{"video": map[string]any{"file_id": "F", "file_size": 21 << 20}}),
		topicUpdate(3, directOwner, map[string]any{"document": map[string]any{"file_id": "F", "file_size": 21 << 20}}),
	}}}
	got, log := receive(t, s, home, 3)
	if e := got[0].Owner.FileError; e == "" || strings.Contains(e, "test-token") {
		t.Errorf("FileError = %q", e)
	}
	if strings.Contains(log.String(), "test-token") {
		t.Errorf("token in the log:\n%s", log.String())
	}
	if got[1].Owner.FileError != ownermsg.FileTooBig || got[2].Owner.FileError != ownermsg.FileTooBig {
		t.Errorf("too big: %q, %q", got[1].Owner.FileError, got[2].Owner.FileError)
	}
	if !strings.Contains(got[2].Text, "[attachment unavailable: file too large (") {
		t.Errorf("text = %q", got[2].Text)
	}
}

func TestAPIBase(t *testing.T) {
	for override, want := range map[string]string{
		"":                                "https://api.telegram.org",
		"http://127.0.0.1:8081":           "http://127.0.0.1:8081",
		"http://localhost:9/":             "http://localhost:9",
		"https://127.0.0.1:8081":          "",
		"http://127.0.0.1":                "",
		"http://example.com:80":           "",
		"http://127.0.0.1:80@example.com": "",
		"http://localhost.example.com:80": "",
		"http://127.0.0.1:80/x":           "",
	} {
		pinTelegramEnv(t, "tok", directChat, "")
		t.Setenv("AGENT_TEAMS_TELEGRAM_API_BASE", override)
		tg, err := New(t.TempDir(), nil)
		switch {
		case want == "" && err == nil:
			t.Errorf("%q was accepted", override)
		case want != "" && (err != nil || tg.baseURL != want):
			t.Errorf("%q: %v", override, err)
		}
	}
}

func TestOwnerEditJSONNull(t *testing.T) {
	var m message
	if err := json.Unmarshal([]byte(`{"message_id":1,"sender_chat":null,"from":{"id":111}}`), &m); err != nil {
		t.Fatal(err)
	}
	if !fromOwner(&m, directOwner) || isLocation(&m) {
		t.Error("an explicit null counted as present")
	}
}
