package wrapped

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// longFormHome writes one Claude session whose user messages have the given
// word counts; every message is made of the same neutral word, so a count
// is exact.
func longFormHome(t *testing.T, counts ...int) string {
	t.Helper()
	home := t.TempDir()
	var lines []string
	for i, n := range counts {
		when := fmt.Sprintf("2026-03-02 %02d:%02d", 9+i/60, i%60)
		lines = append(lines, claudeUser("u"+strconv.Itoa(i), when, strings.TrimSpace(strings.Repeat("plain ", n))))
	}
	write(t, filepath.Join(home, ".claude/projects/p/sess-lf.jsonl"), lines...)
	return home
}

func cardIDs(r Report) []string {
	var ids []string
	for _, c := range r.Cards {
		ids = append(ids, c.ID)
	}
	return ids
}

func TestLongFormUnitCounter(t *testing.T) {
	for _, c := range []struct {
		text string
		want int
	}{
		{"hello world", 2},
		{"  one   two\tthree\nfour  ", 4},
		{"你好世界", 4},
		{"你好，世界", 4},            // full-width punctuation adds nothing
		{"Go语言", 3},             // one English word and two CJK characters, no space between
		{"ship the 登录 page", 5}, // 3 English words and 2 CJK characters
		{"用 Go 写一个 parser", 6},  // 1 + 1 + 3 + 1
		{"こんにちは world", 6},      // Hiragana counts per character too
		{"", 0},
		{"   ", 0},
	} {
		if got := Units(c.text); got != c.want {
			t.Errorf("Units(%q) = %d, want %d", c.text, got, c.want)
		}
		if m := classifyTyped(c.text); c.want > 0 && (m.units != c.want || m.paste || m.skip) {
			t.Errorf("classifyTyped(%q) = %+v, want %d units", c.text, m, c.want)
		}
	}
	if m := classifyTyped("   "); !m.skip {
		t.Errorf("a message with no text must be skipped, got %+v", m)
	}
}

func TestLongFormExcludesFencesAndOver2000Units(t *testing.T) {
	fenced := "please look at this\n```go\nfmt.Println(1)\n```\nthanks"
	if m := classifyTyped(fenced); !m.paste || m.units != 0 {
		t.Errorf("a message with a code fence must be dropped, got %+v", m)
	}
	if m := classifyTyped("```"); !m.paste {
		t.Errorf("a bare fence must be dropped, got %+v", m)
	}
	atLimit := strings.Repeat("w ", LongFormMaxUnits)
	if m := classifyTyped(atLimit); m.paste || m.units != LongFormMaxUnits {
		t.Errorf("2000 units are kept, got %+v", m)
	}
	over := strings.Repeat("w ", LongFormMaxUnits+1)
	if m := classifyTyped(over); !m.paste || m.units != 0 {
		t.Errorf("2001 units are dropped, got %+v", m)
	}
	overCJK := strings.Repeat("字", LongFormMaxUnits+1)
	if m := classifyTyped(overCJK); !m.paste {
		t.Errorf("2001 CJK characters are dropped, got %+v", m)
	}

	// End to end through a collector: two kept messages (3 and 5 units), a
	// fenced paste and an oversize paste. The median ignores the pastes.
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/p/sess-paste.jsonl"),
		claudeUser("u1", "2026-03-02 09:00", "one two three"),
		claudeUser("u2", "2026-03-02 09:01", "run this ```x := 1``` for me and tell me please how it went today"),
		claudeUser("u3", "2026-03-02 09:02", strings.Repeat("big ", LongFormMaxUnits+1)),
		claudeUser("u4", "2026-03-02 09:03", "one two three four five"),
	)
	r, _ := collect(t, home)
	if r.LongForm == nil || r.LongForm.Messages != 2 || r.LongForm.Pastes != 2 || r.LongForm.MedianUnits != 3 {
		t.Fatalf("LongForm = %+v, want 2 kept, 2 pastes, median 3", r.LongForm)
	}
	// The words card still counts every message.
	if got := r.Agents["claude"].MessagesFromMe; got != 4 {
		t.Errorf("messages_from_me = %d, want 4", got)
	}
}

func TestLongFormMedianThreshold(t *testing.T) {
	for _, c := range []struct {
		name   string
		counts []int
		show   bool
		median int
	}{
		{"median 40 is not shown", []int{40, 40, 40}, false, 40},
		{"median 41 is shown", []int{41, 41, 41}, true, 41},
		{"short and long around 40", []int{3, 40, 900}, false, 40},
		{"short and long around 41", []int{3, 41, 900}, true, 41},
		{"many short, one long", []int{5, 6, 7, 8, 500}, false, 7},
		{"one long message", []int{41}, true, 41},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := collect(t, longFormHome(t, c.counts...))
			if r.LongForm == nil || r.LongForm.MedianUnits != c.median {
				t.Fatalf("LongForm = %+v, want median %d", r.LongForm, c.median)
			}
			card := cardByID(r, "long_form")
			if shown := card.ID != ""; shown != c.show {
				t.Fatalf("card shown = %v, want %v (cards %v)", shown, c.show, cardIDs(r))
			}
			if !c.show {
				return
			}
			want := []string{LongFormLead, strconv.Itoa(c.median) + " " + LongFormUnit}
			if !slices.Equal(card.Lines, want) || card.Beat == nil || card.Beat.Insight != LongFormInsight || card.Footnote != LongFormFootnote || card.Vars["title_zh"] != "长文派" || card.Vars["title"] != "Long-form writer" {
				t.Errorf("card = %+v", card)
			}
			if card.Vars["median_units"] != c.median {
				t.Errorf("median_units = %v", card.Vars["median_units"])
			}
		})
	}
}

func TestLongFormCardOrderAndWordsCardUntouched(t *testing.T) {
	if i := slices.Index(CardOrder, "long_form"); i != slices.Index(CardOrder, "words")+1 {
		t.Fatalf("long_form sits at %d, want right after words: %v", i, CardOrder)
	}
	shown, _ := collect(t, longFormHome(t, 50, 60, 70))
	hidden, _ := collect(t, longFormHome(t, 5, 6, 7))
	ids := cardIDs(shown)
	if i := slices.Index(ids, "words"); i < 0 || ids[i+1] != "long_form" {
		t.Errorf("order with the card: %v", ids)
	}
	if slices.Contains(cardIDs(hidden), "long_form") {
		t.Errorf("card must be left out below the threshold: %v", cardIDs(hidden))
	}
	// The words card is driven by the total, not the median.
	if w := cardByID(shown, "words").Vars["words"]; w != 180 {
		t.Errorf("words card total = %v, want 180", w)
	}
	if w := cardByID(hidden, "words").Vars["words"]; w != 18 {
		t.Errorf("words card total = %v, want 18", w)
	}
	// Beyond the persona's talk axis, nothing else moved.
	if shown.Persona.Persona == "" || hidden.Persona.Persona == "" {
		t.Error("persona missing")
	}
}

func TestLongFormNoContentInOutput(t *testing.T) {
	typed1 := "sentinelalpha " + strings.Repeat("plain ", 40)
	typed2 := "sentinelbravo " + strings.Repeat("请", 40)
	typed3 := "sentinelcharlie " + strings.Repeat("plain ", 40)
	const paste = "sentineldelta ```secretfenced := 1```"
	for _, s := range []string{typed1, typed2, typed3} {
		if Units(s) != 41 {
			t.Fatalf("fixture has %d units", Units(s))
		}
	}
	home := t.TempDir()
	write(t, filepath.Join(home, ".claude/projects/p/sess-leak.jsonl"),
		claudeUser("u1", "2026-03-02 09:00", typed1),
		claudeUser("u2", "2026-03-02 09:01", typed2),
		claudeUser("u3", "2026-03-02 09:02", typed3),
		claudeUser("u4", "2026-03-02 09:03", paste),
	)
	r, data := collect(t, home)
	card := cardByID(r, "long_form")
	if card.ID == "" {
		t.Fatalf("card missing: %+v", r.LongForm)
	}
	cards, err := json.Marshal(r.Cards)
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"report": string(data), "cards": string(cards)} {
		for _, leak := range []string{"sentinelalpha", "sentinelbravo", "sentinelcharlie", "sentineldelta", "secretfenced", "请请请请", typed1, typed2, typed3, paste, "```"} {
			if strings.Contains(out, leak) {
				t.Errorf("%s output contains message text %q", name, leak)
			}
		}
	}
	// Only counts and card copy: the long-form block is three numbers.
	block, _ := json.Marshal(r.LongForm)
	if string(block) != `{"median_units":41,"messages":3,"pastes_excluded":1}` {
		t.Errorf("long_form block = %s", block)
	}
	var fields map[string]any
	if err := json.Unmarshal(block, &fields); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if _, ok := v.(float64); !ok {
			t.Errorf("long_form field %s is not a count: %v", k, v)
		}
	}
	// The session holds lengths only.
	for _, agent := range Agents {
		for _, s := range collectors[agent](home, func(ms int64) bool { return time.UnixMilli(ms).In(loc).Year() == 2026 }).sessions {
			if len(s.typedUnits) == 0 && s.typedPastes == 0 {
				continue
			}
			if !slices.Equal(s.typedUnits, []int{41, 41, 41}) || s.typedPastes != 1 {
				t.Errorf("%s typed = %v / %d", agent, s.typedUnits, s.typedPastes)
			}
		}
	}
}

// TestLongFormSourcesContribute names every collector that reads user text:
// the person's typed messages from each one reach the card's median, and a
// source with no user text adds nothing.
func TestLongFormSourcesContribute(t *testing.T) {
	home := fixtureHome(t)
	write(t, filepath.Join(home, ".pi/agent/sessions/--fixture--/one.jsonl"),
		`{"type":"session","id":"pi-one","timestamp":"`+at("2026-04-01 08:00")+`"}`,
		`{"type":"message","timestamp":"`+at("2026-04-01 08:00")+`","message":{"role":"user","content":[{"type":"text","text":"romeo sierra"}]}}`)
	kimi := filepath.Join(home, ".kimi-code/sessions/bucket/session_one/agents")
	write(t, filepath.Join(kimi, "main/wire.jsonl"),
		`{"type":"context.append_message","agentId":"main","message":{"role":"user","content":[{"type":"text","text":"tango uniform victor"}],"origin":{"kind":"user"}},"time":`+strconv.FormatInt(ms("2026-05-01 09:00"), 10)+`}`)
	write(t, filepath.Join(home, ".gemini/antigravity-cli/brain/conv/.system_generated/logs/transcript_full.jsonl"),
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"`+at("2026-06-01 10:00")+`","content":"<USER_REQUEST>\nwhiskey\n</USER_REQUEST>"}`)
	writeGrokBotSession(t, filepath.Join(home, ".grok"), "uuid-lf", map[string]any{
		"schemaVersion": 1, "sessionId": "uuid-lf", "createdAtMs": ms("2026-06-10 10:00"), "updatedAtMs": ms("2026-06-10 10:20"),
	}, []grokBotRow{
		{key: "agentKv:blob:04u1", value: []byte(`{"id":"m1","role":"user","content":"alpha bravo charlie"}`)},
		{key: "agentKv:blob:05a1", value: []byte(`{"id":"m2","role":"assistant","content":"reply one"}`)},
	}, false)
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/workspace/lf", cursorCLIFixture{
		id: "chat-lf", createdAt: ms("2026-04-10 14:00"), model: "claude-fixture-1",
		messages: []any{
			map[string]any{"id": "m1", "role": "user", "content": "<user_query>\nalpha bravo charlie\n</user_query>"},
			map[string]any{"id": "m2", "role": "assistant", "content": "reply"},
		},
	})
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("GROK_HOME", "")
	t.Setenv("CURSOR_CONFIG_DIR", "")
	inYear := func(ms int64) bool { return time.UnixMilli(ms).In(loc).Year() == 2026 }
	for _, agent := range Agents {
		var typed, users int
		for _, s := range collectors[agent](home, inYear).sessions {
			typed += len(s.typedUnits) + s.typedPastes
			users += s.user
		}
		if users == 0 {
			t.Errorf("%s: fixture has no user messages", agent)
		}
		if typed != users {
			t.Errorf("%s: %d typed messages measured for %d user messages", agent, typed, users)
		}
	}
}

func TestComputeLongFormCountsOnly(t *testing.T) {
	if computeLongForm(nil) != nil || computeLongForm([]session{{}}) != nil {
		t.Error("no typed messages means no long-form block")
	}
	lf := computeLongForm([]session{{typedUnits: []int{1, 90}}, {typedUnits: []int{45}, typedPastes: 2}})
	if lf == nil || lf.MedianUnits != 45 || lf.Messages != 3 || lf.Pastes != 2 {
		t.Errorf("LongForm = %+v", lf)
	}
	// Even counts use the lower middle value, so 40 and 90 is not over 40.
	lf = computeLongForm([]session{{typedUnits: []int{40, 90}}})
	if lf.MedianUnits != 40 {
		t.Errorf("even median = %d, want 40", lf.MedianUnits)
	}
	if _, ok := longFormCard(Report{LongForm: lf}); ok {
		t.Error("a median of 40 must not show the card")
	}
	if _, ok := longFormCard(Report{LongForm: &LongForm{MedianUnits: 41}}); !ok {
		t.Error("a median of 41 must show the card")
	}
	if _, ok := longFormCard(Report{}); ok {
		t.Error("no long-form block must not show the card")
	}
}

func TestLongFormCopyRules(t *testing.T) {
	copy := strings.Join([]string{LongFormTitle, LongFormTitleZH, LongFormLead, LongFormUnit, LongFormInsight, LongFormTakeaway, LongFormFootnote}, " ")
	for _, bad := range []string{"\u2014", "\u2013", " AI ", "AI.", "glow", "gradient", "shadow"} {
		if strings.Contains(copy, bad) {
			t.Errorf("card copy contains %q", bad)
		}
	}
	if LongFormTitle != "Long-form writer" || LongFormTitleZH != "长文派" {
		t.Errorf("names: %q %q", LongFormTitle, LongFormTitleZH)
	}
}
