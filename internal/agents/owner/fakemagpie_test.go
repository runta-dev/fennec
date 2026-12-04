package owner

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/board"
)

// fakeMagpie stands in for the Magpie gateway. The owner agent's client
// keeps its real endpoint (MagpieURL) and checks; only its dialer is pointed
// at this server.
type fakeMagpie struct {
	srv *httptest.Server
	// answer makes each chat reply; nil answers "ok" after delay.
	answer func(r *http.Request, req fakeRequest) map[string]any
	delay  time.Duration
	// noLabel answers /models without Magpie's labels.
	noLabel bool
	// listed are the models /models names; nil is ClaudeModel alone.
	listed []string
	// listing, when set, replaces listed while the server runs.
	listing atomic.Pointer[[]string]
	// modelsDelay holds /models back, like a slow start-up check.
	modelsDelay time.Duration

	mu       sync.Mutex
	requests []fakeRequest
	models   atomic.Int32
}

type fakeRequest struct {
	Model    string           `json:"model"`
	Messages []map[string]any `json:"messages"`
	Tools    []map[string]any `json:"tools"`
}

// lastText is the last text of the request's last message.
func (q fakeRequest) lastText() string {
	m := q.Messages[len(q.Messages)-1]
	switch c := m["content"].(type) {
	case string:
		return c
	case []any:
		for i := len(c) - 1; i >= 0; i-- {
			if part, _ := c[i].(map[string]any); part["type"] == "text" && !strings.HasPrefix(part["text"].(string), "image ") {
				return part["text"].(string)
			}
		}
	}
	return ""
}

func newFakeMagpie(t *testing.T) *fakeMagpie {
	f := &fakeMagpie{delay: 0}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			f.models.Add(1)
			time.Sleep(f.modelsDelay)
			label := "Claude Opus 5.5 · Claude Code"
			if f.noLabel {
				label = ""
			}
			ids := f.listed
			if now := f.listing.Load(); now != nil {
				ids = *now
			}
			if ids == nil {
				ids = []string{ClaudeModel}
			}
			var data []any
			for _, id := range ids {
				data = append(data, map[string]any{"id": id, "display_name": strings.ToUpper(id), "magpie_label": label})
			}
			json.NewEncoder(w).Encode(map[string]any{"data": data})
		case "/v1/chat/completions":
			var q fakeRequest
			json.NewDecoder(r.Body).Decode(&q)
			f.mu.Lock()
			f.requests = append(f.requests, q)
			f.mu.Unlock()
			if f.answer != nil {
				json.NewEncoder(w).Encode(f.answer(r, q))
				return
			}
			select {
			case <-time.After(f.delay):
			case <-r.Context().Done():
				return
			}
			json.NewEncoder(w).Encode(textAnswer("ok"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMagpie) magpie() *Magpie {
	addr := f.srv.Listener.Addr().String()
	return &Magpie{url: MagpieURL, model: ClaudeModel, client: magpieClient(func(ctx context.Context, network, a string) (net.Conn, error) {
		if a != magpieAddr {
			return nil, ErrNotMagpie
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	})}
}

func (f *fakeMagpie) calls() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRequest(nil), f.requests...)
}

func textAnswer(text string) map[string]any {
	return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": text}}}}
}

func toolAnswer(calls ...[2]string) map[string]any {
	var list []any
	for i, c := range calls {
		list = append(list, map[string]any{"id": "call_" + string(rune('a'+i)), "type": "function", "function": map[string]any{"name": c[0], "arguments": c[1]}})
	}
	return map[string]any{"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": nil, "tool_calls": list}}}}
}

// TestMain doubles as another process posting to a channel, like the board
// API does: FAKE_POST_HOME, FAKE_POST_PROJECT, FAKE_POST_BODY.
func TestMain(m *testing.M) {
	if home := os.Getenv("FAKE_POST_HOME"); home != "" {
		s := board.Store{Home: home, Role: "cloud"}
		if _, err := s.PostMain(os.Getenv("FAKE_POST_PROJECT"), "jordanlee", os.Getenv("FAKE_POST_BODY"), false); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
