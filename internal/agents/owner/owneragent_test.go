package owner

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func setup(t *testing.T) (board.Store, board.Project) {
	t.Helper()
	s := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(board.Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

func TestThreadTool(t *testing.T) {
	s, p := setup(t)
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	out, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Dark mode","body":"Add a dark mode toggle."}`))
	var n int
	if err != nil || !strings.HasPrefix(out, "Filed NR-") {
		t.Fatalf("create = %q, %v", out, err)
	}
	fmt.Sscanf(out, "Filed NR-%d", &n)
	ref := fmt.Sprintf("NR-%d", n)
	r, err := s.Request(p.ID, n)
	if err != nil || r.Author != "jordanlee" || r.Title != "Dark mode" || r.Status != board.Working || !r.Starting() {
		t.Fatalf("filed %+v, %v", r, err)
	}
	// FEN-298: another project's threads belong to its own owner agent.
	other, _ := s.CreateProject(board.Project{Name: "Blog", Key: "BL", Color: "#6b7cff"})
	theirs, _ := s.CreateRequest(other.ID, "jordanlee", "Post", "Write it.")
	if _, err := tools.Call("thread", json.RawMessage(fmt.Sprintf(`{"action":"follow_up","ref":"BL-%d","text":"x"}`, theirs.Number))); err == nil || !strings.Contains(err.Error(), "own owner agent") {
		t.Fatalf("follow-up in another project: %v", err)
	}
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"create","project":"bl","title":"x","body":"y"}`)); err == nil {
		t.Fatal("a project argument was accepted")
	}
	if out, err = tools.Call("thread", json.RawMessage(`{"action":"follow_up","ref":"`+ref+`","text":"Use the system setting too."}`)); err != nil {
		t.Fatalf("follow_up = %q, %v", out, err)
	}
	r, _ = s.Request(p.ID, n)
	if last := r.Messages[len(r.Messages)-1]; last.Body != "Use the system setting too." || last.Author != "jordanlee" {
		t.Fatalf("follow-up message %+v", last)
	}
	// FEN-615: a running thread is never refused. reopen leaves it open,
	// stop stops its session (needs-you, not failed), retry stops and
	// starts it again, done stops it and marks it done.
	call := func(status string) string {
		t.Helper()
		out, err := tools.Call("thread", json.RawMessage(`{"action":"status","ref":"`+ref+`","status":"`+status+`"}`))
		if err != nil {
			t.Fatalf("%s on working: %v", status, err)
		}
		return out
	}
	if out = call("reopen"); !strings.Contains(out, "already open (working)") {
		t.Fatalf("reopen on working = %q", out)
	}
	if out = call("stop"); !strings.Contains(out, "being stopped") {
		t.Fatalf("stop = %q", out)
	}
	if r, _ = s.Request(p.ID, n); r.Status != board.NeedsYou || r.Failure != board.StoppedNote || r.Stop == nil {
		t.Fatalf("after stop %s %q %+v", r.Status, r.Failure, r.Stop)
	}
	if _, err = tools.Call("thread", json.RawMessage(`{"action":"status","ref":"`+ref+`","status":"stop"}`)); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("stop twice: %v", err)
	}
	if out = call("retry"); !strings.Contains(out, "is now working") {
		t.Fatalf("retry on stopped = %q", out)
	}
	if out = call("retry"); !strings.Contains(out, "new run starts") {
		t.Fatalf("retry on working = %q", out)
	}
	// The scheduler ends the session, then the new run starts.
	if r, _ = s.Request(p.ID, n); r.Status != board.NeedsYou || r.Stop == nil || r.Stop.Then != board.StopRetry {
		t.Fatalf("retry while running: %s %+v", r.Status, r.Stop)
	}
	if r, _ = s.Stopped(p.ID, n, r.Stop.Session); r.Status != board.Working || r.Stop != nil {
		t.Fatalf("after the stop: %s %+v", r.Status, r.Stop)
	}
	if out = call("done"); !strings.Contains(out, "is now done; its session is being stopped") {
		t.Fatalf("done on working = %q", out)
	}
	if r, _ = s.Request(p.ID, n); r.Status != board.Resolved || r.Failure != "" || r.Stop == nil || r.Stop.Then != board.StopDone {
		t.Fatalf("after done %s %q %+v", r.Status, r.Failure, r.Stop)
	}
	if out = call("done"); !strings.Contains(out, "is already done.") {
		t.Fatalf("done twice = %q", out)
	}
	if _, err = tools.Call("post", json.RawMessage(`{"text":"Filed NR-1."}`)); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Main(p.ID)
	if len(c.Messages) != 1 || !c.Messages[0].Agent || c.Messages[0].Body != "Filed NR-1." {
		t.Fatalf("channel %+v", c.Messages)
	}
}

func TestPostNotifyParameter(t *testing.T) {
	s, p := setup(t)
	tools := Tools{Store: s, Author: "jordanlee", Project: p.ID}
	if _, err := tools.Call("post", json.RawMessage(`{"text":"Routine update."}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.Call("post", json.RawMessage(`{"text":"Silent explicit.","notify":false}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := tools.Call("post", json.RawMessage(`{"text":"Ready for review.","notify":true}`)); err != nil {
		t.Fatal(err)
	}
	c, err := s.Main(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Messages) != 3 {
		t.Fatalf("got %d messages, want 3", len(c.Messages))
	}
	if c.Messages[0].Notify || c.Messages[1].Notify || !c.Messages[2].Notify {
		t.Fatalf("notify flags = [%v, %v, %v], want [false, false, true]",
			c.Messages[0].Notify, c.Messages[1].Notify, c.Messages[2].Notify)
	}
	if h := c.Head(); h.Notify != c.Messages[2].ID {
		t.Fatalf("head.Notify = %d, want %d", h.Notify, c.Messages[2].ID)
	}
	if !strings.Contains(systemPrompt, "notify=true") || !strings.Contains(systemPrompt, "notify=false") {
		t.Fatal("systemPrompt missing notify decision rules")
	}
}

// TestLiveOwnerAgent runs a real owner agent, through Magpie, against a scratch
// board: FENNEC_LIVE_OWNER=1 (real Magpie).
func TestLiveOwnerAgent(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_OWNER") == "" {
		t.Skip("set FENNEC_LIVE_OWNER=1 to run against the real Magpie")
	}
	s, p := setup(t)
	r := Runner{Store: s, Agenda: AgendaConfig{Off: true}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start, _ := s.Requests(p.ID)
	before := len(start)
	runOwner(t, ctx, r)
	s.PostMain(p.ID, "jordanlee", "File a thread to add a dark mode toggle to the settings screen. Before you file it, think carefully about the exact acceptance criteria.", false)
	// Interrupt it as soon as it is working.
	waitFor(t, 60*time.Second, func() bool { c, _ := s.Main(p.ID); return c.Working })
	time.Sleep(1500 * time.Millisecond)
	s.PostMain(p.ID, "jordanlee", "Also file a second, separate thread: the app icon looks blurry on iPad.", false)
	waitFor(t, 4*time.Minute, func() bool {
		c, _ := s.Main(p.ID)
		list, _ := s.Requests(p.ID)
		return !c.Working && len(c.MainPending()) == 0 && len(list) >= before+2
	})
	c, _ := s.Main(p.ID)
	for _, m := range c.Messages {
		t.Logf("%d %s agent=%v: %s", m.ID, m.Author, m.Agent, m.Body)
	}
	list, _ := s.Requests(p.ID)
	for _, q := range list {
		t.Logf("NR-%d [%s] %s by %s", q.Number, q.Status, q.Title, q.Author)
	}
	replies := 0
	for _, m := range c.Messages {
		if m.Agent {
			replies++
		}
	}
	if replies < 1 || len(list) != before+2 {
		t.Fatalf("replies %d, threads %d", replies, len(list))
	}
}

// TestLiveOwnerHistory checks a real owner agent finds, in the daily
// history files provisioned from the records (FEN-310), a message older than its prompt's recent part:
// FENNEC_LIVE_OWNER=1 (real Magpie).
func TestLiveOwnerHistory(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_OWNER") == "" {
		t.Skip("set FENNEC_LIVE_OWNER=1 to run against the real Magpie")
	}
	s, p := setup(t)
	day := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { day = day.Add(time.Minute); return day }
	s.PostMain(p.ID, "jordanlee", "For the record: the codename of the iPad redesign is Marmalade Heron.", false)
	s.PostMain(p.ID, "owner", "Noted.", true)
	for i := 0; i < 2*recentMessages; i++ {
		s.PostMain(p.ID, "jordanlee", fmt.Sprintf("unrelated note %d", i), i%2 == 1)
	}
	s.TakeMain(p.ID)
	s.SetMainWorking(p.ID, false)
	s.Now = nil
	r := Runner{Store: s, Agenda: AgendaConfig{Off: true}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runOwner(t, ctx, r)
	asked, _ := s.PostMain(p.ID, "jordanlee", "What codename did I give the iPad redesign at the start of November? Just the name.", false)
	today := board.MainHistoryFile(asked.At.Format("2006-01-02"))
	waitFor(t, 4*time.Minute, func() bool {
		c, _ := s.Main(p.ID)
		return !c.Working && len(c.MainPending()) == 0 && c.Messages[len(c.Messages)-1].Agent
	})
	c, _ := s.Main(p.ID)
	answer := c.Messages[len(c.Messages)-1].Body
	t.Logf("answer: %s", answer)
	if !strings.Contains(answer, "Marmalade Heron") {
		t.Fatalf("the agent did not find it: %q", answer)
	}
	// The agent's files were rendered from the records when it started;
	// the records also have its reply.
	data, err := os.ReadFile(s.MainWorkDir(p.ID) + "/" + today)
	if err != nil || !strings.Contains(string(data), "What codename did I give") {
		t.Fatalf("today's file %s: %q, %v", today, data, err)
	}
	if day, _ := s.MainHistory(p.ID, today); len(day) < 2 || !day[len(day)-1].Agent {
		t.Fatalf("today's record: %+v", day)
	}
	entries, _ := os.ReadDir(s.MainWorkDir(p.ID))
	for _, e := range entries {
		t.Logf("history: %s", e.Name())
	}
}

func waitFor(t *testing.T, d time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// runOwner runs r until ctx ends, and the test's cleanup waits for it to
// stop, so the scratch board isn't removed while it still writes there.
func runOwner(t *testing.T, ctx context.Context, r Runner) {
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx) }()
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("the runner did not stop")
		}
	})
}
