package owneragent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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
	tools := Tools{Store: s, Author: "shiqimei", Project: p.ID}
	out, err := tools.Call("thread", json.RawMessage(`{"action":"create","title":"Dark mode","body":"Add a dark mode toggle."}`))
	var n int
	if err != nil || !strings.HasPrefix(out, "Filed NR-") {
		t.Fatalf("create = %q, %v", out, err)
	}
	fmt.Sscanf(out, "Filed NR-%d", &n)
	ref := fmt.Sprintf("NR-%d", n)
	r, err := s.Request(p.ID, n)
	if err != nil || r.Author != "shiqimei" || r.Title != "Dark mode" || r.Status != board.Queued {
		t.Fatalf("filed %+v, %v", r, err)
	}
	// FEN-298: another project's threads belong to its own owner agent.
	other, _ := s.CreateProject(board.Project{Name: "Blog", Key: "BL", Color: "#6b7cff"})
	theirs, _ := s.CreateRequest(other.ID, "shiqimei", "Post", "", "Write it.")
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
	if last := r.Messages[len(r.Messages)-1]; last.Body != "Use the system setting too." || last.Author != "shiqimei" {
		t.Fatalf("follow-up message %+v", last)
	}
	// A queued request can't be marked done; the error says why.
	if out, err = tools.Call("thread", json.RawMessage(`{"action":"status","ref":"`+ref+`","status":"done"}`)); err == nil || !strings.Contains(err.Error(), "queued") {
		t.Fatalf("done on queued = %q, %v", out, err)
	}
	if _, err = tools.Call("reply", json.RawMessage(`{"text":"Filed NR-1."}`)); err != nil {
		t.Fatal(err)
	}
	c, _ := s.Main(p.ID)
	if len(c.Messages) != 1 || !c.Messages[0].Agent || c.Messages[0].Body != "Filed NR-1." {
		t.Fatalf("channel %+v", c.Messages)
	}
}

func TestServeMCP(t *testing.T) {
	s, p := setup(t)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"reply","arguments":{"text":"hi"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"thread","arguments":{"action":"status","ref":"NR-9","status":"done"}}}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := (Tools{Store: s, Author: "p", Project: p.ID}).ServeMCP(strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("answers: %s", out.String())
	}
	if !strings.Contains(lines[0], `"protocolVersion":"2025-06-18"`) || !strings.Contains(lines[1], `"name":"thread"`) {
		t.Fatalf("init/list: %s", out.String())
	}
	if !strings.Contains(lines[2], `"isError":false`) || !strings.Contains(lines[3], `"isError":true`) {
		t.Fatalf("calls: %s", out.String())
	}
}

// TestLiveOwnerAgent runs a real Claude Code owner agent against a scratch
// board: FENNEC_LIVE_OWNER=<path to a built fennec-terminal>.
func TestLiveOwnerAgent(t *testing.T) {
	terminal := os.Getenv("FENNEC_LIVE_OWNER")
	if terminal == "" {
		t.Skip("set FENNEC_LIVE_OWNER to a built fennec-terminal")
	}
	s, p := setup(t)
	r := Runner{Store: s, Terminal: terminal, Command: func(ctx context.Context, home, agent string, args []string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, agent, args...)
		cmd.Env = append(os.Environ(), "IS_SANDBOX=1")
		return cmd, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start, _ := s.Requests(p.ID)
	before := len(start)
	go r.Run(ctx)
	s.PostMain(p.ID, "shiqimei", "File a thread to add a dark mode toggle to the settings screen. Before you file it, think carefully about the exact acceptance criteria.", false)
	// Interrupt it as soon as it is working.
	waitFor(t, 60*time.Second, func() bool { c, _ := s.Main(p.ID); return c.Working })
	time.Sleep(1500 * time.Millisecond)
	s.PostMain(p.ID, "shiqimei", "Also file a second, separate thread: the app icon looks blurry on iPad.", false)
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
// FENNEC_LIVE_OWNER=<path to a built fennec-terminal>.
func TestLiveOwnerHistory(t *testing.T) {
	terminal := os.Getenv("FENNEC_LIVE_OWNER")
	if terminal == "" {
		t.Skip("set FENNEC_LIVE_OWNER to a built fennec-terminal")
	}
	s, p := setup(t)
	day := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { day = day.Add(time.Minute); return day }
	s.PostMain(p.ID, "shiqimei", "For the record: the codename of the iPad redesign is Marmalade Heron.", false)
	s.PostMain(p.ID, "owner", "Noted.", true)
	for i := 0; i < 2*recentMessages; i++ {
		s.PostMain(p.ID, "shiqimei", fmt.Sprintf("unrelated note %d", i), i%2 == 1)
	}
	s.TakeMain(p.ID)
	s.SetMainWorking(p.ID, false)
	s.Now = nil
	r := Runner{Store: s, Terminal: terminal, Command: func(ctx context.Context, home, agent string, args []string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, agent, args...)
		cmd.Env = append(os.Environ(), "IS_SANDBOX=1")
		return cmd, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go r.Run(ctx)
	asked, _ := s.PostMain(p.ID, "shiqimei", "What codename did I give the iPad redesign at the start of November? Just the name.", false)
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
