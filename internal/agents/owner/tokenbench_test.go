package owner

// The owner agent token benchmark (FEN-420). It runs the real owner agent
// code (Runner.answer: the prompts, the reuse decision, the tools on a
// board) against a simulated Magpie that answers with a scripted model and
// counts tokens the way Magpie's Claude Code path caches them, on a
// generated board shaped like Fennec's own. Scenarios replay channel
// activity on a simulated clock, so an hour of channel takes seconds.
//
//	go test ./internal/agents/owner -run TestTokenBench -v           # quick check
//	FENNEC_TOKEN_BENCH=1 go test ./internal/agents/owner -run TestTokenBench -v -timeout 30m
//	scripts/owner-token-bench.sh                                   # the same, plus the report file
//
// See docs/owner-agent-tokens.md for what is simulated and how to read it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/board"
)

// ---- tokens ----

// estTokens estimates a text's tokens: about 3.7 bytes per token for
// English and code, about one token per CJK character.
func estTokens(s string) float64 {
	ascii, other := 0, 0
	for _, r := range s {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	return float64(ascii)/3.7 + float64(other)
}

func messageTokens(m map[string]any) float64 {
	t := 4.0
	switch c := m["content"].(type) {
	case string:
		t += estTokens(c)
	case []any:
		for _, p := range c {
			part, _ := p.(map[string]any)
			if part["type"] == "image_url" {
				t += 1500
			} else if s, ok := part["text"].(string); ok {
				t += estTokens(s)
			}
		}
	}
	if calls, ok := m["tool_calls"].([]any); ok {
		data, _ := json.Marshal(calls)
		t += estTokens(string(data))
	}
	return t
}

// ---- the simulated Magpie ----

// benchClock is the benchmark's time.
type benchClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *benchClock) Now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *benchClock) Add(d time.Duration) { c.mu.Lock(); c.now = c.now.Add(d); c.mu.Unlock() }
func (c *benchClock) AtLeast(t time.Time) {
	c.mu.Lock()
	if t.After(c.now) {
		c.now = t
	}
	c.mu.Unlock()
}

// cacheSim counts a call's tokens as Magpie's Claude subscription path
// caches them (FEN-420 read of magpie internal/gateway/claude_subscription.go):
// a conversation's next call is told only what is new to the Claude Code
// Magpie kept for it, which reads its whole cached conversation and writes
// the new part; a new conversation reads the stable prefix (Claude Code's
// system prompt and tools, ours appended) when that is cached, and writes
// its first message. A conversation whose cache expired is told again
// whole, written again. Entries last ttl after their last read.
type cacheSim struct {
	ttl      time.Duration
	ccPrefix float64 // Claude Code's own system prompt and tools
	clock    *benchClock

	mu      sync.Mutex
	prefix  map[string]time.Time // system+tools hash: last use
	convs   map[string]convState // hash of a call's messages: its state
	records []Calls
}

type convState struct {
	prompt float64 // the call's prompt tokens, all cached by it
	at     time.Time
}

func hashOf(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// count returns the usage of a call and remembers what it cached.
func (c *cacheSim) count(q fakeRequest, sys string) chatUsage {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock.Now()
	tools, _ := json.Marshal(q.Tools)
	prefixKey := hashOf([]string{sys, string(tools)})
	prefixTokens := c.ccPrefix + estTokens(sys) + estTokens(string(tools))
	var msgs []map[string]any
	for _, m := range q.Messages {
		if m["role"] != "system" {
			msgs = append(msgs, m)
		}
	}
	tokens := make([]float64, len(msgs))
	total := prefixTokens
	for i, m := range msgs {
		tokens[i] = messageTokens(m)
		total += tokens[i]
	}
	read := 0.0
	// The longest earlier call this one goes on from, its cache warm.
	for k := len(msgs) - 1; k >= 1; k-- {
		key := prefixKey + hashOf(msgs[:k])
		if st, ok := c.convs[key]; ok && now.Sub(st.at) < c.ttl {
			read = st.prompt
			c.convs[key] = convState{st.prompt, now}
			break
		}
	}
	if read == 0 {
		if at, ok := c.prefix[prefixKey]; ok && now.Sub(at) < c.ttl {
			read = prefixTokens
		}
	}
	c.prefix[prefixKey] = now
	c.convs[prefixKey+hashOf(msgs)] = convState{total, now}
	u := chatUsage{Prompt: int(math.Round(total))}
	u.Details.Cached = int(math.Round(read))
	u.Details.CacheWrite = u.Prompt - u.Details.Cached
	return u
}

// ---- the scripted model ----

// A person's message carries the kind of what they ask, which sets the
// tool calls the scripted model makes before it replies (the measured
// runs made 3 calls: one lookup, the reply, the end).
var askPlans = map[string][]string{
	"status":  {"thread_list", "post"},
	"file":    {"thread_search", "thread", "post"},
	"chat":    {"post"},
	"lookup":  {"thread_read", "post"},
	"history": {"history_grep", "history_read", "post"},
}

var askKinds = []string{"status", "file", "chat", "lookup", "history", "chat", "file", "status", "lookup", "chat"}

// cjk makes n characters of CJK-looking text (no CJK in the source).
func cjk(rng *rand.Rand, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 && i%17 == 0 {
			b.WriteString(", ")
		}
		b.WriteRune(rune(0x4e00 + rng.Intn(2000)))
	}
	return b.String()
}

type scriptedModel struct {
	rng   *rand.Rand
	mu    sync.Mutex
	board func() []string // refs of the board's threads
	calls int
	// onCall, when set, runs before the model answers (an event that
	// comes in while the agent works).
	onCall func(call int)
}

// answer is the scripted model's next step for a request.
func (s *scriptedModel) answer(q fakeRequest) (map[string]any, float64) {
	s.mu.Lock()
	s.calls++
	call, rng, hook := s.calls, s.rng, s.onCall
	s.onCall = nil
	s.mu.Unlock()
	if hook != nil {
		hook(call)
	}
	// The last user message, and the steps taken since.
	last, steps := "", 0
	for i := len(q.Messages) - 1; i >= 0; i-- {
		m := q.Messages[i]
		if m["role"] == "user" {
			last = fakeRequest{Messages: q.Messages[:i+1]}.lastText()
			break
		}
		if m["role"] == "assistant" {
			steps++
		}
	}
	// The newest ask in the message (a fresh one also shows older ones in
	// the channel's recent messages); none: thread events only.
	kind := "event"
	if i := strings.LastIndex(last, "(ask:"); i >= 0 && strings.Contains(last[i:], "# New messages from the person") == false {
		k, _, _ := strings.Cut(last[i+len("(ask:"):], ")")
		kind = k
	}
	plan := []string{"post"}
	if p, ok := askPlans[kind]; ok {
		plan = p
	}
	thinking := 150.0
	if steps >= len(plan) {
		return textAnswer(""), 40
	}
	refs := s.board()
	ref := "FB-1"
	if len(refs) > 0 {
		ref = refs[rng.Intn(len(refs))]
	}
	var args map[string]any
	switch plan[steps] {
	case "thread_list":
		args = map[string]any{"status": []string{"open"}}
	case "thread_search":
		args = map[string]any{"query": "sidebar scroll"}
	case "thread":
		args = map[string]any{"action": "create", "title": cjk(rng, 12), "body": cjk(rng, 120) + " The working agent should check the desktop app and report back."}
	case "thread_read":
		args = map[string]any{"ref": ref, "limit": 120}
	case "history_grep":
		args = map[string]any{"pattern": "scroll"}
	case "history_read":
		args = map[string]any{"day": "2026-11-30", "limit": 80}
	case "post":
		text := cjk(rng, 120+rng.Intn(400)) + "\n\n" + ref + " is the thread."
		args = map[string]any{"text": text}
	}
	data, _ := json.Marshal(args)
	return toolAnswer([2]string{plan[steps], string(data)}), thinking + estTokens(string(data))
}

// ---- the board ----

// benchBoard makes a board like Fennec's on 2026-12-01: ~25 open threads
// and ~200 done, each with an agent report, and ~350 channel messages.
func benchBoard(t testing.TB, home string, seed int64) (board.Store, board.Project) {
	rng := rand.New(rand.NewSource(seed))
	s := board.Store{Home: home, Role: "cloud"}
	p, err := s.CreateProject(board.Project{Name: "Fennec Bench", Key: "FB", Color: "#6b7cff", Description: "The bench project: a desktop app, an iOS app and a cloud thread service."})
	if err != nil {
		t.Fatal(err)
	}
	report := func() string {
		var b strings.Builder
		b.WriteString("## Done\n\n**What changed**: " + cjk(rng, 60+rng.Intn(120)) + "\n\n")
		for i := 0; i < 3+rng.Intn(5); i++ {
			fmt.Fprintf(&b, "- `internal/x/file%d.go`: %s\n", i, cjk(rng, 30+rng.Intn(60)))
		}
		fmt.Fprintf(&b, "\nCommit [%x](https://github.com/example/repo/commit/%x), installed 0.3.%d-dev. Tests: `go test ./...` passed.\n", rng.Int63(), rng.Int63(), rng.Intn(9999))
		return b.String()
	}
	statuses := []string{board.Working, board.Review, board.NeedsYou, board.Working, board.Review}
	for i := 0; i < 225; i++ {
		r, err := s.CreateRequest(p.ID, "jordanlee", cjk(rng, 8+rng.Intn(22)), cjk(rng, 40+rng.Intn(300)))
		if err != nil {
			t.Fatal(err)
		}
		s.Reply(p.ID, r.Number, "claude", "claude", report())
		if i < 200 {
			s.Change(p.ID, r.Number, board.Resolved)
		} else {
			s.Change(p.ID, r.Number, statuses[i%len(statuses)])
		}
	}
	// The channel: the person's short messages, the owner agent's longer
	// replies, thread events (lengths as measured on 2026-12-01).
	for i := 0; i < 350; i++ {
		switch i % 5 {
		case 0, 3:
			s.PostMain(p.ID, "jordanlee", cjk(rng, 10+rng.Intn(60)), false)
		case 1, 4:
			s.PostMain(p.ID, "owner", cjk(rng, 150+rng.Intn(500))+" FB-12", true)
		case 2:
			s.PostMain(p.ID, "owner", "FB-3 review: "+cjk(rng, 20), true)
		}
	}
	c, _ := s.Main(p.ID)
	s.TakeMainThrough(p.ID, c.Next-1, false)
	s.NoteMainEvents(p.ID) // baseline
	return s, p
}

func copyTree(t testing.TB, from, to string) {
	err := filepath.Walk(from, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		dst := filepath.Join(to, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, info.Mode())
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
		if err != nil {
			return err
		}
		defer out.Close()
		_, err = io.Copy(out, in)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// ---- scenarios ----

type benchStep struct {
	At     time.Duration
	Kind   string // person, event
	Ask    string // what the person asks (askPlans)
	Chars  int
	During bool // an event that comes while the agent works on this step
}

type scenario struct {
	Name, About string
	Steps       []benchStep
}

func personSteps(n int, gap time.Duration) []benchStep {
	var out []benchStep
	for i := 0; i < n; i++ {
		out = append(out, benchStep{At: time.Duration(i) * gap, Kind: "person", Ask: askKinds[i%len(askKinds)], Chars: 30})
	}
	return out
}

func benchScenarios(t testing.TB, quick bool) []scenario {
	burst := scenario{"burst", "10 messages 1 min apart (like the channel on 2026-12-01)", personSteps(10, time.Minute)}
	if quick {
		return []scenario{burst}
	}
	mixed := scenario{Name: "mixed", About: "messages and thread events over 40 min, two events together, one while the agent works"}
	for i, s := range []benchStep{
		{At: 0, Kind: "person"}, {At: 2 * time.Minute, Kind: "event"}, {At: 3 * time.Minute, Kind: "person", During: true},
		{At: 7 * time.Minute, Kind: "event"}, {At: 7 * time.Minute, Kind: "event"}, {At: 12 * time.Minute, Kind: "person"},
		{At: 15 * time.Minute, Kind: "person"}, {At: 21 * time.Minute, Kind: "event"}, {At: 28 * time.Minute, Kind: "person"},
		{At: 33 * time.Minute, Kind: "event"}, {At: 36 * time.Minute, Kind: "person"}, {At: 40 * time.Minute, Kind: "person"},
	} {
		s.Ask, s.Chars = askKinds[i%len(askKinds)], 40
		mixed.Steps = append(mixed.Steps, s)
	}
	out := []scenario{
		burst,
		{"sparse", "6 messages 15 min apart (past a 5-minute cache, inside the hour)", personSteps(6, 15*time.Minute)},
		{"rare", "4 messages 2 h apart (every cache cold)", personSteps(4, 2*time.Hour)},
		mixed,
	}
	if r, err := loadReplay("testdata/tokenbench/replay-2026-12-01.json", 60); err == nil {
		out = append(out, r)
	} else {
		t.Logf("replay: %v", err)
	}
	return out
}

// loadReplay is the recorded timeline of a real channel day (offsets and
// kinds, no text), its first limit steps.
func loadReplay(path string, limit int) (scenario, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return scenario{}, err
	}
	var f struct {
		Source string `json:"source"`
		Steps  []struct {
			At    int    `json:"at"`
			Kind  string `json:"kind"`
			Chars int    `json:"chars"`
		} `json:"steps"`
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return scenario{}, err
	}
	s := scenario{Name: "replay", About: fmt.Sprintf("the first %d messages and events of the Fennec channel on 2026-12-01, at their real times", limit)}
	for i, st := range f.Steps {
		if i >= limit {
			break
		}
		s.Steps = append(s.Steps, benchStep{At: time.Duration(st.At) * time.Second, Kind: st.Kind, Ask: askKinds[i%len(askKinds)], Chars: max(st.Chars, 4)})
	}
	return s, nil
}

// ---- strategies ----

type benchStrategy struct {
	Name     string
	Strategy Strategy
}

var benchStrategies = []benchStrategy{
	{"baseline (before FEN-420)", Strategy{NoReuse: true, OldPrefix: true, FullBoard: true}},
	{"+ stable prefix", Strategy{NoReuse: true, FullBoard: true}},
	{"+ compact board", Strategy{NoReuse: true, OldPrefix: true}},
	{"+ reuse", Strategy{OldPrefix: true, FullBoard: true}},
	{"all three (FEN-420)", Strategy{}},
	{"stable prefix + compact board, no reuse", Strategy{NoReuse: true}},
	{"long session (reference)", Strategy{LongSession: true}},
}

// ---- running ----

type benchResult struct {
	Scenario, Strategy string
	TTL                time.Duration
	Messages           int
	Runs, Reused       int
	Usage              Calls
	Records            []usageRecord
}

type benchEnv struct {
	template string
	prices   Prices
	ccPrefix float64
}

func (e benchEnv) run(t testing.TB, sc scenario, st benchStrategy, ttl time.Duration) benchResult {
	home := t.TempDir()
	copyTree(t, e.template, home)
	s := board.Store{Home: home, Role: "cloud"}
	ps, _ := s.Projects()
	p := ps[0]
	clock := &benchClock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	sim := &cacheSim{ttl: ttl, ccPrefix: e.ccPrefix, clock: clock, prefix: map[string]time.Time{}, convs: map[string]convState{}}
	rng := rand.New(rand.NewSource(42))
	model := &scriptedModel{rng: rng, board: func() []string {
		list, _ := s.Requests(p.ID)
		var refs []string
		for _, r := range list {
			if r.Status != board.Resolved {
				refs = append(refs, fmt.Sprintf("FB-%d", r.Number))
			}
		}
		sort.Strings(refs)
		return refs
	}}
	var usage Calls
	var mu sync.Mutex
	f := newFakeMagpie(t.(*testing.T))
	f.answer = func(_ *http.Request, q fakeRequest) map[string]any {
		sys := ""
		if len(q.Messages) > 0 && q.Messages[0]["role"] == "system" {
			sys, _ = q.Messages[0]["content"].(string)
		}
		u := sim.count(q, sys)
		ans, out := model.answer(q)
		u.Completion = int(out)
		clock.Add(4 * time.Second) // a call's time
		calls := 0
		if m, ok := ans["choices"].([]any)[0].(map[string]any)["message"].(map[string]any); ok {
			if c, ok := m["tool_calls"].([]any); ok {
				calls = len(c)
			}
		}
		mu.Lock()
		usage.Add(&u, calls)
		mu.Unlock()
		ans["usage"] = map[string]any{"prompt_tokens": u.Prompt, "completion_tokens": u.Completion,
			"prompt_tokens_details": map[string]any{"cached_tokens": u.Details.Cached, "cache_write_tokens": u.Details.CacheWrite}}
		return ans
	}
	prices := e.prices
	r := Runner{Store: s, Magpie: f.magpie(), Strategy: st.Strategy, sessions: newSessionStore(), boards: &boardCache{}, clock: clock.Now,
		Reuse: ReuseConfig{CacheTTL: ttl, Prices: &prices}}
	start := clock.Now()
	ctx := context.Background()
	events := 0
	event := func() {
		events++
		sess := fmt.Sprintf("bench-%d", events)
		s.RunID = board.RunIDs(sess)
		req, err := s.CreateRequest(p.ID, "jordanlee", cjk(rng, 14), cjk(rng, 80))
		if err == nil {
			s.Complete(p.ID, req.Number, sess, "claude", "## Done\n\n"+cjk(rng, 300)+"\n\nCommit abc1234, installed 0.3.1-dev.", board.Resolved)
		}
		s.NoteMainEvents(p.ID)
	}
	res := benchResult{Scenario: sc.Name, Strategy: st.Name, TTL: ttl}
	for i := 0; i < len(sc.Steps); {
		at := start.Add(sc.Steps[i].At)
		clock.AtLeast(at)
		during := false
		// Everything due by now goes in together, as the runner takes it.
		for ; i < len(sc.Steps) && !start.Add(sc.Steps[i].At).After(clock.Now()); i++ {
			step := sc.Steps[i]
			res.Messages++
			if step.Kind == "event" {
				event()
				continue
			}
			s.PostMain(p.ID, "jordanlee", fmt.Sprintf("(ask:%s) %s", step.Ask, cjk(rng, step.Chars)), false)
			during = during || step.During
		}
		if during {
			model.mu.Lock()
			model.onCall = func(call int) {
				event()
				mu.Lock()
				res.Messages++
				mu.Unlock()
			}
			model.mu.Unlock()
		}
		c, _ := s.Main(p.ID)
		if len(c.MainPending()) == 0 {
			continue
		}
		if err := r.answer(ctx, p.ID, c, time.Now()); err != nil {
			t.Fatalf("%s/%s: %v", sc.Name, st.Name, err)
		}
		model.mu.Lock()
		model.onCall = nil
		model.mu.Unlock()
	}
	mu.Lock()
	res.Usage = usage
	mu.Unlock()
	data, _ := os.ReadFile(UsageFile(s.MainDir(p.ID)))
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec usageRecord
		if json.Unmarshal([]byte(line), &rec) == nil {
			res.Records = append(res.Records, rec)
			res.Runs++
			if rec.Reused {
				res.Reused++
			}
		}
	}
	return res
}

// ---- the report ----

func (b benchResult) perMessage(p Prices) (prompt, all float64) {
	n := float64(max(b.Messages, 1))
	return p.PromptCost(b.Usage, b.TTL) / n, p.Cost(b.Usage, b.TTL) / n
}

func kTokens(v float64) string { return fmt.Sprintf("%.1fk", v/1000) }

// benchPrices are the owner model's prices as Magpie listed them for
// claude/claude-opus-5-5 on 2026-12-01 (/v1/models pricing: prompt $4/M,
// cache read $0.2/M, cache write $5/M, completion $20/M); the live list
// replaces them when Magpie answers.
var benchPrices = Prices{Read: 0.05, Write: 1.25, Write1h: 2, Output: 5}

func livePrices() (Prices, bool) {
	m := NewMagpie()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if m.verify(ctx) != nil {
		return Prices{}, false
	}
	if p := m.pricesFor(m.model); p != nil {
		return *p, true
	}
	return Prices{}, false
}

func TestTokenBench(t *testing.T) {
	full := os.Getenv("FENNEC_TOKEN_BENCH") != ""
	if !full && testing.Short() {
		t.Skip("short")
	}
	eventSettle = 0
	prices, source := benchPrices, "Magpie's list for claude/claude-opus-5-5 on 2026-12-01"
	if full {
		if p, ok := livePrices(); ok {
			prices, source = p, "Magpie's /v1/models now"
		}
	}
	template := t.TempDir()
	start := time.Now()
	_, p := benchBoard(t, template, 1)
	s := board.Store{Home: template, Role: "cloud"}
	r := Runner{Store: s}
	tools, _ := json.Marshal(ownerTools)
	ours := estTokens(r.systemPrompt(p.ID)) + estTokens(string(tools))
	// Measured 2026-12-01: fresh runs read 8,523 tokens of stable prefix
	// once FEN-350's tools were in; the rest is Claude Code's own.
	ccPrefix := math.Max(0, 8523-ours)
	env := benchEnv{template: template, prices: prices, ccPrefix: ccPrefix}
	t.Logf("board made in %s; our system prompt + tools ≈ %.0f tokens, Claude Code's own ≈ %.0f", time.Since(start).Round(time.Millisecond), ours, ccPrefix)

	var out strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&out, format, a...) }
	w("# Owner agent token benchmark (FEN-420)\n\n")
	w("Prices (multiples of the input price, %s): cache read %.3g, cache write %.3g (5 min) / %.3g (1 h), output %.3g. Cost = base input tokens: input + r·read + w·write (+ output·%.3g in the \"with output\" column).\n\n", source, prices.Read, prices.Write, prices.Write1h, prices.Output, prices.Output)
	w("Simulated: the real owner agent code (prompts, reuse decision, tools on a generated board of 225 threads and 350 channel messages) against a scripted model, tokens counted as Magpie's Claude Code path caches them (1-hour cache marks). Token counts are estimates (≈3.7 bytes per English token, 1 per CJK character); Claude Code's own prefix is set so a fresh conversation's stable prefix is the measured %.0f.\n\n", 8523.0)

	// Board compression on the generated board.
	compact, fullBoard := r.describeBoard(p.ID), r.describeFullBoard(p.ID)
	w("## Board in the prompt\n\n| | chars | ≈ tokens |\n|---|---:|---:|\n| before (160-char latest, done threads too) | %d | %.0f |\n| after (90-char plain latest, done threads title only) | %d | %.0f |\n\n",
		len([]rune(fullBoard)), estTokens(fullBoard), len([]rune(compact)), estTokens(compact))
	if home := os.Getenv("FENNEC_TOKEN_BENCH_BOARD"); home != "" {
		real := Runner{Store: board.Store{Home: home, Role: "cloud"}}
		if ps, err := real.Store.Projects(); err == nil {
			for _, rp := range ps {
				if want := os.Getenv("FENNEC_TOKEN_BENCH_PROJECT"); want != "" && rp.ID != want {
					continue
				}
				a, b := real.describeFullBoard(rp.ID), real.describeBoard(rp.ID)
				w("Real board %s: before %d chars (≈%.0f tokens), after %d chars (≈%.0f tokens), %.0f%% less.", rp.Key, len([]rune(a)), estTokens(a), len([]rune(b)), estTokens(b), 100*(1-estTokens(b)/estTokens(a)))
				if c, err := real.Store.Main(rp.ID); err == nil && len(c.Messages) > 0 {
					last := c.Messages[len(c.Messages)-1:]
					old := Runner{Store: real.Store, Strategy: Strategy{OldPrefix: true, FullBoard: true}}
					po, pn := old.firstPromptIn(rp.ID, c, last), real.firstPromptIn(rp.ID, c, last)
					w(" A fresh first message there (D): before ≈%.0f tokens, after ≈%.0f.", estTokens(po), estTokens(pn))
				}
				w("\n\n")
			}
		}
	}

	scenarios := benchScenarios(t, !full)
	strategies := benchStrategies
	if !full {
		strategies = []benchStrategy{benchStrategies[0], benchStrategies[4], benchStrategies[5]}
	}
	results := map[string]map[string]benchResult{}
	w("## Per message (1-hour cache, as Claude Code writes it through Magpie)\n\n")
	for _, sc := range scenarios {
		results[sc.Name] = map[string]benchResult{}
		w("### %s: %s\n\n", sc.Name, sc.About)
		w("| strategy | runs (reused) | calls | tool calls | input | cache read | cache write | output | cost | with output | vs baseline |\n|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		var base float64
		for _, st := range strategies {
			res := env.run(t, sc, st, time.Hour)
			results[sc.Name][st.Name] = res
			n := float64(max(res.Messages, 1))
			pc, all := res.perMessage(prices)
			if base == 0 {
				base = pc
			}
			u := res.Usage
			w("| %s | %d (%d) | %.1f | %.1f | %.0f | %s | %s | %s | **%s** | %s | %+.0f%% |\n", st.Name, res.Runs, res.Reused,
				float64(u.Calls)/n, float64(u.ToolCalls)/n, float64(u.Input)/n, kTokens(float64(u.CacheRead)/n), kTokens(float64(u.CacheWrite)/n),
				kTokens(float64(u.Output)/n), kTokens(pc), kTokens(all), 100*(pc/base-1))
		}
		w("\n")
	}

	if full {
		w("## 5-minute vs 1-hour cache (all three savings; baseline for reference)\n\n")
		w("A 1-hour write costs %.3g× input, a 5-minute one %.3g×. Claude Code through Magpie writes 1-hour marks; this asks what a 5-minute cache would cost.\n\n", prices.Write1h, prices.Write)
		w("| scenario | strategy | 5 min: cost/message | 1 h: cost/message | better |\n|---|---|---:|---:|---|\n")
		for _, name := range []string{"sparse", "burst", "replay"} {
			var sc *scenario
			for i := range scenarios {
				if scenarios[i].Name == name {
					sc = &scenarios[i]
				}
			}
			if sc == nil {
				continue
			}
			for _, st := range []benchStrategy{benchStrategies[0], benchStrategies[4]} {
				short := env.run(t, *sc, st, 5*time.Minute)
				long := results[name][st.Name]
				a, _ := short.perMessage(prices)
				b, _ := long.perMessage(prices)
				better := "1 h"
				if a < b {
					better = "5 min"
				}
				w("| %s | %s | %s | %s | %s |\n", name, st.Name, kTokens(a), kTokens(b), better)
			}
		}
		w("\n")
	}

	// Break-even.
	w("## When to start fresh: C*\n\n")
	w("reuse ≈ w·m + n·r·C, fresh ≈ r·S + w·D + (n−1)·r·(S+D); reuse is cheaper while C < C* = (r·S + w·D + (n−1)·r·(S+D) − w·m) / (n·r) and the cache is warm. (The request's form, fresh ≈ r·S + w·D + n·r·F, also charges the first fresh call a read of F, though it reads only S, and leaves the tool results out of fresh while counting them in d; they are written either way, so they cancel and m is only the new turn's message.)\n\n")
	wr := prices.Write1h
	bench, real := measuredInputs(results, ledgerRuns(os.Getenv("FENNEC_TOKEN_BENCH_LEDGER")))
	sets := []inputs{bench}
	if real.S.p50 > 0 {
		sets = []inputs{real, bench}
	}
	var turn Turn
	var cstar float64
	for i, in := range sets {
		t := Turn{S: in.S.p50, D: in.D.p50, M: in.M.p50, N: in.N.p50}
		c := prices.BreakEven(t, wr)
		if i == 0 {
			turn, cstar = t, c
		}
		w("%s (p10 / median / p90): S %s, D %s, m %s, n %s.\n\n", in.From, in.S, in.D, in.M, in.N)
		w("**C\\* = %s tokens** at the medians (w = %.3g, the 1-hour write; r = %.3g). Range %s (D p10, m p90, n p90) to %s (D p90, m p10, n p10). With the request's example prices (r 0.1, w 1.25): %s.\n\n", kTokens(c), wr, prices.Read,
			kTokens(prices.BreakEven(Turn{S: in.S.p50, D: in.D.p10, M: in.M.p90, N: in.N.p90}, wr)), kTokens(prices.BreakEven(Turn{S: in.S.p50, D: in.D.p90, M: in.M.p10, N: in.N.p10}, wr)),
			kTokens(Prices{Read: 0.1, Write: 1.25, Write1h: 1.25}.BreakEven(t, 1.25)))
	}
	w("Cost of one turn's prompt against C (base input tokens; fresh doesn't depend on C):\n\n| C | reuse (warm) | reuse (cache expired) | fresh | cheaper |\n|---:|---:|---:|---:|---|\n")
	for _, c := range []float64{10e3, 20e3, 40e3, 60e3, 80e3, 100e3, 120e3, 150e3, 200e3, 250e3, 300e3, 400e3} {
		t := turn
		t.C = c
		warm, cold, fresh := prices.ReuseCost(t, wr), prices.ColdReuseCost(t, wr), prices.FreshCost(t, wr)
		mark := "reuse"
		if warm >= fresh {
			mark = "fresh"
		}
		w("| %s | %.0f | %.0f | %.0f | %s |\n", kTokens(c), warm, cold, fresh, mark)
	}
	w("\n%s\n", asciiCurve(prices, turn, wr, cstar))
	w("Starting fresh at the first turn past C* is optimal, not just a rule of thumb: a turn's reuse cost n·r·C + w·m only grows with C, and C only grows while the conversation goes on, so once reuse costs more than fresh it costs more on every later turn too; waiting never pays back. Once the cache has expired, reuse writes all of C again (w·C, above fresh for any C > D), so then the turn always starts fresh.\n\n")
	w("A fixed cap stays only as a safety limit for answer quality (default %d tokens, FENNEC_OWNER_MAX_CONTEXT): it decides only where C* is above it.\n\n", defaultMaxContext)

	if ledger := os.Getenv("FENNEC_TOKEN_BENCH_LEDGER"); ledger != "" {
		w("## Measured: the owner agent's calls in Magpie's usage log\n\n%s\n", ledgerReport(ledger, prices))
	}
	report := out.String()
	fmt.Println(report)
	if path := os.Getenv("FENNEC_TOKEN_BENCH_OUT"); path != "" {
		os.WriteFile(path, []byte(report), 0644)
	}
	// The check: everything together costs less than before, on every
	// scenario, and never more than reuse or the board alone.
	for _, sc := range scenarios {
		base, _ := results[sc.Name][benchStrategies[0].Name].perMessage(prices)
		all, _ := results[sc.Name][benchStrategies[4].Name].perMessage(prices)
		if all >= base {
			t.Errorf("%s: all three savings cost %.0f per message, baseline %.0f", sc.Name, all, base)
		}
	}
}

// asciiCurve draws reuse and fresh cost against C.
func asciiCurve(p Prices, t Turn, w, cstar float64) string {
	const cols, rows = 60, 12
	maxC := math.Max(2*cstar, 100e3)
	top := 0.0
	for i := 0; i <= cols; i++ {
		t.C = maxC * float64(i) / cols
		top = math.Max(top, math.Max(p.ReuseCost(t, w), p.FreshCost(t, w)))
	}
	grid := make([][]rune, rows)
	for i := range grid {
		grid[i] = []rune(strings.Repeat(" ", cols+1))
	}
	for i := 0; i <= cols; i++ {
		t.C = maxC * float64(i) / cols
		y := func(v float64) int { return rows - 1 - int(math.Round(v/top*float64(rows-1))) }
		grid[y(p.FreshCost(t, w))][i] = '-'
		grid[y(p.ReuseCost(t, w))][i] = '*'
	}
	x := int(cstar / maxC * cols)
	if x >= 0 && x <= cols {
		for r := range grid {
			if grid[r][x] == ' ' {
				grid[r][x] = '|'
			}
		}
	}
	var b strings.Builder
	b.WriteString("```\ncost per turn (base tokens), * reuse (warm), - fresh, | C*\n")
	for i, row := range grid {
		label := "      "
		if i == 0 {
			label = fmt.Sprintf("%5.0fk", top/1000)
		} else if i == rows-1 {
			label = "     0"
		}
		b.WriteString(label + " " + string(row) + "\n")
	}
	fmt.Fprintf(&b, "       0%sC = %s\n```\n", strings.Repeat(" ", cols-12), kTokens(maxC))
	return b.String()
}

// ---- measured inputs ----

type dist struct{ p10, p50, p90 float64 }

func (d dist) String() string {
	if d.p50 < 100 {
		return fmt.Sprintf("%.1f / %.1f / %.1f", d.p10, d.p50, d.p90)
	}
	return fmt.Sprintf("%s / %s / %s", kTokens(d.p10), kTokens(d.p50), kTokens(d.p90))
}

func distOf(v []float64) dist {
	if len(v) == 0 {
		return dist{}
	}
	sort.Float64s(v)
	at := func(q float64) float64 { return v[min(len(v)-1, int(q*float64(len(v))))] }
	return dist{at(0.1), at(0.5), at(0.9)}
}

type inputs struct {
	From       string
	S, D, M, N dist
}

// measuredInputs are the reuse decision's inputs: from the benchmark's
// fresh runs with FEN-420's prompts and its reused turns, and from the
// real runs in Magpie's log (S, D, n; m from the benchmark, as the log has
// no reused turns from before FEN-420).
func measuredInputs(results map[string]map[string]benchResult, ledger []ledgerRun) (bench, real inputs) {
	var s, d, m, n []float64
	for _, byStrategy := range results {
		for name, res := range byStrategy {
			for _, rec := range res.Records {
				if rec.Reused && name == benchStrategies[4].Name {
					m = append(m, float64(rec.Message))
				}
				if !rec.Reused && rec.Prefix > 0 && name == benchStrategies[5].Name {
					s = append(s, float64(rec.Prefix))
					d = append(d, float64(rec.Dynamic))
					n = append(n, float64(rec.Calls.Calls)/float64(max(rec.Turns, 1)))
				}
			}
		}
	}
	bench = inputs{"Benchmark, FEN-420 prompts", distOf(s), distOf(d), distOf(m), distOf(n)}
	var rs, rd, rn []float64
	for _, l := range ledger {
		if l.Prefix > 0 && l.Session == "" {
			rs = append(rs, float64(l.Prefix))
			rd = append(rd, float64(l.Dynamic))
			rn = append(rn, float64(l.Calls))
		}
	}
	real = inputs{fmt.Sprintf("Real owner agent runs before FEN-420 (%d in Magpie's log; m from the benchmark)", len(rs)), distOf(rs), distOf(rd), bench.M, distOf(rn)}
	return bench, real
}

// ledgerRun is one owner agent run in Magpie's usage log.
type ledgerRun struct {
	At              time.Time
	Session         string
	Calls           int
	Prefix, Dynamic int // first call's read and write, when it began fresh
	Usage           Calls
}

// ledgerRuns reads the owner agent's calls from Magpie's usage.jsonl and
// groups them in runs: by X-Magpie-Session since FEN-420; before it, a
// call that read less than the call before it held began a fresh
// conversation (a fresh one reads only the stable prefix).
func ledgerRuns(path string) []ledgerRun {
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var runs []ledgerRun
	var prevHeld float64
	var prevSession string
	var prevAt time.Time
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.Contains(line, `"claude/claude-opus-5-5"`) || !strings.Contains(line, "chat/completions") {
			continue
		}
		var c struct {
			T          time.Time `json:"t"`
			Agent      string    `json:"agent"`
			Session    string    `json:"session"`
			In         int       `json:"in"`
			Out        int       `json:"out"`
			CacheRead  int       `json:"cache_read"`
			CacheWrite int       `json:"cache_write"`
			Status     int       `json:"status"`
		}
		if json.Unmarshal([]byte(line), &c) != nil || c.Status != 200 || c.Agent != "Go-http-client" {
			continue
		}
		// Since FEN-420 the session names the project; the live benchmark's
		// scratch project is left out.
		if c.Session != "" && (!strings.HasPrefix(c.Session, "fennec-owner/") || strings.HasPrefix(c.Session, "fennec-owner/fennec-bench-")) {
			continue
		}
		held := float64(c.In + c.CacheRead + c.CacheWrite)
		fresh := float64(c.CacheRead) < 0.8*prevHeld || c.T.Sub(prevAt) > time.Hour || len(runs) == 0
		if c.Session != "" {
			fresh = c.Session != prevSession || c.T.Sub(prevAt) > 30*time.Second && float64(c.CacheRead) >= 0.8*prevHeld
		}
		if fresh {
			r := ledgerRun{At: c.T, Session: c.Session}
			if c.Session == "" || c.Session != prevSession {
				r.Prefix, r.Dynamic = c.CacheRead, c.CacheWrite+c.In
			}
			runs = append(runs, r)
		}
		r := &runs[len(runs)-1]
		r.Calls++
		r.Usage.Calls++
		r.Usage.Input += c.In
		r.Usage.CacheRead += c.CacheRead
		r.Usage.CacheWrite += c.CacheWrite
		r.Usage.Output += c.Out
		prevHeld, prevSession, prevAt = held, c.Session, c.T
	}
	return runs
}

func ledgerReport(path string, p Prices) string {
	runs := ledgerRuns(path)
	if len(runs) == 0 {
		return "No owner agent calls found in " + path + ".\n"
	}
	var b strings.Builder
	type agg struct {
		runs  int
		usage Calls
		from  time.Time
		to    time.Time
	}
	groups := map[string]*agg{}
	for _, r := range runs {
		key := "before FEN-420 (no session header)"
		if r.Session != "" {
			key = "after FEN-420"
		}
		g := groups[key]
		if g == nil {
			g = &agg{from: r.At}
			groups[key] = g
		}
		g.runs++
		g.usage = g.usage.Plus(r.Usage)
		g.to = r.At
	}
	b.WriteString("| | runs | calls/run | read/run | write/run | output/run | cost/run (1 h writes) | with output |\n|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, key := range []string{"before FEN-420 (no session header)", "after FEN-420"} {
		g := groups[key]
		if g == nil {
			continue
		}
		n := float64(g.runs)
		u := g.usage
		fmt.Fprintf(&b, "| %s, %s to %s | %d | %.1f | %s | %s | %s | **%s** | %s |\n", key, g.from.Format("01-02 15:04"), g.to.Format("01-02 15:04"), g.runs,
			float64(u.Calls)/n, kTokens(float64(u.CacheRead)/n), kTokens(float64(u.CacheWrite)/n), kTokens(float64(u.Output)/n),
			kTokens(p.PromptCost(u, time.Hour)/n), kTokens(p.Cost(u, time.Hour)/n))
	}
	b.WriteString("\nA run here is one owner agent conversation turn sequence as the log shows it (before FEN-420: from a fresh conversation to the next; after: by session). Per channel message the numbers are close to per run: the runner batches messages that come together.\n")
	return b.String()
}

// TestTokenBenchLive runs a burst against the real Magpie (FENNEC_TOKEN_BENCH_LIVE=1):
// the real model on the generated board, the old way and with FEN-420's
// savings, real usage. It spends real tokens (about 25k base tokens a
// message before FEN-420) and takes a few minutes.
func TestTokenBenchLive(t *testing.T) {
	if os.Getenv("FENNEC_TOKEN_BENCH_LIVE") == "" {
		t.Skip("set FENNEC_TOKEN_BENCH_LIVE=1 to call the real Magpie")
	}
	n, gap := 6, 30*time.Second
	fmt.Sscan(os.Getenv("FENNEC_TOKEN_BENCH_LIVE_MESSAGES"), &n)
	if d, err := time.ParseDuration(os.Getenv("FENNEC_TOKEN_BENCH_LIVE_GAP")); err == nil {
		gap = d
	}
	questions := []string{
		"What is waiting for my review right now?",
		"File a thread: the sidebar jumps to the top when a new thread arrives. It should keep its scroll position.",
		"thanks",
		"What did FB-210 find? Short answer please.",
		"Did we talk about the scroll position before? Check the history.",
		"ok, anything failed today?",
		"Which threads are still working?",
		"Remind me what FB-215 is about.",
	}
	eventSettle = 0
	template := t.TempDir()
	benchBoard(t, template, 1)
	if _, ok := livePrices(); !ok {
		t.Skip("Magpie is not answering on " + MagpieURL)
	}
	// FEN-485: each owner model with FEN-420's savings (the old way too
	// with FENNEC_TOKEN_BENCH_LIVE_OLD=1), pinned to it. Base tokens are
	// a model's own input price, so models compare in dollars (Magpie's
	// list prices, what the tokens would cost on the API) and in tokens.
	models := OwnerModels
	if v := os.Getenv("FENNEC_TOKEN_BENCH_MODELS"); v != "" {
		models = strings.Split(v, ",")
	}
	strategies := []benchStrategy{benchStrategies[4]}
	if os.Getenv("FENNEC_TOKEN_BENCH_LIVE_OLD") != "" {
		strategies = []benchStrategy{benchStrategies[0], benchStrategies[4]}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "# Live: %d messages %s apart, real Magpie\n\n| model | strategy | runs (reused) | calls/msg | prompt/msg | read/msg | write/msg | output/msg | cost/msg | $/msg | s/msg |\n|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n", n, gap)
	for _, model := range models {
		for _, st := range strategies {
			home := t.TempDir()
			copyTree(t, template, home)
			s := board.Store{Home: home, Role: "cloud"}
			ps, _ := s.Projects()
			p := ps[0]
			m := NewMagpie()
			m.models, m.model = []string{model}, model
			r := Runner{Store: s, Magpie: m, Strategy: st.Strategy, sessions: newSessionStore(), boards: &boardCache{}, Reuse: ReuseConfig{}}
			var busy time.Duration
			for i := 0; i < n; i++ {
				if i > 0 {
					time.Sleep(gap)
				}
				s.PostMain(p.ID, "jordanlee", questions[i%len(questions)], false)
				c, _ := s.Main(p.ID)
				began := time.Now()
				if err := r.answer(context.Background(), p.ID, c, time.Now()); err != nil {
					t.Fatalf("%s %s: %v", model, st.Name, err)
				}
				busy += time.Since(began)
			}
			recs := readUsage(t, s, p.ID)
			var u Calls
			reused := 0
			for _, rec := range recs {
				u = u.Plus(rec.Calls)
				if rec.Reused {
					reused++
				}
				if rec.Model != model {
					t.Errorf("%s: a run went on %s", model, rec.Model)
				}
				t.Logf("%s %s: reused=%v %s calls=%d input=%d read=%d write=%d out=%d", model, st.Name, rec.Reused, rec.Why, rec.Calls.Calls, rec.Calls.Input, rec.Calls.CacheRead, rec.Calls.CacheWrite, rec.Calls.Output)
			}
			prices := r.pricesOf(model)
			ttl := r.reuseFor(model).ttl()
			f := float64(n)
			fmt.Fprintf(&out, "| %s | %s | %d (%d) | %.1f | %s | %s | %s | %s | %s | $%.3f | %.1f |\n", model, st.Name, len(recs), reused, float64(u.Calls)/f,
				kTokens(float64(u.Prompt())/f), kTokens(float64(u.CacheRead)/f), kTokens(float64(u.CacheWrite)/f), kTokens(float64(u.Output)/f),
				kTokens(prices.Cost(u, ttl)/f), m.inputPrice(model)*prices.Cost(u, ttl)/f, busy.Seconds()/f)
		}
	}
	fmt.Println(out.String())
	if path := os.Getenv("FENNEC_TOKEN_BENCH_OUT"); path != "" {
		f, _ := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		f.WriteString("\n" + out.String())
		f.Close()
	}
}
