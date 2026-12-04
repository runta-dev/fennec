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

// fakeRunner answers through a fake Magpie that records each call and
// takes 1.5 s per answer, ended early when the call is cancelled.
func fakeRunner(t *testing.T, s board.Store) (Runner, *fakeMagpie) {
	f := newFakeMagpie(t)
	f.delay = 1500 * time.Millisecond
	return Runner{Store: s, Magpie: f.magpie(), Agenda: AgendaConfig{Off: true}}, f
}

func finish(t *testing.T, s board.Store, p board.Project, title, session, body, outcome string) string {
	t.Helper()
	s.RunID = board.RunIDs(session)
	r, err := s.CreateRequest(p.ID, "jordanlee", title, "body")
	if err != nil || r.Session != session || r.Agent != "claude" {
		t.Fatal(r, err)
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
	prevSettle := eventSettle
	t.Cleanup(func() { eventSettle = prevSettle })
	eventSettle = 500 * time.Millisecond
	s, p := setup(t)
	r, f := fakeRunner(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.NoteMainEvents(p.ID) // the runner's first look happens before any thread
	runOwner(t, ctx, r)
	a := finish(t, s, p, "Remove the toast", "calm-fox", "Removed in abc123, installed 0.5.30-dev.", board.Resolved)
	b := finish(t, s, p, "Pick a colour", "bold-owl", "Blue or green?", board.NeedsYou)
	waitFor(t, 15*time.Second, func() bool { c, _ := s.Main(p.ID); return c.Working })
	time.Sleep(300 * time.Millisecond)
	s.PostMain(p.ID, "jordanlee", "also bump the version", false)
	waitFor(t, 20*time.Second, func() bool {
		c, _ := s.Main(p.ID)
		return !c.Working && c.InFlight == nil && len(c.MainPending()) == 0
	})
	var prompts []string
	for _, q := range f.calls() {
		prompts = append(prompts, q.lastText())
	}
	if len(prompts) != 2 {
		t.Fatalf("%d prompts:\n%s", len(prompts), strings.Join(prompts, "\n=====\n"))
	}
	first := prompts[0]
	for _, want := range []string{"## Thread " + a, "Now: review", "## Thread " + b, "Now: needs you", "abc123", "Blue or green?", "No message from the person"} {
		if !strings.Contains(first, want) {
			t.Fatalf("first prompt lacks %q:\n%s", want, first)
		}
	}
	// FEN-340: no "KEY-N → status" heading for the agent to copy.
	if strings.Contains(first, "## "+a+" →") || strings.Contains(first, "## "+b+" →") {
		t.Fatalf("first prompt heads an event with an arrow:\n%s", first)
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
	if !strings.HasPrefix(got, "system: "+a+" → review · Remove the toast\nsystem: "+b+" → needs you · Pick a colour\njordanlee: also bump the version") {
		t.Fatalf("channel:\n%s", got)
	}
}

// Events alone never post a fallback: the owner agent may skip a reply.
func TestEventRunMayEndWithoutReply(t *testing.T) {
	prevSettle := eventSettle
	t.Cleanup(func() { eventSettle = prevSettle })
	eventSettle = 200 * time.Millisecond
	s, p := setup(t)
	r, _ := fakeRunner(t, s)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.NoteMainEvents(p.ID)
	runOwner(t, ctx, r)
	finish(t, s, p, "Typo", "calm-fox", "Fixed.", board.Resolved)
	waitFor(t, 15*time.Second, func() bool { c, _ := s.Main(p.ID); return c.Handled > 0 && !c.Working && c.InFlight == nil })
	c, _ := s.Main(p.ID)
	for _, m := range c.Messages {
		if m.Agent {
			t.Fatalf("fallback posted: %s", m.Body)
		}
	}
}

func TestReady(t *testing.T) {
	prevSettle := eventSettle
	t.Cleanup(func() { eventSettle = prevSettle })
	eventSettle = 3 * time.Second
	now := time.Now()
	ev := board.MainMessage{System: true, At: now.Add(-time.Second)}
	if ready([]board.MainMessage{ev}, now) {
		t.Fatal("a fresh event started at once")
	}
	if !ready([]board.MainMessage{ev}, now.Add(3*time.Second)) {
		t.Fatal("a settled event never started")
	}
	if !ready([]board.MainMessage{ev, {Author: "jordanlee", At: now}}, now) {
		t.Fatal("a person's message waited")
	}
}

// The owner agent answers a question a thread's agent waits on in its
// session, so the person never opens the session (FEN-312).
func TestAnswerTool(t *testing.T) {
	s, p := setup(t)
	s.RunID = board.RunIDs("calm-fox")
	r, _ := s.CreateRequest(p.ID, "jordanlee", "Warm pool", "body")
	s.Reconcile(p.ID, r.Number, "calm-fox", "live")
	tools := Tools{Store: s, Project: p.ID, Author: "jordanlee"}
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
	if a := got.Answer; a == nil || len(a.Picks) < 1 || len(a.Picks[0]) != 1 || a.Picks[0][0] != 1 || a.Text != "on the Mac, please" || a.Author != "jordanlee" {
		t.Fatalf("%s: answer = %+v", out, got.Answer)
	}
}

// TestLiveNeedsYou (real Claude): a thread's agent asks a question in its
// session; the owner agent puts it to the person in the channel, and the
// person's answer there reaches the session as an Answer. FENNEC_LIVE_DUMP
// names a file to write the channel to (for a screenshot fixture).
func TestLiveNeedsYou(t *testing.T) {
	if os.Getenv("FENNEC_LIVE_OWNER") == "" {
		t.Skip("set FENNEC_LIVE_OWNER=1 to run against the real Magpie")
	}
	s, p := setup(t)
	r := Runner{Store: s}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Earlier talk, so the agent knows the person's language.
	s.PostMain(p.ID, "jordanlee", "给 owner agent 加一个预热池，减少冷启动", false)
	s.PostMain(p.ID, "owner", "已建 thread，开始做预热池。", true)
	s.RunID = board.RunIDs("calm-fox")
	req, _ := s.CreateRequest(p.ID, "jordanlee", "owner agent warm pool", "Keep warm owner agents ready.")
	c, _ := s.Main(p.ID)
	s.TakeMain(p.ID)
	s.SetMainWorking(p.ID, false)
	_ = c
	runOwner(t, ctx, r)
	time.Sleep(1500 * time.Millisecond) // the runner's first look baselines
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
	s.PostMain(p.ID, "jordanlee", "就按推荐的来，1 个", false)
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

// FEN-545: the owner agent puts a needs-you thread's decision to the person
// as its own message; Approve answers the session question it prepared.
func TestAskTool(t *testing.T) {
	s, p := setup(t)
	s.RunID = board.RunIDs("calm-fox")
	r, _ := s.CreateRequest(p.ID, "jordanlee", "Warm pool", "body")
	s.Reconcile(p.ID, r.Number, "calm-fox", "live")
	tools := Tools{Store: s, Project: p.ID, Author: "jordanlee"}
	ref := fmt.Sprintf("%s-%d", p.Key, r.Number)
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"ask","ref":"`+ref+`","question":"Pool size 2? I recommend it.","approve":"Yes, 2."}`)); err == nil {
		t.Fatal("asked about a working thread")
	}
	s.Ask(p.ID, r.Number, "calm-fox")
	s.SetQuestion(p.ID, r.Number, "calm-fox", board.Question{ID: "toolu_1", App: "claude-code", Kind: "question", Items: []board.QuestionItem{
		{Question: "Pool size?", Options: []board.QuestionOption{{Label: "1"}, {Label: "2 (Recommended)"}}},
	}})
	if _, err := tools.Call("thread", json.RawMessage(`{"action":"ask","ref":"`+ref+`","question":"Pool size 2? I recommend it."}`)); err == nil {
		t.Fatal("asked without an answer for Approve")
	}
	out, err := tools.Call("thread", json.RawMessage(`{"action":"ask","ref":"`+ref+`","question":"Pool size 2? I recommend it.","answers":["2"]}`))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := s.Main(p.ID)
	m := c.Messages[len(c.Messages)-1]
	if m.Proposal == nil || m.Proposal.Decision == nil || m.Body != "Pool size 2? I recommend it." || !strings.Contains(out, "Approve") {
		t.Fatalf("%s: %+v", out, m)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, board.DecideApprove, "jordanlee", ""); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Request(p.ID, r.Number)
	if a := got.Answer; a == nil || len(a.Picks) != 1 || a.Picks[0][0] != 1 {
		t.Fatalf("answer = %+v", got.Answer)
	}
}

// FEN-571: thread action=ask supports kind="action" (I did it / Not now) for
// manual user steps, while defaulting to kind="approve" (Approve / Disagree).
func TestAskToolActionKind(t *testing.T) {
	s, p := setup(t)
	r, _ := s.CreateRequest(p.ID, "jordanlee", "Tailscale setup", "body")
	s.Complete(p.ID, r.Number, r.Session, r.Agent, "Please disable key expiry in Tailscale admin.", board.NeedsYou)
	tools := Tools{Store: s, Project: p.ID, Author: "jordanlee"}
	ref := fmt.Sprintf("%s-%d", p.Key, r.Number)

	out, err := tools.Call("thread", json.RawMessage(`{"action":"ask","ref":"`+ref+`","kind":"action","question":"Open Tailscale admin and turn off key expiry.","approve":"Done: key expiry is off."}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "I did it / Not now") {
		t.Fatalf("unexpected tool output: %s", out)
	}
	c, _ := s.Main(p.ID)
	m := c.Messages[len(c.Messages)-1]
	if m.Proposal == nil || m.Proposal.Decision == nil || m.Proposal.Decision.Kind != board.DecisionAction {
		t.Fatalf("expected action decision: %+v", m)
	}
}

// FEN-548: a routine-opened thread posts a quiet event (hidden from people),
// but the owner agent still receives it as a thread event (not an ingestion
// finding) and gets the onlyTriggerThreads guidance.
func TestQuietRoutineThreadEventPromptedAsThreadEvent(t *testing.T) {
	s, p := setup(t)
	s.RunID = board.RunIDs("run-1")
	req, err := s.CreateRequest(p.ID, "jordan", "Fix main CI", "ci red")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRequestTrigger(p.ID, req.Number, "ci-main-standing-fix"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.NoteMainEvents(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Complete(p.ID, req.Number, "run-1", "claude", "Fixed CI", board.Resolved); err != nil {
		t.Fatal(err)
	}
	if n, err := s.NoteMainEvents(p.ID); err != nil || n != 1 {
		t.Fatalf("NoteMainEvents = %d, %v", n, err)
	}
	taken, err := s.TakeMain(p.ID)
	if err != nil || len(taken) != 1 || !taken[0].Quiet || taken[0].Event == nil {
		t.Fatalf("taken = %+v, %v", taken, err)
	}
	if !hasEvent(taken) {
		t.Fatal("quiet routine thread event should satisfy hasEvent")
	}
	if allQuiet(taken) {
		t.Fatal("quiet routine thread event should not be treated as watcher-only allQuiet")
	}
	if _, ok := watchersOf(nil, taken); ok {
		t.Fatal("quiet routine thread event should not be treated as watcher-only")
	}
	r := Runner{Store: s}
	prompt := r.firstPrompt(p.ID, taken)
	if !strings.Contains(prompt, "# Threads that just finished a run") {
		t.Fatalf("expected thread event section in prompt:\n%s", prompt)
	}
	if strings.Contains(prompt, "# Ingestion findings") {
		t.Fatalf("routine thread event should not appear under Ingestion findings:\n%s", prompt)
	}
	if !strings.Contains(prompt, "threads that triggers opened finished") {
		t.Fatalf("expected onlyTriggerThreads instruction in prompt:\n%s", prompt)
	}
}
