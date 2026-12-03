package board

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"
)

// FEN-324: the cloud's share of sending a message in a project's channel —
// the POST through the board API, and how soon a client parked on
// /main/wait sees it. Run against a copy of a real board with
// FENNEC_SEND_BOARD=<home holding .fen/board> and FENNEC_SEND_PROJECT=<id>
// (`go test ./internal/board -run MainSendLatency -v`); the default is a
// scratch board with a full channel (MainKeep messages).
func TestMainSendLatency(t *testing.T) {
	s, project := sendStore(t)
	h := s.Handler()
	serve := func(method, path, body string) (*httptest.ResponseRecorder, time.Duration) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = "board.fennec"
		w := httptest.NewRecorder()
		start := time.Now()
		h.ServeHTTP(w, r)
		return w, time.Since(start)
	}
	var posts, wakes []time.Duration
	var size int
	for i := 0; i < 10; i++ {
		c, err := s.Main(project)
		if err != nil {
			t.Fatal(err)
		}
		woke := make(chan time.Time, 1)
		go func() {
			w, _ := serve("GET", "/v1/projects/"+project+"/main/wait/"+c.Stamp(), "")
			size = w.Body.Len()
			woke <- time.Now()
		}()
		time.Sleep(20 * time.Millisecond) // let the wait park
		signal := changedSignal()
		w, took := serve("POST", "/v1/projects/"+project+"/main/messages", `{"author":"bench","body":"FEN-324 send probe"}`)
		posted := time.Now()
		if w.Code != http.StatusOK {
			t.Fatalf("post: %d %s", w.Code, w.Body)
		}
		select {
		case <-signal:
		default:
			t.Fatal("POST returned without notifying waiters")
		}
		var m MainMessage
		if json.Unmarshal(w.Body.Bytes(), &m) != nil || m.ID != c.Next || m.Body != "FEN-324 send probe" {
			t.Fatalf("post answered %s, want message %d", w.Body, c.Next)
		}
		select {
		case at := <-woke:
			posts = append(posts, took)
			wakes = append(wakes, max(0, at.Sub(posted)))
		case <-time.After(5 * time.Second):
			t.Fatal("the parked wait never woke")
		}
	}
	p50 := func(d []time.Duration) time.Duration {
		sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
		return d[len(d)/2]
	}
	t.Logf("POST p50 %v max %v; wait response finished %v after the POST answered (p50); wait answer %d bytes",
		p50(posts), posts[len(posts)-1], p50(wakes), size)
	// The POST answers before any owner agent work; a generous bound, so
	// a slow CI disk doesn't flake.
	if p50(posts) > 500*time.Millisecond {
		t.Fatalf("POST p50 %v", p50(posts))
	}
	// Same process: the post's notify wakes the wait, no 250 ms poll.
	if p50(wakes) > 200*time.Millisecond {
		t.Fatalf("wait response finished %v after the post (p50)", p50(wakes))
	}
}

func sendStore(t *testing.T) (Store, string) {
	t.Helper()
	if home := os.Getenv("FENNEC_SEND_BOARD"); home != "" {
		return Store{Home: home}, os.Getenv("FENNEC_SEND_PROJECT")
	}
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Send bench"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("A message in the channel, about as long as the real ones. ", 10)
	for i := 0; i < MainKeep; i++ {
		if _, err := s.PostMain(p.ID, "p", body, i%2 == 1); err != nil {
			t.Fatal(err)
		}
	}
	return s, p.ID
}
