// Command faketelegram is a stand-in Bot API server for
// tests/relay-direct.test.sh. It listens on 127.0.0.1 only and prints its port
// on stdout.
//
// Beside the Bot API methods the relay calls, POST /_push queues an update (the
// server assigns update_id) and GET /_calls returns the calls received.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// shortPoll is how long an empty getUpdates is held, whatever timeout is asked.
const shortPoll = 300 * time.Millisecond

type call struct {
	Method string            `json:"method"`
	Params map[string]string `json:"params"`
}

type server struct {
	mu      sync.Mutex
	nextID  int
	updates []map[string]any // not yet confirmed
	calls   []call
}

// pending drops the updates offset confirms and returns those of the allowed
// kinds.
func (s *server) pending(offset int, allowed []string) []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.updates = slices.DeleteFunc(s.updates, func(u map[string]any) bool { return u["update_id"].(int) < offset })
	out := []map[string]any{}
	for _, u := range s.updates {
		for _, kind := range allowed {
			if u[kind] != nil {
				out = append(out, u)
				break
			}
		}
	}
	return out
}

func ok(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/_push":
		var update map[string]any
		if err := json.NewDecoder(r.Body).Decode(&update); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.nextID++
		update["update_id"] = s.nextID
		s.updates = append(s.updates, update)
		ok(w, s.nextID)
		return
	case r.URL.Path == "/_calls":
		s.mu.Lock()
		defer s.mu.Unlock()
		ok(w, s.calls)
		return
	case strings.HasPrefix(r.URL.Path, "/file/"):
		_, _ = io.WriteString(w, "fake file content\n")
		return
	}

	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if err := r.ParseMultipartForm(1 << 20); err != nil && err != http.ErrNotMultipart {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	params := map[string]string{}
	for k := range r.Form {
		params[k] = r.Form.Get(k)
	}
	if method != "getUpdates" {
		s.mu.Lock()
		s.calls = append(s.calls, call{method, params})
		s.mu.Unlock()
	}

	switch method {
	case "getMe":
		ok(w, map[string]any{"username": "fake_relay_bot"})
	case "getUpdates":
		offset, _ := strconv.Atoi(params["offset"])
		allowed := []string{"message"}
		if params["allowed_updates"] != "" {
			_ = json.Unmarshal([]byte(params["allowed_updates"]), &allowed)
		}
		out := s.pending(offset, allowed)
		if len(out) == 0 {
			time.Sleep(shortPoll)
			out = s.pending(offset, allowed)
		}
		ok(w, out)
	case "getFile":
		ok(w, map[string]any{"file_path": "files/" + params["file_id"]})
	case "createForumTopic":
		ok(w, map[string]any{"message_thread_id": 900})
	case "sendMessage", "sendPhoto", "sendDocument":
		ok(w, map[string]any{"message_id": 1})
	case "setMessageReaction", "closeForumTopic":
		ok(w, true)
	default:
		http.NotFound(w, r)
	}
}

func main() {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(listener.Addr().(*net.TCPAddr).Port)
	log.Fatal(http.Serve(listener, &server{}))
}
