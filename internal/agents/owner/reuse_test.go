package owner

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/board"
)

// FEN-420: reuse is a cost comparison, not a token cap.
func TestBreakEven(t *testing.T) {
	p := Prices{Read: 0.1, Write: 1.25, Write1h: 2}
	// The request's example: S 15k, D 15k, d 5k, n 4.
	turn := Turn{S: 15e3, D: 15e3, M: 5e3, N: 4}
	cstar := p.BreakEven(turn, 1.25)
	if cstar < 50e3 || cstar > 70e3 {
		t.Fatalf("C* = %.0f", cstar)
	}
	// The cost comparison alone, above the default quality cap (FEN-959: 55k).
	c := ReuseConfig{CacheTTL: 5 * time.Minute, MaxContext: 100e3}
	below, above := turn, turn
	below.C, above.C = cstar-1000, cstar+1000
	if d := c.decide(p, below, time.Minute); !d.reuse {
		t.Errorf("below C*: %+v", d)
	}
	if d := c.decide(p, above, time.Minute); d.reuse {
		t.Errorf("above C*: %+v", d)
	}
	// Cache expired: always fresh, and reuse would cost more.
	// (a conversation holds at least S + D, so rewriting it costs more)
	small := turn
	small.C = turn.S + turn.D
	if d := c.decide(p, small, 6*time.Minute); d.reuse || d.reuseC <= d.freshC {
		t.Errorf("cold: %+v", d)
	}
	// The quality cap.
	capped := ReuseConfig{CacheTTL: time.Hour, MaxContext: 20e3}
	mid := turn
	mid.C = 30e3
	if d := capped.decide(p, mid, time.Minute); d.reuse || !strings.Contains(d.why, "cap") {
		t.Errorf("cap: %+v", d)
	}
	// Reuse's cost only grows with C (greedy discard is optimal).
	prev := -1.0
	for x := 0.0; x < 500e3; x += 10e3 {
		tt := turn
		tt.C = x
		if v := p.ReuseCost(tt, 2); v < prev {
			t.Fatal("reuse cost fell as C grew")
		} else {
			prev = v
		}
	}
	// Prices from Magpie's list.
	got, ok := listedPrices{Prompt: "0.000004", CacheRead: "0.0000002", CacheWrite: "0.000005", Completion: "0.00002"}.prices()
	if !ok || got.Read != 0.05 || got.Write != 1.25 || got.Write1h != 2 || got.Output != 5 {
		t.Fatalf("prices = %+v %v", got, ok)
	}
	t.Setenv("FENNEC_OWNER_PRICES", "read=0.1,write_1h=2.5")
	t.Setenv("FENNEC_OWNER_CACHE_TTL", "5m")
	t.Setenv("FENNEC_OWNER_MAX_CONTEXT", "90000")
	if c := ReuseConfigFromEnv(); c.Prices == nil || c.Prices.Read != 0.1 || c.Prices.Write1h != 2.5 || c.ttl() != 5*time.Minute || c.maxContext() != 90000 {
		t.Fatalf("env config = %+v", c)
	}
}

// usageAnswer is a reply with usage, prompt tokens from the request size.
func usageAnswer(q fakeRequest, reply map[string]any) map[string]any {
	n := 0
	for _, m := range q.Messages {
		n += len(fakeRequest{Messages: []map[string]any{m}}.lastText()) / 4
	}
	reply["usage"] = map[string]any{"prompt_tokens": 9000 + n, "completion_tokens": 50,
		"prompt_tokens_details": map[string]any{"cached_tokens": 8500, "cache_write_tokens": 500 + n}}
	return reply
}

// FEN-420: a message soon after the last turn goes on in its conversation,
// named to Magpie by the same session; one after the cache expired starts
// fresh.
func TestOwnerReusesWarmConversation(t *testing.T) {
	s, p := setup(t)
	f := newFakeMagpie(t)
	var mu sync.Mutex
	var sessions []string
	f.answer = func(r *http.Request, q fakeRequest) map[string]any {
		mu.Lock()
		sessions = append(sessions, r.Header.Get("X-Magpie-Session"))
		mu.Unlock()
		last := q.Messages[len(q.Messages)-1]
		if last["role"] == "user" {
			return usageAnswer(q, toolAnswer([2]string{"post", `{"text":"on it"}`}))
		}
		return usageAnswer(q, textAnswer(""))
	}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time { clockMu.Lock(); defer clockMu.Unlock(); return now }
	advance := func(d time.Duration) { clockMu.Lock(); now = now.Add(d); clockMu.Unlock() }
	r := Runner{Store: s, Magpie: f.magpie(), sessions: newSessionStore(), boards: &boardCache{}, clock: clock,
		Reuse: ReuseConfig{CacheTTL: time.Hour, Prices: &Prices{Read: 0.05, Write: 1.25, Write1h: 2, Output: 5}}}
	ask := func(body string) fakeRequest {
		t.Helper()
		before := len(f.calls())
		s.PostMain(p.ID, "jordanlee", body, false)
		c, _ := s.Main(p.ID)
		if err := r.answer(context.Background(), p.ID, c, time.Now()); err != nil {
			t.Fatal(err)
		}
		return f.calls()[before]
	}
	first := ask("first question")
	advance(2 * time.Minute)
	s.CreateRequest(p.ID, "jordanlee", "Dark mode", "Add it.")
	second := ask("second question")
	if len(second.Messages) <= len(first.Messages) || !strings.Contains(second.lastText(), "# Next turn") ||
		!strings.Contains(second.lastText(), "second question") || !strings.Contains(second.lastText(), "Dark mode") {
		t.Fatalf("not continued: %d messages, last %q", len(second.Messages), second.lastText())
	}
	if strings.Contains(second.lastText(), "first question") {
		t.Fatal("the continued turn repeats what the conversation has")
	}
	// A thread that finishes while a continued turn works is handed over in
	// the same run, after the turn, as before (FEN-312).
	s.NoteMainEvents(p.ID)
	var once sync.Once
	inner := f.answer
	f.answer = func(r *http.Request, q fakeRequest) map[string]any {
		once.Do(func() {
			finish(t, s, p, "Fix the sidebar", "calm-fox", "Fixed in abc123.", board.Resolved)
			s.NoteMainEvents(p.ID)
		})
		return inner(r, q)
	}
	before := len(f.calls())
	advance(time.Minute)
	ask("fourth question")
	handed := false
	for _, q := range f.calls()[before:] {
		handed = handed || strings.Contains(q.lastText(), "More threads finished") && strings.Contains(q.lastText(), "Fix the sidebar")
	}
	if c, _ := s.Main(p.ID); !handed || len(c.MainPending()) != 0 {
		t.Fatal("the event during a continued turn was not handed over")
	}
	f.answer = inner
	advance(2 * time.Hour)
	third := ask("third question")
	if len(third.Messages) != 2 || !strings.Contains(third.lastText(), "# Earlier in the project's channel") {
		t.Fatalf("cold cache not fresh: %d messages", len(third.Messages))
	}
	mu.Lock()
	defer mu.Unlock()
	if sessions[0] == "" || !strings.HasPrefix(sessions[0], "fennec-owner/"+p.ID+"/") || sessions[2] != sessions[0] || sessions[len(sessions)-1] == sessions[0] {
		t.Fatalf("sessions %v", sessions)
	}
	// The usage log has every run.
	if recs := readUsage(t, s, p.ID); len(recs) != 4 || recs[0].Reused || !recs[1].Reused || !recs[2].Reused || recs[3].Reused || recs[1].CStar <= 0 {
		t.Fatalf("usage records %+v", recs)
	}
	for index, record := range readUsage(t, s, p.ID) {
		if len(record.MessageIDs) == 0 || len(record.WakeTypes) == 0 || record.Finished.IsZero() || record.Components["system"] <= 0 || record.Components["tool_results"] <= 0 {
			t.Fatalf("run %d missing telemetry: %+v", index, record)
		}
		if index == 2 && strings.Join(record.WakeTypes, "+") != "human+thread_event" {
			t.Fatalf("follow-up wake missing: %+v", record)
		}
	}
}

func readUsage(t *testing.T, s board.Store, project string) []usageRecord {
	data, _ := os.ReadFile(UsageFile(s.MainDir(project)))
	var out []usageRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var r usageRecord
		if line != "" && json.Unmarshal([]byte(line), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}

func TestBoardDeltaAndCompactBoard(t *testing.T) {
	old := "## Project A (id a, key A)\n- A-1 [working] One · started\n- A-2 [review] Two · done it\n- A-3 [resolved] Three\n\n"
	now := "## Project A (id a, key A)\n- A-1 [working] One · started\n- A-2 [resolved] Two\n- A-4 [working] Four · new\n\n"
	d := boardDelta(old, now)
	if !strings.Contains(d, "A-2 [resolved]") || !strings.Contains(d, "A-4 [working]") || strings.Contains(d, "A-1") ||
		!strings.Contains(d, "No longer listed") || !strings.Contains(d, "A-3") || strings.Contains(d, "## Project") {
		t.Fatalf("delta:\n%s", d)
	}
	if boardDelta(now, now) != "(no change)\n" {
		t.Fatal("no change")
	}

	s, p := setup(t)
	open, _ := s.CreateRequest(p.ID, "jordanlee", "Open one", "body")
	s.Reply(p.ID, open.Number, "claude", "claude", "## Done\n\n**Changed** the `sidebar`, see [the commit](https://example.com/c/abc). "+strings.Repeat("More words here. ", 20))
	done, _ := s.CreateRequest(p.ID, "jordanlee", "Done one", "body")
	s.Reply(p.ID, done.Number, "claude", "claude", "All finished, a long report.")
	s.Change(p.ID, done.Number, board.Resolved)
	r := Runner{Store: s}
	compact, full := r.describeBoard(p.ID), r.describeFullBoard(p.ID)
	if len(compact) >= len(full) || strings.Contains(compact, "All finished") || strings.Contains(compact, "**") ||
		strings.Contains(compact, "https://") || !strings.Contains(compact, "Changed the sidebar, see the commit") {
		t.Fatalf("compact board:\n%s\nfull:\n%s", compact, full)
	}
}

// FEN-420: the system prompt is the same every day (it is the cached
// prefix); before, it named today.
func TestSystemPromptIsStable(t *testing.T) {
	s, p := setup(t)
	day := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	at := func(r Runner, d time.Time) string {
		r.clock = func() time.Time { return d }
		return r.systemPrompt(p.ID)
	}
	r := Runner{Store: s}
	if at(r, day) != at(r, day.Add(48*time.Hour)) {
		t.Fatal("the system prompt changes with the day")
	}
	old := Runner{Store: s, Strategy: Strategy{OldPrefix: true}}
	if at(old, day) == at(old, day.Add(48*time.Hour)) {
		t.Fatal("the old prompt should name the day")
	}
}
