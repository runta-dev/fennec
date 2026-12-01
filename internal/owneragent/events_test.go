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
		{Question: "Pool size?", Options: []board.QuestionOption{{Label: "1"}, {Label: "2 (Recommended)"}}},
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

// TestLiveNeedsYou (real Claude): a thread's agent asks a question in its
// session; the owner agent puts it to the person in the channel, and the
// person's answer there reaches the session as an Answer. FENNEC_LIVE_DUMP
// names a file to write the channel to (for a screenshot fixture).
func TestLiveNeedsYou(t *testing.T) {
	terminal := os.Getenv("FENNEC_LIVE_OWNER")
	if terminal == "" {
		t.Skip("set FENNEC_LIVE_OWNER to a built fennec-terminal")
	}
	s, p := setup(t)
	r := Runner{Store: s, Terminal: terminal, Command: func(ctx context.Context, home, agent string, args []string) (*exec.Cmd, error) {
		if trace := os.Getenv("FENNEC_LIVE_TRACE"); trace != "" {
			// Keep the agent's stream for debugging.
			cmd := exec.CommandContext(ctx, "bash", append([]string{"-c", `"$0" "$@" | tee -a "$FENNEC_LIVE_TRACE"`, agent}, args...)...)
			cmd.Env = append(os.Environ(), "IS_SANDBOX=1")
			return cmd, nil
		}
		cmd := exec.CommandContext(ctx, agent, args...)
		cmd.Env = append(os.Environ(), "IS_SANDBOX=1")
		return cmd, nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Earlier talk, so the agent knows the person's language.
	s.PostMain(p.ID, "shiqimei", "给 owner agent 加一个预热池，减少冷启动", false)
	s.PostMain(p.ID, "owner", "已建 thread，开始做预热池。", true)
	req, _ := s.CreateRequest(p.ID, "shiqimei", "owner agent warm pool", "", "Keep warm owner agents ready.")
	c, _ := s.Main(p.ID)
	s.TakeMain(p.ID)
	s.SetMainWorking(p.ID, false)
	_ = c
	go r.Run(ctx)
	time.Sleep(1500 * time.Millisecond) // the runner's first look baselines
	s.Claim(p.ID, req.Number, "calm-fox", "claude")
	s.Reconcile(p.ID, req.Number, "calm-fox", "live")
	s.Ask(p.ID, req.Number, "calm-fox")
	s.SetQuestion(p.ID, req.Number, "calm-fox", board.Question{ID: "toolu_live", App: "claude-code", Kind: "question", Items: []board.QuestionItem{{
		Header: "Pool size", Question: "How many warm owner agents should each project keep ready? I recommend 1: it removes the cold start for the usual one-message-at-a-time use, and costs one idle process per project.",
		Options: []board.QuestionOption{{Label: "1 (Recommended)", Description: "one idle Claude per project, ~150 MB each"}, {Label: "2", Description: "covers two messages in quick succession"}, {Label: "0", Description: "no pool; keep today's cold start"}},
	}}})
	agentReplies := func() int {
		c, _ := s.Main(p.ID)
		n := 0
		for _, m := range c.Messages {
			if m.Agent {
				n++
			}
		}
		return n
	}
	dump := func() {
		c, _ := s.Main(p.ID)
		for _, m := range c.Messages {
			t.Logf("%d %s agent=%v system=%v working=%v: %s", m.ID, m.Author, m.Agent, m.System, c.Working, m.Body)
		}
	}
	defer func() {
		if t.Failed() {
			dump()
		}
	}()
	waitFor(t, 3*time.Minute, func() bool { c, _ := s.Main(p.ID); return agentReplies() >= 2 && !c.Working })
	s.PostMain(p.ID, "shiqimei", "就按推荐的来，1 个", false)
	waitFor(t, 3*time.Minute, func() bool {
		got, _ := s.Request(p.ID, req.Number)
		c, _ := s.Main(p.ID)
		return got.Answer != nil && !c.Working && len(c.MainPending()) == 0
	})
	got, _ := s.Request(p.ID, req.Number)
	c, _ = s.Main(p.ID)
	for _, m := range c.Messages {
		t.Logf("%d %s agent=%v system=%v: %s", m.ID, m.Author, m.Agent, m.System, m.Body)
	}
	t.Logf("answer: %+v", got.Answer)
	if got.Answer.Picks == nil || len(got.Answer.Picks[0]) != 1 || got.Answer.Picks[0][0] != 0 {
		t.Fatalf("answer = %+v", got.Answer)
	}
	if out := os.Getenv("FENNEC_LIVE_DUMP"); out != "" {
		b, _ := json.MarshalIndent(c, "", "  ")
		os.WriteFile(out, b, 0600)
	}
}
