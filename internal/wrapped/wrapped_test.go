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

func collect(t *testing.T, home string) (Report, []byte) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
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
	if f := cardByID(r, "tokens").Footnote; f != "Input, output and cached tokens from the Claude, Codex and Grok Bot logs on this computer. Not counted: Cursor, which keeps no token counts locally." {
		t.Fatalf("footnote %q", f)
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
	r.Persona = Choose(nil, PersonaInputFrom(r))
	cards := buildCards(r)
	ids := []string{"opening", "words", "crew", "rhythm", "persona"}
	for i, c := range cards {
		if c.ID != ids[i] {
			t.Fatalf("card %d is %s", i, c.ID)
		}
	}
	// words: tie on words goes to codex; crew: tie on messages, grok has more sessions.
	if cards[0].Speaker != "fennec" || len(cards[0].Vars) != 0 || cards[1].Speaker != "codex" || cards[2].Speaker != "grok" || cards[3].Speaker != "codex" || cards[4].Speaker != "crew" {
		t.Fatalf("speakers %v %v %v %v", cards[1].Speaker, cards[2].Speaker, cards[3].Speaker, cards[4].Speaker)
	}
	// The speaker quotes its own words, not the total.
	if cards[1].Lines[0] != `Codex says... "You never stop typing."` || cards[1].Lines[1] != "5 words to me. That's about 0 tweets." || cards[1].Vars["words"] != 5 {
		t.Fatalf("words lines %q", cards[1].Lines)
	}
	if cards[2].Lines[0] != `Grok Bot says... "You run a whole crew."` {
		t.Fatalf("crew line %q", cards[2].Lines)
	}
	// Two regular agents, the tiny one does not count: no studio_head, and no vote happened.
	if r.Persona.Persona == "studio_head" || cards[4].Lines[0] != "Your crew agrees." {
		t.Fatalf("persona %+v %q", r.Persona, cards[4].Lines)
	}
	if empty := buildCards(Report{Agents: map[string]Stats{}}); empty[1].Speaker != "fennec" || empty[2].Speaker != "fennec" || empty[3].Speaker != "fennec" {
		t.Fatal("empty speakers")
	}
}

func TestCrewSignatureAndGuests(t *testing.T) {
	r := Report{Agents: map[string]Stats{"codex": {Events: 3, BusiestHour: 14, Sessions: 3, MessagesFromMe: 10}, "claude": {Sessions: 5, MessagesFromMe: 30, LongestBackAndForth: 7}, "cursor": {Sessions: 1, MessagesFromMe: 1}}}
	rows := buildCards(r)[2].Vars["rows"].([]map[string]any)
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

func TestTweetsRounding(t *testing.T) {
	for words, want := range map[int]int{0: 0, 14460: 299, 24: 0, 25: 1, 72: 1, 73: 2} {
		if got := Tweets(words); got != want {
			t.Errorf("Tweets(%d) = %d, want %d", words, got, want)
		}
	}
}

func TestDaypartEdges(t *testing.T) {
	for hour, want := range map[int]string{4: "night", 5: "morning", 11: "morning", 12: "afternoon", 16: "afternoon", 17: "evening", 20: "evening", 21: "night", 0: "night"} {
		if got := Daypart(hour); got != want {
			t.Errorf("Daypart(%d) = %s, want %s", hour, got, want)
		}
	}
}

func TestEveryPersonaReachable(t *testing.T) {
	inputs := map[string]PersonaInput{
		"studio_head":     {Agents: 3},
		"night_owl":       {Agents: 2, Events: 10, NightEvents: 4},
		"early_bird":      {Agents: 2, Events: 10, MorningEvents: 4},
		"weekend_warrior": {Agents: 2, Events: 100, WeekendEvents: 35},
		"deep_diver":      {Agents: 2, Sessions: 2, Messages: 40, LongestFocusMinutes: 240},
		"rapid_iterator":  {Agents: 2, Sessions: 50, Messages: 100},
		"storyteller":     {Agents: 2, Sessions: 1, Messages: 2, Words: 120},
		"marathoner":      {Agents: 2, Sessions: 1, Messages: 10, ActiveDays: 100},
		"loyal_maestro":   {Agents: 1},
		"steady_builder":  {Agents: 2},
	}
	if len(inputs) != len(Personas) {
		t.Fatal("persona list changed")
	}
	for want, in := range inputs {
		if got := Choose(nil, in); got.Persona != want || got.Art != want || got.Fallback {
			t.Errorf("%s: got %+v", want, got)
		}
	}
	for _, p := range Personas {
		if ValidateChoice(PersonaChoice{p.ID, p.Praise}) != nil {
			t.Errorf("%s template praise is invalid", p.ID)
		}
	}
}

type fakePicker struct {
	c   PersonaChoice
	err error
}

func (f fakePicker) Pick(PersonaInput) (PersonaChoice, error) { return f.c, f.err }

func TestValidatorFallsBack(t *testing.T) {
	in := PersonaInput{Agents: 1}
	if got := Choose(fakePicker{c: PersonaChoice{"night_owl", "Moonlight suits you."}}, in); got.Persona != "night_owl" || got.Fallback || got.Praise != "Moonlight suits you." {
		t.Fatalf("valid choice %+v", got)
	}
	for _, bad := range []PersonaChoice{{"night_owl", "You wrote 3 times."}, {"night_owl", strings.Repeat("a", 121)}, {"wizard", "Magic."}, {"night_owl", "two\nlines"}, {"night_owl", ""}} {
		got := Choose(fakePicker{c: bad}, in)
		if got.Persona != "loyal_maestro" || !got.Fallback || got.Praise != persona("loyal_maestro").Praise {
			t.Errorf("%q: %+v", bad, got)
		}
	}
	if got := Choose(fakePicker{err: os.ErrNotExist}, in); !got.Fallback || got.Persona != "loyal_maestro" {
		t.Fatalf("error %+v", got)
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
	out := string(first)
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
	if len(r.Agents) != 0 || len(r.Cards) != 5 || r.Persona.Persona != "steady_builder" || !json.Valid(data) {
		t.Fatalf("empty report %s", data)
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

func TestPersonaOverrideVisible(t *testing.T) {
	got := Choose(fakePicker{c: PersonaChoice{"deep_diver", "Patience is your superpower."}}, PersonaInput{Agents: 3})
	if got.Persona != "deep_diver" || got.Deterministic != "studio_head" || !got.Overridden || got.Source != "agents" {
		t.Fatalf("override %+v", got)
	}
	if d := Choose(nil, PersonaInput{Agents: 3}); d.Overridden || d.Source != "deterministic" || d.Deterministic != "studio_head" {
		t.Fatalf("deterministic %+v", d)
	}
	if f := Choose(fakePicker{c: PersonaChoice{"wizard", "x"}}, PersonaInput{Agents: 3}); f.Overridden || f.Source != "fallback" {
		t.Fatalf("fallback %+v", f)
	}
}

func TestPastedLines(t *testing.T) {
	r, _ := collect(t, fixtureHome(t))
	if err := r.ApplyPasted(map[string]string{"wizard": "x"}); err == nil {
		t.Fatal("unknown agent accepted")
	}
	if err := r.ApplyPasted(map[string]string{"pi": "  Keeps the plan honest.  ", "kimi": "Read it 3 times.", "codex": "Ships with you every afternoon."}); err != nil {
		t.Fatal(err)
	}
	want := []PastedLine{{"codex", "Ships with you every afternoon.", "user_pasted", ""}, {"pi", "Keeps the plan honest.", "user_pasted", ""}, {"kimi", "", "template", "line must not contain numbers"}}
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
	// pi has no local data but a valid line; kimi's line failed, so it is skipped.
	if strings.Join(agents, ",") != "claude,codex,cursor,grok,pi" {
		t.Fatalf("rows %v", agents)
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
	if strings.Join(ids, ",") != "opening,tokens,words,crew,rhythm,persona" {
		t.Fatalf("order %v", ids)
	}
	tc := cardByID(r, "tokens")
	if tc.Lines[1] != "2,740 tokens." || tc.Vars["total"] != int64(2740) || tc.Footnote != "Input, output and cached tokens from the Claude, Codex and Pi logs on this computer." {
		t.Fatalf("tokens card %+v", tc)
	}
	_, again := collect(t, home)
	if !bytes.Equal(data, again) {
		t.Fatal("not deterministic")
	}

	// Moving the ID in CardOrder moves the card.
	defer func(old []string) { CardOrder = old }(CardOrder)
	CardOrder = []string{"tokens", "opening", "words", "crew", "rhythm", "persona"}
	if r, _ := collect(t, home); r.Cards[0].ID != "tokens" {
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
