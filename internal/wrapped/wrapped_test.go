package wrapped

import (
	"bytes"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

// Every fixture below is synthetic.
var loc = time.FixedZone("fixture", -8*3600)

func at(text string) string {
	t, err := time.ParseInLocation("2006-01-02 15:04", text, loc)
	if err != nil {
		panic(err)
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func write(t *testing.T, file string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func claudeUser(uuid, when, text string) string {
	return `{"type":"user","uuid":"` + uuid + `","timestamp":"` + at(when) + `","message":{"role":"user","content":"` + text + `"}}`
}

func claudeReply(uuid, id, when string) string {
	return `{"type":"assistant","uuid":"` + uuid + `","timestamp":"` + at(when) + `","message":{"id":"` + id + `","model":"claude-fixture-1","content":[{"type":"text","text":"zebra reply"}],"usage":{"input_tokens":10,"output_tokens":5,"cache_read_input_tokens":3,"cache_creation_input_tokens":2}}}`
}

func codexLine(kind, when, payload string) string {
	return `{"type":"` + kind + `","timestamp":"` + at(when) + `","payload":` + payload + `}`
}

func codexUser(when, text string) string {
	return codexLine("response_item", when, `{"type":"message","role":"user","content":[{"type":"input_text","text":"`+text+`"}]}`)
}

func codexTokens(when string, input, cached, output int) string {
	b, _ := json.Marshal(map[string]any{"type": "token_count", "info": map[string]any{"total_token_usage": map[string]int{
		"input_tokens": input, "cached_input_tokens": cached, "output_tokens": output, "total_tokens": input + output}}})
	return codexLine("event_msg", when, string(b))
}

// fixtureHome writes one home with all four agents.
func fixtureHome(t *testing.T) string {
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/secretproject/sess-aaaa.jsonl"),
		claudeUser("u1", "2026-03-02 09:00", "alpha bravo charlie"),
		claudeReply("a1", "msg_1", "2026-03-02 09:10"),
		claudeReply("a2", "msg_1", "2026-03-02 09:10"), // same message, another block
		claudeUser("u2", "2026-03-02 09:50", "delta echo"),
		claudeUser("u3", "2025-12-31 23:59", "last year words"),
	)
	// A resumed conversation repeats an earlier record.
	write(t, filepath.Join(home, ".claude/projects/secretproject/sess-bbbb.jsonl"), claudeUser("u1", "2026-03-02 09:00", "alpha bravo charlie"))
	write(t, filepath.Join(home, ".codex/sessions/2026/05/06/rollout-cccc.jsonl"),
		codexLine("turn_context", "2026-05-06 14:00", `{"model":"gpt-fixture"}`),
		codexUser("2026-05-06 14:00", "foxtrot golf hotel india"),
		codexTokens("2026-05-06 14:05", 100, 40, 20),
		codexTokens("2026-05-06 14:06", 100, 40, 20), // repeated total adds nothing
		codexLine("turn_context", "2026-05-06 14:10", `{"model":"gpt-fixture-mini"}`),
		codexTokens("2026-05-06 14:20", 150, 50, 30),
	)
	grok := filepath.Join(home, ".grok/sessions/%2Fhidden%2Fpath/grok-dddd")
	write(t, filepath.Join(grok, "summary.json"), `{"info":{"id":"grok-dddd","cwd":"/hidden/path"},"session_summary":"secret title","created_at":"`+at("2026-07-04 22:00")+`","updated_at":"`+at("2026-07-04 22:20")+`","current_model_id":"grok-fixture"}`)
	write(t, filepath.Join(grok, "chat_history.jsonl"), `{"role":"user","content":"juliet kilo"}`, `{"role":"assistant","content":"lima reply"}`)
	write(t, filepath.Join(grok, "usage.json"), `{"input_tokens":7,"output_tokens":3}`)
	sub := filepath.Join(home, ".grok/sessions/x/grok-eeee")
	write(t, filepath.Join(sub, "summary.json"), `{"created_at":"`+at("2026-07-04 22:00")+`","session_kind":"subagent"}`)
	cursorStore(t, home, map[string]string{
		"composerData:comp-1":          `{"composerId":"comp-1","createdAt":1}`,
		"composerData:comp-sub":        `{"composerId":"comp-sub","createdAt":1,"subagentInfo":{"parent":"comp-1"}}`,
		"bubbleId:comp-1:b1":           `{"type":1,"createdAt":"` + at("2026-11-04 16:00") + `","text":"mike november oscar papa"}`,
		"bubbleId:comp-1:b2":           `{"type":2,"createdAt":"` + at("2026-11-04 16:05") + `","text":"quebec reply"}`,
		"bubbleId:comp-1:b3":           `{"type":2,"createdAt":"` + at("2026-11-04 16:06") + `"}`,
		"bubbleId:comp-sub:b4":         `{"type":1,"createdAt":"` + at("2026-11-04 16:07") + `","text":"subagent task"}`,
		"secret:fixture-should-ignore": `{"value":"nope"}`,
	})
	return home
}

func cursorStore(t *testing.T, home string, rows map[string]string) {
	file := filepath.Join(home, cursorStores[0])
	os.MkdirAll(filepath.Dir(file), 0700)
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: file}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE cursorDiskKV (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB)"); err != nil {
		t.Fatal(err)
	}
	for k, v := range rows {
		if _, err = db.Exec("INSERT INTO cursorDiskKV VALUES (?, ?)", k, []byte(v)); err != nil {
			t.Fatal(err)
		}
	}
}

// isolateAgentHomes clears the agent home overrides Collect reads besides
// home. Left set, they add the test machine's real history to the fixture,
// and its records from the current year shift the totals.
func isolateAgentHomes(t *testing.T) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("GROK_HOME", "")
	t.Setenv("CURSOR_CONFIG_DIR", "")
}

func collect(t *testing.T, home string) (Report, []byte) {
	isolateAgentHomes(t)
	r := Collect(home, Options{Year: 2026, Location: loc})
	data, err := Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	return r, data
}

func TestAgentsParsed(t *testing.T) {
	r, _ := collect(t, fixtureHome(t))
	c := r.Agents["claude"]
	if c.Sessions != 1 || c.MessagesFromMe != 2 || c.WordsFromMe != 5 || c.FirstDate != "2026-03-02" || c.BusiestMonth != "March" {
		t.Fatalf("claude %+v", c)
	}
	if got := c.TokensByModel["claude-fixture-1"]; got != (Tokens{Input: 10, Output: 5, CacheRead: 3, CacheWrite: 2, Total: 20}) {
		t.Fatalf("claude tokens %+v", got)
	}
	x := r.Agents["codex"]
	if x.MessagesFromMe != 1 || x.WordsFromMe != 4 || x.BusiestHour != 14 {
		t.Fatalf("codex %+v", x)
	}
	if got := x.TokensByModel["gpt-fixture"]; got != (Tokens{Input: 60, CacheRead: 40, Output: 20, Total: 120}) {
		t.Fatalf("codex tokens %+v", got)
	}
	if got := x.TokensByModel["gpt-fixture-mini"]; got != (Tokens{Input: 40, CacheRead: 10, Output: 10, Total: 60}) {
		t.Fatalf("codex delta tokens %+v", got)
	}
	g := r.Agents["grok"]
	if g.Sessions != 1 || g.MessagesFromMe != 1 || g.WordsFromMe != 2 || g.Events != 2 || g.LongestFocusMinutes != 20 || g.TokensByModel["grok-fixture"].Total != 10 {
		t.Fatalf("grok %+v", g)
	}
	u := r.Agents["cursor"]
	if u.Sessions != 1 || u.MessagesFromMe != 1 || u.WordsFromMe != 4 || u.Events != 3 || u.LongestBackAndForth != 2 || u.BusiestWeekday != "Wednesday" {
		t.Fatalf("cursor %+v", u)
	}
	if !slices.Equal(u.Unavailable, []string{"tokens", "models", "folder", "token_spread", "signals.error_turns", "signals.tool_timeouts"}) || u.TokensByModel != nil || u.Tokens != nil {
		t.Fatalf("cursor unavailable %+v", u)
	}
	// Cursor records no tokens, so the total is Claude, Codex and Grok only.
	if r.Total.Tokens == nil || *r.Total.Tokens != (Tokens{Input: 117, Output: 38, CacheRead: 53, CacheWrite: 2, Total: 210}) {
		t.Fatalf("total tokens %+v", r.Total.Tokens)
	}
	if f := cardByID(r, "tokens").Footnote; f != TokensFootnoteAtLeast {
		t.Fatalf("footnote %q", f)
	}
	// Cursor has sessions but no token counts: the headline is a lower
	// bound, and Cursor is a row marked not tracked, with no number.
	tc := cardByID(r, "tokens")
	rows := tc.Vars["rows"].([]map[string]any)
	last := rows[len(rows)-1]
	if tc.Lines[1] != "at least 210 tokens." || len(tc.Lines) != 4 || tc.Lines[2] != "\u2248 left-pad \u00d7 2.1" || tc.Vars["at_least"] != true ||
		last["agent"] != "cursor" || last["untracked"] != true || last["line"] != "not tracked locally" || len(rows) != 4 || rows[0]["part_pct"] == nil || last["part_pct"] != nil {
		t.Fatalf("lower bound %q %+v", tc.Lines, tc.Vars)
	}
	if cardByID(r, "opening").ID != "" || OpeningButton != "Unwrap my year \u2192" || OpeningPrivacy != "Only counts from your local history. Nothing uploaded, no model calls." ||
		OpeningDetailsLabel != "\u25b8 Details" || OpeningDetails != "Only stats are used to build your Year with Agents: how many sessions, messages and active days, plus tokens and model names where available. Your words are never kept or uploaded." ||
		OpeningSources(SourceNames()) != "Reads local history from Claude Code, Codex, Cursor and 5 more" {
		t.Fatalf("opening is a card, or its cover copy changed: %q %q %q", OpeningButton, OpeningPrivacy, OpeningSources(SourceNames()))
	}
	for _, agent := range Agents {
		if AgentHistoryPath(agent, "darwin") == "" || AgentHistoryPath(agent, "linux") == "" {
			t.Fatalf("missing history path for %s", agent)
		}
		if !slices.Contains(SourceNames(), AgentNames[agent]) {
			t.Fatalf("SourceNames lacks %s: %q", AgentNames[agent], SourceNames())
		}
	}
	// Models: split by tokens per model; Cursor's fixture records none and is named on the by-agent card.
	mc := cardByID(r, "models")
	if mc.Lines[0] != "Your most-used model" || mc.Lines[1] != "Claude Fixture 1" || mc.Lines[2] != "You tried 4 models this year." {
		t.Fatalf("models card %+v", mc)
	}
	ba := cardByID(r, "models_by_agent")
	if ba.ID != "" {
		t.Fatalf("by-agent card needs three days of model records, got %+v", ba)
	}
	if r.Total.WordsFromMe != 15 || r.Total.Sessions != 4 || r.Total.ActiveDays != 4 {
		t.Fatalf("total %+v", r.Total)
	}
}

func TestYearFilterUsesLocalZone(t *testing.T) {
	home := t.TempDir()
	// 2025-12-31 23:30 local is already 2026 in UTC.
	write(t, filepath.Join(home, ".claude/projects/p/s.jsonl"), claudeUser("u1", "2025-12-31 23:30", "one two"), claudeUser("u2", "2026-01-01 00:30", "three"))
	r := Collect(home, Options{Year: 2025, Location: loc})
	if r.Agents["claude"].WordsFromMe != 2 {
		t.Fatalf("2025 %+v", r.Agents["claude"])
	}
	r = Collect(home, Options{Year: 2026, Location: loc})
	if r.Agents["claude"].WordsFromMe != 1 || r.Agents["claude"].FirstDate != "2026-01-01" {
		t.Fatalf("2026 %+v", r.Agents["claude"])
	}
}

func ms(text string) int64 { t, _ := time.Parse(time.RFC3339Nano, at(text)); return t.UnixMilli() }

func TestFocusGapRule(t *testing.T) {
	s := summarize([]session{{times: []int64{ms("2026-02-02 10:00"), ms("2026-02-02 10:30"), ms("2026-02-02 11:00"), ms("2026-02-02 11:31"), ms("2026-02-02 11:41")}}}, loc)
	// 10:00-11:00 is one stretch (gaps of exactly 30 minutes keep it); 11:31 starts another.
	if s.LongestFocusMinutes != 60 || s.TotalRunMinutes != 70 {
		t.Fatalf("focus %d total %d", s.LongestFocusMinutes, s.TotalRunMinutes)
	}
}

func TestBusiestTiesGoEarliest(t *testing.T) {
	s := summarize([]session{{times: []int64{ms("2026-03-07 15:00"), ms("2026-01-04 09:00")}}}, loc)
	if s.BusiestHour != 9 || s.BusiestWeekday != "Sunday" || s.BusiestMonth != "January" {
		t.Fatalf("ties %+v", s)
	}
}

func TestSpeakersAndTies(t *testing.T) {
	r := Report{Agents: map[string]Stats{
		"codex":  {WordsFromMe: 5, Events: 9, MessagesFromMe: 20, Sessions: 3},
		"grok":   {WordsFromMe: 5, Events: 9, MessagesFromMe: 20, Sessions: 4},
		"claude": {WordsFromMe: 1, Events: 1, MessagesFromMe: 1, Sessions: 1},
	}}
	r.Total.WordsFromMe = 11
	r.Persona = Choose(PersonaInputFrom(r))
	cards := buildCards(r)
	ids := []string{"words", "crew", "rhythm", "persona", "advice"}
	if len(cards) != len(ids) {
		t.Fatalf("%d cards", len(cards))
	}
	for i, c := range cards {
		if c.ID != ids[i] {
			t.Fatalf("card %d is %s", i, c.ID)
		}
	}
	// words: tie on words goes to codex; crew: tie on messages, grok has more sessions.
	if cards[0].Speaker != "codex" || cards[1].Speaker != "grok" || cards[2].Speaker != "codex" || cards[3].Speaker != "crew" {
		t.Fatalf("speakers %v %v %v %v", cards[0].Speaker, cards[1].Speaker, cards[2].Speaker, cards[3].Speaker)
	}
	// The speaker quotes its own words, not the total.
	if cards[0].Lines[0] != `Codex says... "`+WordsHeadlineBrief+`"` || cards[0].Lines[1] != "5 words to me." || cards[0].Lines[2] != "That's the start of a great short story." || cards[0].Vars["words"] != 5 {
		t.Fatalf("words lines %q", cards[0].Lines)
	}
	solo := IsSolo(r)
	if cards[1].Lines[0] != `Grok CLI says... "`+soloPick(solo, crewHeadline, soloHeadline)+`"` {
		t.Fatalf("crew line %q", cards[1].Lines)
	}
	// The persona footnote is fixed.
	if cards[3].Footnote != soloPick(solo, crewAgrees, soloAgrees) || cards[3].Lines[0] != "You're the "+r.Persona.Title {
		t.Fatalf("persona %+v %q", r.Persona, cards[3].Lines)
	}
	if empty := buildCards(Report{Agents: map[string]Stats{}}); empty[0].Speaker != "fennec" || empty[1].Speaker != "fennec" || empty[2].Speaker != "fennec" {
		t.Fatal("empty speakers")
	}
}

func TestCrewSignatureAndGuests(t *testing.T) {
	r := Report{Agents: map[string]Stats{"codex": {Events: 3, BusiestHour: 14, Sessions: 3, MessagesFromMe: 10}, "claude": {Sessions: 5, MessagesFromMe: 30, LongestBackAndForth: 7}, "cursor": {Sessions: 1, MessagesFromMe: 1}}}
	rows := cardByIDIn(buildCards(r), "crew").Vars["rows"].([]map[string]any)
	if len(rows) != 3 || rows[0]["agent"] != "claude" || rows[0]["stat"] != "longest_back_and_forth" || rows[1]["stat"] != "busiest_hour_local" || rows[1]["line"] != "Your 2 PM partner" {
		t.Fatalf("rows %v", rows)
	}
	if g := rows[2]; g["agent"] != "cursor" || g["guest"] != true || g["role"] != "Guest star" || g["stat"] != nil {
		t.Fatalf("guest row %v", g)
	}
	if Regular(Stats{Sessions: 3, MessagesFromMe: 9}) || Regular(Stats{Sessions: 2, MessagesFromMe: 50}) || !Regular(Stats{Sessions: 3, MessagesFromMe: 10}) {
		t.Fatal("threshold")
	}
}

func TestCrewOrderTieBreakAndCap(t *testing.T) {
	// 7 agents: rank by sessions desc, tie-break by messages desc, then stable name order; drop past 5.
	r := Report{Agents: map[string]Stats{
		"pi":      {Sessions: 2, MessagesFromMe: 5},                          // #6 (dropped)
		"kimi":    {Sessions: 1, MessagesFromMe: 2},                          // #7 (dropped)
		"grok":    {Sessions: 10, MessagesFromMe: 40, Events: 10},            // #4 (ties grokbot on sessions & msgs; "Grok Bot" < "Grok CLI")
		"grokbot": {Sessions: 10, MessagesFromMe: 40, Events: 10},            // #3
		"codex":   {Sessions: 10, MessagesFromMe: 60, Events: 10},            // #2 (ties on sessions; more msgs)
		"cursor":  {Sessions: 20, MessagesFromMe: 30, Events: 20},            // #1 (most sessions, even with fewer msgs than codex)
		"claude":  {Sessions: 5, MessagesFromMe: 15, LongestBackAndForth: 6}, // #5
	}}
	crew := cardByIDIn(buildCards(r), "crew")
	rows := crew.Vars["rows"].([]map[string]any)
	var got []string
	for _, row := range rows {
		got = append(got, row["agent"].(string))
	}
	want := []string{"cursor", "codex", "grokbot", "grok", "claude"}
	if !slices.Equal(got, want) {
		t.Fatalf("crew rows = %v, want %v", got, want)
	}
	// Headline speaker matches the top agent in the crew list.
	if crew.Speaker != "cursor" || crew.Lines[0] != `Cursor says... "You run a whole crew."` {
		t.Fatalf("crew speaker=%q lines=%q", crew.Speaker, crew.Lines)
	}
	// CrewSize still counts every agent with data, not just the 5 shown on the card.
	if CrewSize(r) != 7 {
		t.Fatalf("CrewSize = %d, want 7", CrewSize(r))
	}

	// Tie on sessions and messages: top agent and headline follow stable name order ("Grok Bot" before "Grok CLI").
	tied := Report{Agents: map[string]Stats{
		"grok":    {Sessions: 8, MessagesFromMe: 25},
		"grokbot": {Sessions: 8, MessagesFromMe: 25},
	}}
	tiedCrew := cardByIDIn(buildCards(tied), "crew")
	tiedRows := tiedCrew.Vars["rows"].([]map[string]any)
	if len(tiedRows) != 2 || tiedRows[0]["agent"] != "grokbot" || tiedRows[1]["agent"] != "grok" {
		t.Fatalf("tied rows = %v", tiedRows)
	}
	if tiedCrew.Speaker != "grokbot" || tiedCrew.Lines[0] != `Grok Bot says... "You run a whole crew."` {
		t.Fatalf("tied speaker=%q lines=%q", tiedCrew.Speaker, tiedCrew.Lines)
	}

	// Pasted-only agents sink below local agents and are dropped when 5 local agents already fill the card.
	r.Pasted = []PastedLine{{Agent: "agy", Line: "Keeps plans sharp.", Source: "user_pasted"}}
	withPasted := cardByIDIn(buildCards(r), "crew").Vars["rows"].([]map[string]any)
	if len(withPasted) != MaxCrewRows {
		t.Fatalf("with pasted len = %d, want %d", len(withPasted), MaxCrewRows)
	}
	for _, row := range withPasted {
		if row["agent"] == "agy" {
			t.Fatalf("pasted-only agent should be dropped past top 5: %v", withPasted)
		}
	}
}

func TestPiKimiAgy(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".pi/agent/sessions/--fixture--/one.jsonl"),
		`{"type":"session","id":"pi-one","timestamp":"`+at("2026-04-01 08:00")+`"}`,
		`{"type":"message","timestamp":"`+at("2026-04-01 08:00")+`","message":{"role":"user","content":[{"type":"text","text":"romeo sierra"}]}}`)
	kimi := filepath.Join(home, ".kimi-code/sessions/bucket/session_one/agents")
	user := func(ms int64, text string) string {
		return `{"type":"context.append_message","agentId":"main","message":{"role":"user","content":[{"type":"text","text":"` + text + `"}],"origin":{"kind":"user"}},"time":` + strconv.FormatInt(ms, 10) + `}`
	}
	write(t, filepath.Join(kimi, "main/wire.jsonl"), user(ms("2026-05-01 09:00"), "tango uniform victor"))
	write(t, filepath.Join(kimi, "helper/wire.jsonl"), user(ms("2026-05-01 09:00"), "subagent words"))
	write(t, filepath.Join(home, ".gemini/antigravity-cli/brain/conv/.system_generated/logs/transcript_full.jsonl"),
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"`+at("2026-06-01 10:00")+`","content":"<USER_REQUEST>\nwhiskey\n</USER_REQUEST>"}`)
	r, data := collect(t, home)
	for agent, want := range map[string][2]int{"pi": {1, 2}, "kimi": {1, 3}, "agy": {1, 1}} {
		s := r.Agents[agent]
		if s.MessagesFromMe != want[0] || s.WordsFromMe != want[1] || s.Sessions != 1 {
			t.Errorf("%s %+v", agent, s)
		}
	}
	if strings.Contains(string(data), "romeo") || strings.Contains(string(data), "fixture") {
		t.Fatal("content in output")
	}
}

func TestBookLines(t *testing.T) {
	book := " \U0001F4D6"
	for words, want := range map[int]string{16535: "16,535 words = more than The Little Prince" + book,
		106232: "106,232 words = more than The Hobbit" + book, 190712: "190,712 words = more than Dune" + book, 187239: "187,239 words = more than The Hobbit" + book,
		481103 * 3: "1,443,309 words = more than 3 times The Lord of the Rings" + book, 94188: "94,188 words = more than twice The Great Gatsby" + book,
		481103 * 17:   "8,178,751 words = more than 17 times The Lord of the Rings" + book,
		481103 * 30:   "14,433,090 words = more than 30 times The Lord of the Rings" + book,
		481103 * 1234: "593,681,102 words = more than 1,234 times The Lord of the Rings" + book} {
		if got := WordEquation(words).String(); got != want {
			t.Errorf("WordEquation(%d) = %q, want %q", words, got, want)
		}
	}
}

func TestTokenEquivalences(t *testing.T) {
	// Sample 306.8 million total: the Britannica about 5.2 times; a stack about 61 m, about 12 giraffes.
	user := int64(306825216)
	if got, ref, _ := TokenEquation(user, true); got != (Equation{"\u2265 306,825,216 tokens", "\u2248", "the Encyclopaedia Britannica \u00d7 5.2"}) ||
		ref.Tagline != "All 32 volumes, cover to cover." {
		t.Fatalf("britannica %+v", got)
	}
	if got, _, _ := TokenEquation(user, false); got.Left != "306,825,216 tokens" {
		t.Fatalf("plain %q", got.Left)
	}
	if m := StackMeters(user); m < 61.3 || m > 61.4 || StackLine(user) != "Printed out, that's a stack about 12 giraffes tall." {
		t.Fatalf("stack %v %q", m, StackLine(user))
	}
	for k, want := range map[float64]string{0.2: "0.2", 1: "1", 2.46: "2.5", 9.94: "9.9", 9.96: "10", 204.55: "205", 12345.6: "12,346"} {
		if got := Multiple(k); got != want {
			t.Errorf("Multiple(%v) = %q, want %q", k, got, want)
		}
	}
	// Selection at synthetic totals: the largest reference at two times or more.
	for tokens, want := range map[int64]string{1_000: "left-pad \u00d7 10", 50_000: "the Bee Movie script \u00d7 4.2", 1_000_000: "a floppy disk \u00d7 2.8",
		50_000_000: "Apollo 11 flight software \u00d7 33", 2_000_000_000: "the Linux kernel source \u00d7 5", 180_000_000: "the Encyclopaedia Britannica \u00d7 3.1", 20_000_000_000: "all of English Wikipedia \u00d7 3", 3_000_000: "Apollo 11 flight software \u00d7 2",
		2_999_999: "the complete works of Shakespeare \u00d7 2.5", 199: "left-pad \u00d7 2", 150: "left-pad \u00d7 1.5"} {
		if got, _, ok := TokenEquation(tokens, false); !ok || got.Right != want {
			t.Errorf("%d tokens: %q, want %q", tokens, got.Right, want)
		}
	}
	if _, _, ok := TokenEquation(9, false); ok {
		t.Fatal("nine tokens got a comparison")
	}
	// Landmarks: the tallest reached at least twice; under two coffee mugs, no line.
	for tokens, want := range map[int64]string{1_000: "", 999_999: "", 1_000_000: "Printed out, that's a stack about 2 coffee mugs tall.",
		50_000_000: "Printed out, that's a stack about 2 giraffes tall.", 2_000_000_000: "Printed out, that's a stack about 4.3 Statues of Liberty tall.",
		17_000_000: "Printed out, that's a stack about 2 people tall.", 8_280_000_000: "Printed out, that's a stack about 2 Burj Khalifas tall."} {
		if got := StackLine(tokens); got != want {
			t.Errorf("StackLine(%d) = %q, want %q", tokens, got, want)
		}
	}
	for _, r := range TokenRefs {
		if r.Tagline == "" || r.Tokens <= 0 {
			t.Errorf("%s incomplete", r.ID)
		}
	}
	// Tiny totals show no comparison.
	if c, _ := tokensCard(Report{Agents: map[string]Stats{"codex": {Tokens: &Tokens{Total: 9}}}, Total: Stats{Tokens: &Tokens{Total: 9}}}); len(c.Lines) != 2 {
		t.Fatalf("tiny %q", c.Lines)
	}
	c, _ := tokensCard(Report{Agents: map[string]Stats{"codex": {Tokens: &Tokens{Total: 50000}}}, Total: Stats{Tokens: &Tokens{Total: 50000}}})
	if len(c.Lines) != 4 || c.Lines[2] != "\u2248 the Bee Movie script \u00d7 4.2" || c.Vars["stack_line"] != nil || c.Vars["compare_ref"] != "bee_movie" {
		t.Fatalf("small %q", c.Lines)
	}
}

func TestDaypartEdges(t *testing.T) {
	for hour, want := range map[int]string{5: "night", 6: "morning", 11: "morning", 12: "afternoon", 16: "afternoon", 17: "evening", 18: "evening", 19: "night", 0: "night"} {
		if got := Daypart(hour); got != want {
			t.Errorf("Daypart(%d) = %s, want %s", hour, got, want)
		}
	}
}

func TestDeterministicAndPrivate(t *testing.T) {
	home := fixtureHome(t)
	_, first := collect(t, home)
	_, second := collect(t, home)
	if !bytes.Equal(first, second) {
		t.Fatal("output differs between runs")
	}
	if !json.Valid(first) {
		t.Fatal("invalid JSON")
	}
	// "message_share" is a fixed schema key of the crew breakdown, not user
	// text; drop it so the "share" check still catches share copy or links.
	out := strings.ReplaceAll(string(first), `"message_share"`, "")
	for _, leak := range []string{"alpha", "bravo", "juliet", "mike", "zebra", "quebec", "secret", "hidden", "sess-", "rollout-", "grok-dddd", "comp-1", "msg_1", "subagent task", home, "%", "pull_request", "share"} {
		if strings.Contains(out, leak) {
			t.Errorf("output contains %q", leak)
		}
	}
	if strings.Contains(out, "/") {
		t.Error("output contains a path separator")
	}
}

func TestMissingHomes(t *testing.T) {
	r, data := collect(t, t.TempDir())
	if len(r.Agents) != 0 || len(r.Cards) != 5 || r.Persona.Persona != "sprinter" || len(r.Highlights) != 0 || !json.Valid(data) {
		t.Fatalf("empty report %s", data)
	}
	for _, c := range r.Cards {
		if c.ID == "notes" {
			t.Fatal("empty year must omit the greeting card")
		}
	}
}

func zstWrite(t *testing.T, file string, lines ...string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(file), 0700)
	enc, _ := zstd.NewWriter(nil)
	data := enc.EncodeAll([]byte(strings.Join(lines, "\n")+"\n"), nil)
	enc.Close()
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCodexArchivedCompressedAndDeduped(t *testing.T) {
	home := t.TempDir()
	meta := func(id string) string {
		return codexLine("session_meta", "2026-09-01 10:00", `{"id":"`+id+`","cwd":"/fixture"}`)
	}
	one := []string{meta("conv-one"), codexUser("2026-09-01 10:00", "one two"), codexTokens("2026-09-01 10:01", 10, 0, 5)}
	// Live copy (nested year/month/day, plain) and an archived .zst copy of the same conversation with one more message.
	write(t, filepath.Join(home, ".codex/sessions/2026/09/01/rollout-one.jsonl"), one...)
	zstWrite(t, filepath.Join(home, ".codex/archived_sessions/rollout-one.jsonl.zst"), append(one, codexUser("2026-09-01 10:05", "three"))...)
	// A compressed rollout nested in sessions, and one without session_meta.
	zstWrite(t, filepath.Join(home, ".codex/sessions/2026/10/02/rollout-two.jsonl.zst"), meta("conv-two"), codexUser("2026-10-02 11:00", "four five six"))
	write(t, filepath.Join(home, ".codex/archived_sessions/2026/11/rollout-three.jsonl"), codexUser("2026-11-03 12:00", "seven"))
	r, data := collect(t, home)
	c := r.Agents["codex"]
	if c.Sessions != 3 || c.MessagesFromMe != 4 || c.WordsFromMe != 7 || c.FirstDate != "2026-09-01" || c.LastDate != "2026-11-03" || c.ActiveDays != 3 {
		t.Fatalf("codex %+v", c)
	}
	if got := c.TokensByModel["unknown"]; got.Total != 15 {
		t.Fatalf("tokens counted once: %+v", c.TokensByModel)
	}
	if strings.Contains(string(data), "conv-") {
		t.Fatal("session id in output")
	}
}

func TestPastedLines(t *testing.T) {
	r, _ := collect(t, fixtureHome(t))
	if err := r.ApplyPasted(map[string]string{"wizard": "x"}); err == nil {
		t.Fatal("unknown agent accepted")
	}
	before := CrewSize(r)
	if err := r.ApplyPasted(map[string]string{"pi": "  Keeps the plan honest.  ", "kimi": "Read it 3 times.", "codex": "conductor | Ships with you every afternoon.", "agy": "studio_head | Old ids are gone."}); err != nil {
		t.Fatal(err)
	}
	want := []PastedLine{{"codex", "conductor", "Ships with you every afternoon.", "user_pasted", ""}, {"pi", "", "Keeps the plan honest.", "user_pasted", ""},
		{"kimi", "", "", "template", "line must not contain numbers"}, {"agy", "", "", "template", "line unknown persona"}}
	for i, p := range r.Pasted {
		if p != want[i] {
			t.Fatalf("pasted %d %+v", i, p)
		}
	}
	rows := cardByID(r, "crew").Vars["rows"].([]map[string]any)
	var agents []string
	for _, row := range rows {
		agents = append(agents, row["agent"].(string))
		if row["agent"] == "codex" && row["pasted_line"] != "Ships with you every afternoon." {
			t.Fatalf("codex row %v", row)
		}
	}
	// pi has no local data but a valid line; kimi's and agy's lines failed, so they are skipped.
	if strings.Join(agents, ",") != "claude,codex,cursor,grok,pi" {
		t.Fatalf("rows %v", agents)
	}
	// The pasted agent joins the crew count, and every card agrees with the rows.
	if CrewSize(r) != before+1 || CrewSize(r) != len(rows) || cardByID(r, "persona").Vars["agents_with_data"] != len(rows) {
		t.Fatalf("crew %d before %d rows %d", CrewSize(r), before, len(rows))
	}
	for _, bad := range []string{"", "two\nlines", strings.Repeat("a", 121), "Top 1"} {
		if ValidateLine(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func withSession(line, id string) string {
	return strings.Replace(line, `{"type":`, `{"sessionId":"`+id+`","type":`, 1)
}

// TestClaudeLocations covers every place Claude Code logs can live, the
// compressed forms, the copy rule and which user records count.
func TestClaudeLocations(t *testing.T) {
	home := t.TempDir()
	config := t.TempDir()
	// ~/.claude, nested deeper than one project directory.
	write(t, filepath.Join(home, ".claude/projects/a/b/c/s1.jsonl"), withSession(claudeUser("u1", "2026-04-01 10:00", "one two three"), "s1"))
	// A Fennec native home.
	write(t, filepath.Join(home, ".local/fennec/native/claude/projects/p/s2.jsonl"), withSession(claudeUser("u2", "2026-04-02 10:00", "four"), "s2"))
	// $CLAUDE_CONFIG_DIR, with tool results, meta, sidechain and compaction
	// records that arrive as type "user" but are not messages.
	write(t, filepath.Join(config, "projects/p/s3.jsonl"),
		withSession(claudeUser("u3", "2026-04-03 10:00", "five six"), "s3"),
		`{"sessionId":"s3","type":"user","uuid":"t1","timestamp":"`+at("2026-04-03 10:01")+`","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"x","content":"tool output words"}]}}`,
		`{"sessionId":"s3","type":"user","uuid":"t2","isMeta":true,"timestamp":"`+at("2026-04-03 10:02")+`","message":{"role":"user","content":"meta words"}}`,
		`{"sessionId":"s3","type":"user","uuid":"t3","isSidechain":true,"timestamp":"`+at("2026-04-03 10:03")+`","message":{"role":"user","content":"subagent words"}}`,
		`{"sessionId":"s3","type":"user","uuid":"t4","isCompactSummary":true,"timestamp":"`+at("2026-04-03 10:04")+`","message":{"role":"user","content":"summary words"}}`)
	// transcripts/, gzip and zstd.
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	w.Write([]byte(withSession(claudeUser("u4", "2026-04-04 10:00", "seven"), "s4") + "\n"))
	w.Close()
	write(t, filepath.Join(home, ".claude/transcripts/s4.jsonl.gz"), gz.String())
	enc, _ := zstd.NewWriter(nil)
	write(t, filepath.Join(home, ".claude/projects/p/s5.jsonl.zst"), string(enc.EncodeAll([]byte(withSession(claudeUser("u5", "2026-04-05 10:00", "eight"), "s5")+"\n"), nil)))
	// The same session copied into two homes: the longer copy wins.
	write(t, filepath.Join(home, ".claude/projects/q/s6.jsonl"), withSession(claudeUser("u6", "2026-04-06 10:00", "nine"), "s6"))
	write(t, filepath.Join(config, "projects/q/s6.jsonl"), withSession(claudeUser("u6b", "2026-04-06 10:00", "nine"), "s6"),
		withSession(claudeUser("u7", "2026-04-06 10:05", "ten eleven"), "s6"))

	t.Setenv("CLAUDE_CONFIG_DIR", config)
	r := Collect(home, Options{Year: 2026, Location: loc})
	c := r.Agents["claude"]
	if c.Sessions != 6 || c.MessagesFromMe != 7 || c.WordsFromMe != 11 || c.ActiveDays != 6 || c.FirstDate != "2026-04-01" || c.LastDate != "2026-04-06" {
		t.Fatalf("claude %+v", c)
	}
	files := claudeFiles(home)
	if len(files) != 6 || !slices.Contains(files, filepath.Join(config, "projects/q/s6.jsonl")) || slices.Contains(files, filepath.Join(home, ".claude/projects/q/s6.jsonl")) {
		t.Fatalf("files %v", files)
	}
}

func cardByID(r Report, id string) Card {
	for _, c := range r.Cards {
		if c.ID == id {
			return c
		}
	}
	return Card{}
}

// TestTokenCounting covers the token rules: Claude usage once per message
// and request, Codex running totals counted by their increase (once per
// conversation copy), Pi usage once per entry, and Cursor unavailable.
func TestTokenCounting(t *testing.T) {
	home := t.TempDir()
	usage := `"usage":{"input_tokens":100,"output_tokens":10,"cache_read_input_tokens":1000,"cache_creation_input_tokens":50}`
	reply := func(uuid, id, request string) string {
		return `{"sessionId":"c1","type":"assistant","uuid":"` + uuid + `","requestId":"` + request + `","timestamp":"` + at("2026-06-01 10:00") +
			`","message":{"id":"` + id + `","model":"claude-fixture-1","content":[{"type":"text","text":"zebra"}],` + usage + `}}`
	}
	write(t, filepath.Join(home, ".claude/projects/p/c1.jsonl"),
		withSession(claudeUser("u1", "2026-06-01 09:59", "hello there"), "c1"),
		reply("a1", "msg_1", "req_1"), reply("a2", "msg_1", "req_1"), // two blocks of one streamed message
		reply("a3", "msg_2", "req_1"), // the same request logged under another message ID
		reply("a4", "msg_3", "req_2"))
	// A resumed conversation repeats msg_3 under a new record ID.
	write(t, filepath.Join(home, ".claude/projects/p/c2.jsonl"), strings.Replace(reply("a5", "msg_3", "req_2"), `"c1"`, `"c2"`, 1))

	meta := codexLine("session_meta", "2026-06-02 10:00", `{"id":"x1","cwd":"/fixture"}`)
	rollout := []string{meta, codexLine("turn_context", "2026-06-02 10:00", `{"model":"gpt-fixture"}`),
		codexUser("2026-06-02 10:00", "go"),
		codexTokens("2026-06-02 10:01", 100, 40, 10), codexTokens("2026-06-02 10:02", 300, 140, 30),
		codexTokens("2026-06-02 10:02", 300, 140, 30), // repeated running total adds nothing
		codexTokens("2026-06-02 10:03", 50, 0, 5)}     // the counter restarted
	write(t, filepath.Join(home, ".codex/sessions/2026/06/02/rollout-x1.jsonl"), rollout...)
	write(t, filepath.Join(home, ".codex/archived_sessions/rollout-x1.jsonl"), rollout[:4]...) // a shorter archived copy

	piUsage := `{"type":"message","id":"e2","timestamp":"` + at("2026-06-03 10:01") + `","message":{"role":"assistant","model":"pi-fixture","content":[{"type":"text","text":"ok"}],"usage":{"input":7,"output":3,"cacheRead":20,"cacheWrite":5,"totalTokens":35}}}`
	write(t, filepath.Join(home, ".pi/agent/sessions/s/p1.jsonl"),
		`{"type":"message","id":"e1","timestamp":"`+at("2026-06-03 10:00")+`","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`, piUsage, piUsage)

	r, data := collect(t, home)
	if got := *r.Agents["claude"].Tokens; got != (Tokens{Input: 200, Output: 20, CacheRead: 2000, CacheWrite: 100, Total: 2320}) {
		t.Fatalf("claude %+v", got)
	}
	// 300 total (input 160 fresh + 140 cached, 30 out) then 50 more after the restart.
	if got := *r.Agents["codex"].Tokens; got != (Tokens{Input: 210, Output: 35, CacheRead: 140, Total: 385}) {
		t.Fatalf("codex %+v", got)
	}
	if got := *r.Agents["pi"].Tokens; got != (Tokens{Input: 7, Output: 3, CacheRead: 20, CacheWrite: 5, Total: 35}) {
		t.Fatalf("pi %+v", got)
	}
	if r.Total.Tokens.Total != 2320+385+35 {
		t.Fatalf("total %+v", r.Total.Tokens)
	}
	// The spread is built from the same deduplicated records.
	sp := r.TokenSpread
	if sp == nil || !slices.Equal(sp.Agents, []string{"claude", "codex", "pi"}) || sp.WithCache.Total != 2740 || sp.WithCache.Sessions != 3 ||
		sp.WithCache.Top1Tokens != 2320 || sp.WithCache.TopSessionAgent != "claude" || sp.WithCache.Top10Tokens != 2740 || sp.WithCache.Top10Percent != 100 ||
		sp.WithCache.Night != 0 || sp.WithCache.ByMonth["2026-06"].Total != 2740 || sp.WithCache.ByAgent["codex"].Total != 385 ||
		sp.WithoutCache.Total != 220+245+10 || sp.WithoutCache.ByAgent["claude"].Day != 220 {
		t.Fatalf("spread %+v", sp)
	}
	if r.Story == nil || r.Story.Months["2026-06"].Tokens != 2740 {
		t.Fatalf("story %+v", r.Story)
	}
	var ids []string
	for _, c := range r.Cards {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "tokens,words,crew,rhythm,models,persona,advice" {
		t.Fatalf("order %v", ids)
	}
	tc := cardByID(r, "tokens")
	if tc.Lines[1] != "2,740 tokens." || tc.Vars["total"] != int64(2740) || tc.Footnote != TokensFootnote || tc.Lines[2] != "\u2248 left-pad \u00d7 27" {
		t.Fatalf("tokens card %+v", tc)
	}
	_, again := collect(t, home)
	if !bytes.Equal(data, again) {
		t.Fatal("not deterministic")
	}

	// Moving the ID in CardOrder moves the card.
	defer func(old []string) { CardOrder = old }(CardOrder)
	CardOrder = []string{"words", "tokens", "crew", "rhythm", "models", "persona", "advice"}
	if r, _ := collect(t, home); r.Cards[0].ID != "words" {
		t.Fatalf("first %s", r.Cards[0].ID)
	}
}

func TestNoTokensNoCard(t *testing.T) {
	home := t.TempDir()
	write(t, filepath.Join(home, ".pi/agent/sessions/s/p1.jsonl"),
		`{"type":"message","id":"e1","timestamp":"`+at("2026-06-03 10:00")+`","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`)
	r, _ := collect(t, home)
	if r.Total.Tokens != nil || cardByID(r, "tokens").ID != "" || !slices.Contains(r.Agents["pi"].Unavailable, "tokens") {
		t.Fatalf("%+v %+v", r.Total, r.Agents["pi"])
	}
}

func TestCompact(t *testing.T) {
	for n, want := range map[int64]string{999_999: "999,999", 1_000_000: "1 million", 1_250_000: "1.3 million", 316_400_000: "316 million",
		2_449_000_000: "2.4 billion", 9_960_000_000: "10 billion", 12_345_678_901: "12 billion"} {
		if got := Compact(n); got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
}

func TestModelLabel(t *testing.T) {
	for id, want := range map[string]string{"gpt-5.6-sol": "GPT 5.6 Sol", "claude-opus-5-5": "Claude Opus 5.5", "claude-3-5-sonnet-20241022": "Claude 3.5 Sonnet",
		"grok-4.7": "Grok 4.7", "default": "Auto", "gpt-4o": "GPT 4o", "gpt-6-astra": "GPT 6 Astra"} {
		if got := ModelLabel(id); got != want {
			t.Errorf("ModelLabel(%q) = %q, want %q", id, got, want)
		}
	}
}

// TestModelsCard: an agent without per-model tokens splits by turns, the
// most-used model weighs each split by the messages sent, Auto never wins, and
// past MaxModelRows the rest are Others.
func TestModelsCard(t *testing.T) {
	r := Report{Agents: map[string]Stats{
		"codex":  {MessagesFromMe: 10, TokensByModel: map[string]Tokens{"gpt-a": {Total: 60}, "gpt-b": {Total: 40}}, Models: &ModelStats{CountedPer: "turn", Days: 3, ByModel: map[string]int{"gpt-a": 1, "gpt-b": 9}}},
		"cursor": {MessagesFromMe: 30, Models: &ModelStats{CountedPer: "turn", Days: 3, ByModel: map[string]int{"default": 50, "m1": 20, "m2": 10, "m3": 10, "m4": 5, "m5": 5}}},
		"kimi":   {MessagesFromMe: 5},
	}}
	c, ok := modelsCard(r)
	if !ok {
		t.Fatal("no card")
	}
	// m1 scores 30*0.2 = 6 against gpt-a's 10*0.6 = 6: the tie goes to the name first in order.
	if c.Vars["most_used"] != "gpt-a" || c.Lines[2] != "You tried 7 models this year." || c.Footnote != "Split by tokens where the logs count them per model, else by turns, replies or sessions. Approximate, since each agent logs and keeps history differently." {
		t.Fatalf("card %q %q %v", c.Lines, c.Footnote, c.Vars["most_used"])
	}
	if anyDigit.MatchString(c.Lines[0] + c.Footnote) {
		t.Fatal("digits in models copy")
	}
	if _, ok := c.Vars["time_periods"]; ok {
		t.Fatal("aggregate year must not show a timeline")
	}
	if _, ok := modelsCard(Report{Agents: map[string]Stats{"kimi": {}}}); ok {
		t.Fatal("card without models")
	}
	by, ok := modelsByAgentCard(r)
	if !ok {
		t.Fatal("no by-agent card")
	}
	rows := by.Vars["rows"].([]AgentModels)
	if len(rows) != 2 || rows[0].Agent != "codex" || rows[0].Split[0] != (ModelShare{"gpt-a", "GPT A", 60}) ||
		rows[1].Agent != "cursor" || rows[1].Split[0].Label != "Auto" || rows[1].Split[0].Percent != 50 ||
		len(rows[1].Split) != MaxModelRows+1 || rows[1].Split[MaxModelRows] != (ModelShare{"others", "Others", 10}) {
		t.Fatalf("rows %+v", rows)
	}
	if by.Footnote != "Each figure is within that agent. No model records: Kimi." || by.Lines[0] != AllRounderName || by.Lines[1] != AllRounderLine || by.Lines[2] != "2 agents · 7 models" {
		t.Fatalf("by-agent %q %q", by.Lines, by.Footnote)
	}
	if _, ok := modelsByAgentCard(Report{Agents: map[string]Stats{"kimi": {}}}); ok {
		t.Fatal("by-agent card without models")
	}
}

func TestModelsCardCountFormatting(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{
		{1, "You stuck with 1 model all year."},
		{17, "You tried 17 models this year."},
		{1234, "You tried 1,234 models this year."},
	} {
		byModel := make(map[string]int, tc.n)
		for i := 0; i < tc.n; i++ {
			byModel["model-"+strconv.Itoa(i)] = 1
		}
		c, ok := modelsCard(Report{Agents: map[string]Stats{
			"codex": {MessagesFromMe: 10, Models: &ModelStats{CountedPer: "turn", Days: 3, ByModel: byModel}},
		}})
		if !ok || c.Lines[2] != tc.want {
			t.Errorf("%d models: got %q (ok=%v), want %q", tc.n, c.Lines, ok, tc.want)
		}
	}
}

func TestAgentStyle(t *testing.T) {
	row := func(id string, parts ...ModelShare) AgentModels {
		return AgentModels{Agent: id, Split: parts}
	}
	m := func(id string, p float64) ModelShare { return ModelShare{Model: id, Label: id, Percent: p} }
	name, line := agentPersona([]AgentModels{row("codex", m("a", 30))})
	if name != PuristName || line != PuristLine {
		t.Fatalf("one agent, one model at 30: %s %s", name, line)
	}
	name, line = agentPersona([]AgentModels{row("codex", m("a", 70), m("b", 30))})
	if name != DeepDiverName || line != DeepDiverLine {
		t.Fatalf("one agent, two models at 30: %s %s", name, line)
	}
	name, line = agentPersona([]AgentModels{row("codex", m("a", 70), m("b", 29.9))})
	if name != PuristName || line != PuristLine {
		t.Fatalf("one agent, second model at 29.9 is not used: %s %s", name, line)
	}
	name, line = agentPersona([]AgentModels{row("codex", m("a", 80)), row("cursor", m("b", 30))})
	if name != MatchmakerName || line != MatchmakerLine {
		t.Fatalf("two loyal agents: %s %s", name, line)
	}
	name, line = agentPersona([]AgentModels{row("codex", m("a", 50), m("b", 30)), row("cursor", m("c", 100))})
	if name != MatchmakerName || line != MatchmakerLine {
		t.Fatalf("one explorer among two (exactly half): %s %s", name, line)
	}
	name, line = agentPersona([]AgentModels{row("codex", m("a", 50), m("b", 30)), row("claude", m("c", 60), m("d", 40)), row("cursor", m("e", 100))})
	if name != AllRounderName || line != AllRounderLine {
		t.Fatalf("two explorers among three: %s %s", name, line)
	}
	name, line = agentPersona([]AgentModels{row("codex", m("a", 40), m("b", 35), m("c", 25))})
	if name != DeepDiverName {
		t.Fatalf("two used, one below 30: %s", name)
	}
	if name, line = agentPersona(nil); name != "" || line != "" {
		t.Fatalf("empty: %s %s", name, line)
	}
}

func TestModelAgentDays(t *testing.T) {
	r := Report{Agents: map[string]Stats{
		"codex":  {MessagesFromMe: 10, Models: &ModelStats{Days: 3, CountedPer: "turn", ByModel: map[string]int{"gpt-a": 8, "gpt-b": 2}}},
		"cursor": {MessagesFromMe: 10, Models: &ModelStats{Days: 2, CountedPer: "turn", ByModel: map[string]int{"m1": 10}}},
		"kimi":   {MessagesFromMe: 5},
	}}
	by, ok := modelsByAgentCard(r)
	if !ok {
		t.Fatal("no card")
	}
	rows := by.Vars["rows"].([]AgentModels)
	if len(rows) != 1 || rows[0].Agent != "codex" || by.Lines[2] != "1 agent · 2 models" || by.Lines[0] != PuristName {
		t.Fatalf("counted %+v %q", rows, by.Lines)
	}
	short, _ := by.Vars["short"].([]string)
	if !slices.Equal(short, []string{"Cursor"}) || by.Vars["short_note"] != "Cursor not counted: fewer than three days of records" ||
		strings.Contains(by.Footnote, "Cursor") || !strings.Contains(by.Footnote, "No model records: Kimi.") ||
		!strings.Contains(by.Footnote, "Each figure is within that agent.") {
		t.Fatalf("footnote %q short %v note %q", by.Footnote, short, by.Vars["short_note"])
	}
	r.Agents["cursor"].Models.Days = 3
	by, _ = modelsByAgentCard(r)
	if by.Lines[2] != "2 agents · 3 models" || by.Lines[0] != MatchmakerName || len(by.Vars["rows"].([]AgentModels)) != 2 ||
		by.Vars["short_note"] != "" {
		t.Fatalf("three-day cursor should count: %q %+v", by.Lines, by.Vars["rows"])
	}
}

func TestShortNote(t *testing.T) {
	if got := shortNote(nil); got != "" {
		t.Fatalf("empty: %q", got)
	}
	if got := shortNote([]string{"Claude"}); got != "Claude not counted: fewer than three days of records" {
		t.Fatalf("one: %q", got)
	}
	if got := shortNote([]string{"Claude", "Codex"}); got != "Claude and Codex not counted: fewer than three days of records" {
		t.Fatalf("two: %q", got)
	}
}

// Two agents without local token counts both get a row and the total is a
// lower bound; with none missing there is no row, no note and no ">=".
func TestUntrackedIsGeneric(t *testing.T) {
	r := Report{Year: 2026, Agents: map[string]Stats{
		"claude": {Sessions: 4, Tokens: &Tokens{Total: 5000000}},
		"codex":  {Sessions: 3, Unavailable: []string{"tokens"}},
		"cursor": {Sessions: 2, Unavailable: []string{"tokens"}},
	}, Total: Stats{Tokens: &Tokens{Total: 5000000}}}
	c, _ := tokensCard(r)
	rows := c.Vars["rows"].([]map[string]any)
	if len(rows) != 3 || rows[1]["agent"] != "codex" || rows[1]["line"] != NotTracked || rows[2]["agent"] != "cursor" || rows[2]["untracked"] != true ||
		c.Vars["at_least"] != true || c.Lines[1] != "at least 5 million tokens." || c.Footnote != TokensFootnoteAtLeast {
		t.Fatalf("two untracked %q %+v", c.Lines, c.Vars)
	}
	r.Agents["codex"], r.Agents["cursor"] = Stats{Sessions: 3, Tokens: &Tokens{Total: 1}}, Stats{Sessions: 2, Tokens: &Tokens{Total: 1}}
	c, _ = tokensCard(r)
	if c.Vars["at_least"] != false || c.Footnote != TokensFootnote || strings.Contains(strings.Join(c.Lines, " "), "\u2265") || strings.Contains(strings.Join(c.Lines, " "), "least") ||
		len(c.Vars["rows"].([]map[string]any)) != 3 {
		t.Fatalf("none untracked %q %+v", c.Lines, c.Vars)
	}
	for _, r := range c.Vars["rows"].([]map[string]any) {
		if r["untracked"] == true {
			t.Fatal("untracked row without a gap")
		}
	}
	if got := Untracked(Report{Agents: map[string]Stats{"pi": {Unavailable: []string{"models"}}}}, "models"); len(got) != 1 || got[0] != "pi" {
		t.Fatalf("models untracked %v", got)
	}
}

func TestAgentsMatchCollectors(t *testing.T) {
	if len(Agents) != len(collectors) {
		t.Fatalf("Agents (%d) and collectors (%d) differ: %v", len(Agents), len(collectors), Agents)
	}
	seen := map[string]bool{}
	for _, id := range Agents {
		if seen[id] {
			t.Fatalf("duplicate agent %q in Agents", id)
		}
		seen[id] = true
		if collectors[id] == nil {
			t.Fatalf("agent %q in Agents has no collector", id)
		}
	}
	for id := range collectors {
		if !seen[id] {
			t.Fatalf("collector %q missing from Agents", id)
		}
	}
}

func TestTokensCardOrderingCapAndUntrackedLast(t *testing.T) {
	// 10 agents: 7 tracked (including an exact token tie broken by sessions desc)
	// + 3 untracked (even with very high sessions, untracked must go last).
	// Cap is MaxTokenRows (8), hiding the 2 overflow agents while keeping at_least true.
	r := Report{
		Year: 2026,
		Agents: map[string]Stats{
			"kimi":    {Sessions: 200, Unavailable: []string{"tokens"}},
			"grokbot": {Sessions: 120, Unavailable: []string{"tokens"}},
			"nova":    {Sessions: 90, Unavailable: []string{"tokens"}},
			"pi":      {Sessions: 15, Tokens: &Tokens{Total: 100_000_000}},
			"claude":  {Sessions: 40, Tokens: &Tokens{Total: 500_000_000}},
			"codex":   {Sessions: 25, Tokens: &Tokens{Total: 300_000_000}},
			"cursor":  {Sessions: 50, Tokens: &Tokens{Total: 300_000_000}}, // ties codex on tokens, higher sessions
			"grok":    {Sessions: 10, Tokens: &Tokens{Total: 50_000_000}},
			"agy":     {Sessions: 8, Tokens: &Tokens{Total: 25_000_000}},
			"forge":   {Sessions: 5, Tokens: &Tokens{Total: 10_000_000}},
		},
		Total: Stats{Tokens: &Tokens{Total: 1_285_000_000}},
	}
	c, ok := tokensCard(r)
	if !ok {
		t.Fatal("expected tokens card")
	}
	rows := c.Vars["rows"].([]map[string]any)
	if len(rows) != MaxTokenRows {
		t.Fatalf("got %d rows, want cap %d", len(rows), MaxTokenRows)
	}
	gotOrder := make([]string, len(rows))
	for i, row := range rows {
		gotOrder[i] = row["agent"].(string)
	}
	wantOrder := []string{"claude", "cursor", "codex", "pi", "grok", "agy", "forge", "kimi"}
	if !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("row order = %v, want %v", gotOrder, wantOrder)
	}
	if rows[7]["untracked"] != true || rows[6]["untracked"] == true {
		t.Fatalf("expected tracked first and untracked last: %+v", rows)
	}
	if c.Vars["at_least"] != true || c.Footnote != TokensFootnoteAtLeast {
		t.Fatalf("lower-bound metadata lost: at_least=%v footnote=%q", c.Vars["at_least"], c.Footnote)
	}

	// Even when all 8 displayed rows are tracked and the untracked agents are
	// capped out at positions 9-10, at_least and the lower-bound footnote stay set.
	rAllTrackedTop8 := Report{
		Year: 2026,
		Agents: map[string]Stats{
			"claude":  {Sessions: 10, Tokens: &Tokens{Total: 800}},
			"codex":   {Sessions: 10, Tokens: &Tokens{Total: 700}},
			"cursor":  {Sessions: 10, Tokens: &Tokens{Total: 600}},
			"pi":      {Sessions: 10, Tokens: &Tokens{Total: 500}},
			"grok":    {Sessions: 10, Tokens: &Tokens{Total: 400}},
			"agy":     {Sessions: 10, Tokens: &Tokens{Total: 300}},
			"nova":    {Sessions: 10, Tokens: &Tokens{Total: 200}},
			"forge":   {Sessions: 10, Tokens: &Tokens{Total: 100}},
			"grokbot": {Sessions: 500, Unavailable: []string{"tokens"}},
			"kimi":    {Sessions: 400, Unavailable: []string{"tokens"}},
		},
		Total: Stats{Tokens: &Tokens{Total: 3600}},
	}
	c2, ok := tokensCard(rAllTrackedTop8)
	if !ok {
		t.Fatal("expected tokens card")
	}
	rows2 := c2.Vars["rows"].([]map[string]any)
	if len(rows2) != MaxTokenRows {
		t.Fatalf("got %d rows, want %d", len(rows2), MaxTokenRows)
	}
	for _, row := range rows2 {
		if row["untracked"] == true {
			t.Fatalf("untracked agent leaked into top 8 tracked: %+v", row)
		}
	}
	if c2.Vars["at_least"] != true || c2.Footnote != TokensFootnoteAtLeast {
		t.Fatalf("capped-out untracked agents must still mark total as lower bound: at_least=%v footnote=%q", c2.Vars["at_least"], c2.Footnote)
	}
}

// TestOpeningSourcesSummary covers N for the real agent list and the edge
// cases: no "and 0 more", and fewer than three agents listed whole.
func TestOpeningSourcesSummary(t *testing.T) {
	cases := []struct {
		names []string
		want  string
	}{
		{nil, ""},
		{[]string{"Claude Code"}, "Reads local history from Claude Code"},
		{[]string{"Claude Code", "Codex"}, "Reads local history from Claude Code and Codex"},
		{[]string{"Claude Code", "Codex", "Cursor"}, "Reads local history from Claude Code, Codex and Cursor"},
		{[]string{"Claude Code", "Codex", "Cursor", "Pi"}, "Reads local history from Claude Code, Codex, Cursor and 1 more"},
		{SourceNames(), "Reads local history from Claude Code, Codex, Cursor and 5 more"},
	}
	for _, c := range cases {
		got := OpeningSources(c.names)
		if got != c.want || strings.Contains(got, "and 0 more") {
			t.Errorf("OpeningSources(%q) = %q, want %q", c.names, got, c.want)
		}
	}
	if len(SourceNames()) != len(Agents) || len(SourceList("")) != len(Agents) {
		t.Error("source lists do not match Agents")
	}
	if want := " and " + strconv.Itoa(len(Agents)-3) + " more"; !strings.HasSuffix(OpeningSources(SourceNames()), want) {
		t.Errorf("N is not len(Agents)-3: %q", OpeningSources(SourceNames()))
	}
	for _, s := range []string{OpeningButton, OpeningPrivacy, OpeningDetails, OpeningSources(SourceNames())} {
		if strings.Contains(strings.ToLower(s), "coding agents") || strings.Contains(strings.ToLower(s), "this mac") {
			t.Errorf("cover copy %q", s)
		}
	}
}
