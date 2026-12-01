package owneragent

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

// TestMain doubles as a fake owner agent: with FAKE_OWNER_LOG set it speaks
// Claude Code's stream-json, logs each user message, takes 1.5 s per turn
// and ends a turn at once when interrupted.
func TestMain(m *testing.M) {
	if path := os.Getenv("FAKE_OWNER_LOG"); path != "" {
		fakeOwner(path)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeOwner(path string) {
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(nil, 32<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	var turn <-chan time.Time
	result := func(text string) { fmt.Printf("{\"type\":\"result\",\"result\":%q}\n", text) }
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				return
			}
			var m struct {
				Type    string `json:"type"`
				Message struct {
					Content any `json:"content"`
				} `json:"message"`
			}
			json.Unmarshal([]byte(line), &m)
			switch m.Type {
			case "user":
				text, _ := m.Message.Content.(string)
				f, _ := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
				fmt.Fprintf(f, "%s\n=====\n", text)
				f.Close()
				turn = time.After(1500 * time.Millisecond)
			case "control_request":
				turn = nil
				result("interrupted")
			}
		case <-turn:
			turn = nil
			result("ok")
		}
	}
}

func fakeRunner(t *testing.T, s board.Store) (Runner, string) {
	log := filepath.Join(t.TempDir(), "prompts.log")
	exe, _ := os.Executable()
	return Runner{Store: s, Terminal: "true", Command: func(ctx context.Context, home, agent string, args []string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, exe)
		cmd.Env = append(os.Environ(), "FAKE_OWNER_LOG="+log)
		return cmd, nil
	}}, log
}

func finish(t *testing.T, s board.Store, p board.Project, title, session, body, outcome string) string {
	t.Helper()
	r, _ := s.CreateRequest(p.ID, "shiqimei", title, "", "body")
	if _, err := s.Claim(p.ID, r.Number, session, "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Complete(p.ID, r.Number, session, "claude", body, outcome); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s-%d", p.Key, r.Number)
}

// FEN-312: threads that finish together get one owner agent run with one
// prompt; a person's message posted during it interrupts it and is handed
// over, never swallowed.
func TestThreadEventsStartOneOwnerRun(t *testing.T) {
	eventSettle = 500 * time.Millisecond
	s, p := setup(t)
	r, log := fakeRunner(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.NoteMainEvents(p.ID) // the runner's first look happens before any thread
	go r.Run(ctx)
	a := finish(t, s, p, "Remove the toast", "calm-fox", "Removed in abc123, installed 0.5.30-dev.", board.Resolved)
	b := finish(t, s, p, "Pick a colour", "bold-owl", "Blue or green?", board.NeedsYou)
	waitFor(t, 15*time.Second, func() bool { c, _ := s.Main(p.ID); return c.Working })
	time.Sleep(300 * time.Millisecond)
	s.PostMain(p.ID, "shiqimei", "also bump the version", false)
	waitFor(t, 20*time.Second, func() bool {
		c, _ := s.Main(p.ID)
		return !c.Working && len(c.MainPending()) == 0
	})
	data, _ := os.ReadFile(log)
	prompts := strings.Split(strings.TrimSuffix(string(data), "\n=====\n"), "\n=====\n")
	if len(prompts) != 2 {
		t.Fatalf("%d prompts:\n%s", len(prompts), data)
	}
	first := prompts[0]
	for _, want := range []string{a + " → review", b + " → needs you", "abc123", "Blue or green?", "No message from the person"} {
		if !strings.Contains(first, want) {
			t.Fatalf("first prompt lacks %q:\n%s", want, first)
		}
	}
	if !strings.Contains(prompts[1], "also bump the version") || !strings.Contains(prompts[1], "You were interrupted") {
		t.Fatalf("follow-up prompt:\n%s", prompts[1])
	}
	c, _ := s.Main(p.ID)
	var lines []string
	for _, m := range c.Messages {
		lines = append(lines, fmt.Sprintf("%s: %s", m.Author, m.Body))
	}
	got := strings.Join(lines, "\n")
	if !strings.HasPrefix(got, "system: "+a+" → review · Remove the toast\nsystem: "+b+" → needs you · Pick a colour\nshiqimei: also bump the version") {
		t.Fatalf("channel:\n%s", got)
	}
}

// Events alone never post a fallback: the owner agent may skip a reply.
func TestEventRunMayEndWithoutReply(t *testing.T) {
	eventSettle = 200 * time.Millisecond
	s, p := setup(t)
	r, _ := fakeRunner(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.NoteMainEvents(p.ID)
	go r.Run(ctx)
	finish(t, s, p, "Typo", "calm-fox", "Fixed.", board.Resolved)
	waitFor(t, 15*time.Second, func() bool { c, _ := s.Main(p.ID); return c.Handled > 0 && !c.Working })
	c, _ := s.Main(p.ID)
	for _, m := range c.Messages {
		if m.Agent {
			t.Fatalf("fallback posted: %s", m.Body)
		}
	}
}

func TestReady(t *testing.T) {
	eventSettle = 3 * time.Second
	now := time.Now()
	ev := board.MainMessage{System: true, At: now.Add(-time.Second)}
	if ready([]board.MainMessage{ev}, now) {
		t.Fatal("a fresh event started at once")
	}
	if !ready([]board.MainMessage{ev}, now.Add(3*time.Second)) {
		t.Fatal("a settled event never started")
	}
	if !ready([]board.MainMessage{ev, {Author: "shiqimei", At: now}}, now) {
		t.Fatal("a person's message waited")
	}
}

// The owner agent answers a question a thread's agent waits on in its
// session, so the person never opens the session (FEN-312).
func TestAnswerTool(t *testing.T) {
	s, p := setup(t)
	r, _ := s.CreateRequest(p.ID, "shiqimei", "Warm pool", "", "body")
	s.Claim(p.ID, r.Number, "calm-fox", "claude")
	s.Reconcile(p.ID, r.Number, "calm-fox", "live")
	tools := Tools{Store: s, Project: p.ID, Author: "shiqimei"}
	ref := fmt.Sprintf("%s-%d", p.Key, r.Number)
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"answer","ref":"`+ref+`","answers":["2"]}`)); err == nil {
		t.Fatal("answered a thread that asks nothing")
	}
	s.Ask(p.ID, r.Number, "calm-fox")
	s.SetQuestion(p.ID, r.Number, "calm-fox", board.Question{ID: "toolu_1", App: "claude-code", Kind: "question", Items: []board.QuestionItem{
		{Question: "Pool size?", Options: []board.QuestionOption{{Label: "1"}, {Label: "2"}}},
		{Question: "Where?", Options: []board.QuestionOption{{Label: "cloud"}}},
	}})
	out, err := tools.Call("thread", json.RawMessage(`{"action":"answer","ref":"`+ref+`","answers":["2","on the Mac, please"]}`))
	if err != nil {
		t.Fatal(err)
	}
	got, _ := s.Request(p.ID, r.Number)
	if a := got.Answer; a == nil || len(a.Picks) < 1 || len(a.Picks[0]) != 1 || a.Picks[0][0] != 1 || a.Text != "on the Mac, please" || a.Author != "shiqimei" {
		t.Fatalf("%s: answer = %+v", out, got.Answer)
	}
}
