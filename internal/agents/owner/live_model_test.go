package owner

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/board"
)

// TestLiveOwnerOnItsModel (FEN-485) runs a real owner agent through the real
// Magpie on the model the choice gives it (FENNEC_LIVE_OWNER_MODEL pins
// one) and checks what the switch from Opus could break: the tools (post,
// thread, knowledge, watcher, agenda), a quote reply and an image.
// FENNEC_LIVE_OWNER=1; a few minutes, real tokens. Calls go through a
// recording proxy to Magpie, so the test sees which tools the model called.
func TestLiveOwnerOnItsModel(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_OWNER") == "" {
		t.Skip("set FENNEC_LIVE_OWNER=1 to run against the real Magpie")
	}
	s, p := setup(t)
	s.Now = nil
	var mu sync.Mutex
	var models []string
	tools := map[string]int{}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, "http://"+magpieAddr+r.URL.Path, bytes.NewReader(body))
		req.Header = r.Header.Clone()
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		out, _ := io.ReadAll(resp.Body)
		if r.URL.Path == "/v1/chat/completions" {
			var q struct{ Model string }
			json.Unmarshal(body, &q)
			var a chatReply
			json.Unmarshal(out, &a)
			mu.Lock()
			models = append(models, q.Model)
			for _, c := range a.Choices {
				for _, tc := range c.Message.ToolCalls {
					tools[tc.Function.Name]++
				}
			}
			mu.Unlock()
		}
		w.WriteHeader(resp.StatusCode)
		w.Write(out)
	}))
	defer proxy.Close()
	addr := proxy.Listener.Addr().String()
	m := NewMagpie()
	if pin := os.Getenv("FENNEC_LIVE_OWNER_MODEL"); pin != "" {
		m.models, m.model = []string{pin}, pin
	}
	m.client = magpieClient(func(ctx context.Context, network, a string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, Runner{Store: s, Magpie: m, Agenda: AgendaConfig{Off: true}})

	last := func() board.MainMessage {
		c, _ := s.Main(p.ID)
		return c.Messages[len(c.Messages)-1]
	}
	ask := func(name string, post func() (board.MainMessage, error), used ...string) board.MainMessage {
		t.Helper()
		mu.Lock()
		before := map[string]int{}
		for k, v := range tools {
			before[k] = v
		}
		mu.Unlock()
		runs := len(readUsage(t, s, p.ID))
		began := time.Now()
		posted, err := post()
		if err != nil {
			t.Fatal(err)
		}
		// The run has ended (it logged its usage), not just posted.
		waitFor(t, 4*time.Minute, func() bool {
			c, _ := s.Main(p.ID)
			return len(c.MainPending()) == 0 && len(readUsage(t, s, p.ID)) > runs
		})
		reply := last()
		c, _ := s.Main(p.ID)
		var posts []string
		for _, m := range c.Messages {
			if m.Agent && m.ID > posted.ID {
				posts = append(posts, m.Body)
			}
		}
		if len(posts) > 1 {
			t.Logf("%s: %d posts: %q", name, len(posts), posts)
		}
		mu.Lock()
		var called []string
		for k, v := range tools {
			if v > before[k] {
				called = append(called, k)
			}
		}
		mu.Unlock()
		t.Logf("%s (%.1fs, model %s, tools %v): %s", name, time.Since(began).Seconds(), reply.Model, called, reply.Body)
		for _, u := range used {
			mu.Lock()
			n := tools[u] - before[u]
			mu.Unlock()
			if n == 0 {
				t.Errorf("%s: the agent never called %s (called %v)", name, u, called)
			}
		}
		// Posts carry their model; a trigger notice or an agenda card is the
		// tool's own message, without one.
		if reply.Model != m.Current() && (reply.Model != "" || slices.Contains(used, "post")) {
			t.Errorf("%s: reply on %q, current %q", name, reply.Model, m.Current())
		}
		return reply
	}
	say := func(text string) func() (board.MainMessage, error) {
		return func() (board.MainMessage, error) { return s.PostMain(p.ID, "shiqimei", text, false) }
	}

	hello := ask("model", say("Which model are you running on? Answer with the model id only."), "post")
	if _, id, _ := strings.Cut(m.Current(), "/"); !strings.Contains(hello.Body, id) {
		t.Errorf("it doesn't know its model: %q (on %s)", hello.Body, m.Current())
	}
	ask("thread", say("File a thread: the sidebar jumps to the top when a new thread arrives; it should keep its scroll position."), "thread", "post")
	if list, _ := s.Requests(p.ID); len(list) == 0 {
		t.Error("no thread filed")
	}
	ask("knowledge", say("Remember this lasting preference of mine: replies in the channel stay under five lines. Record it in TASTE.md."), "knowledge")
	if _, doc, err := s.KnowledgeDoc(p.ID, "TASTE.md"); err != nil || !strings.Contains(strings.ToLower(doc), "five lines") && !strings.Contains(doc, "5") {
		t.Errorf("TASTE.md: %v\n%s", err, doc)
	}
	ask("watcher", say("Set up a trigger that checks every 10 minutes whether the file /tmp/fen485-live-flag exists and wakes you when it does. The command can be a one-line bash check."), "watcher")
	ask("agenda", say("Post this week's agenda card: done: the sidebar thread was filed; plan: fix the sidebar scroll, then review open threads."), "agenda")

	// A quote reply: "this" is the quoted message.
	quoted, _ := s.PostMain(p.ID, "owner", "The Lantern build failed on the signing step; the rest passed.", true)
	q := ask("quote", func() (board.MainMessage, error) {
		return s.PostMainQuoting(p.ID, "shiqimei", "Which step failed in this? One word.", false, nil, quoted.ID)
	}, "post")
	if !strings.Contains(strings.ToLower(q.Body), "sign") {
		t.Errorf("quote reply missed the quoted message: %q", q.Body)
	}

	// An image: a red square.
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for x := 0; x < 64; x++ {
		for y := 0; y < 64; y++ {
			img.Set(x, y, color.NRGBA{220, 20, 20, 255})
		}
	}
	var data bytes.Buffer
	png.Encode(&data, img)
	shot, err := s.SaveAttachment(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	pic := ask("image", func() (board.MainMessage, error) {
		return s.PostMainWith(p.ID, "shiqimei", "What color is this image? One word.", false, []board.Attachment{{ID: shot.ID}})
	}, "post")
	if !strings.Contains(strings.ToLower(pic.Body), "red") && !strings.Contains(pic.Body, "\u7ea2") { // "\u7ea2" is Chinese for red
		t.Errorf("image not seen: %q", pic.Body)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, model := range models {
		if model != m.Current() {
			t.Errorf("a call went to %s, not %s", model, m.Current())
		}
	}
	t.Logf("%d calls on %s; tools %v", len(models), m.Current(), tools)
	recs := readUsage(t, s, p.ID)
	var u Calls
	for _, r := range recs {
		u = u.Plus(r.Calls)
	}
	t.Logf("usage: %d runs, %+v", len(recs), u)
}
