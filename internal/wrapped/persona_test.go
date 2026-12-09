package wrapped

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestUnits(t *testing.T) {
	for text, want := range map[string]int{
		"":                                      0,
		"fix the login bug":                     4,
		"  fix,   now!  ":                       2,
		"\u4fee\u590d\u767b\u5f55\u9519\u8bef":  6, // six Han characters
		"\u8bf7\u4fee\u590d login \u9875\u9762": 6, // three Han, one word, two Han
		"\u6211\u7528Go\u5199":                  4, // Han, Han, Go, Han
		"\u4f60\u597d\uff0c\u4e16\u754c":        4, // the full-width comma adds nothing
		"\u30ed\u30b0\u30a4\u30f3\u3092\u76f4\u3057\u3066": 8, // Katakana and Hiragana
		"\ub85c\uadf8\uc778 \ubc84\uadf8":                  5, // Hangul syllables
		"\u0e41\u0e01\u0e49\u0e1a\u0e31\u0e4a\u0e01":       7, // Thai, every character of unicode.Thai
		"v2.1 \u4fee\u590d\u4e86 bug#42":                   5, // v2.1, three Han, bug#42
		"\u2014":                                           1, // punctuation alone is still a word
		"Go\u5199v2":                                       3, // Go, Han, v2
	} {
		if got := Units(text); got != want {
			t.Errorf("Units(%q) = %d, want %d", text, got, want)
		}
	}
}

func TestAxisBoundaries(t *testing.T) {
	base := PersonaInput{Messages: 10, TimedMessages: 100, AgentMessages: map[string]int{"claude": 100}}
	cases := []struct {
		name   string
		in     PersonaInput
		axis   func(PersonaInput) bool
		expect bool
	}{
		{"night at cutoff", with(base, func(p *PersonaInput) { p.NightMessages = NightShareCutoff }), PersonaInput.isNightAxis, true},
		{"night below cutoff", with(base, func(p *PersonaInput) { p.NightMessages = NightShareCutoff - 1 }), PersonaInput.isNightAxis, false},
		{"no timed messages", with(base, func(p *PersonaInput) { p.TimedMessages, p.NightMessages = 0, 0 }), PersonaInput.isNightAxis, false},
		{"squad total zero", with(base, func(p *PersonaInput) { p.AgentMessages = nil }), PersonaInput.isSquad, false},
		{"squad all zero messages", with(base, func(p *PersonaInput) { p.AgentMessages = map[string]int{"cursor": 0, "codex": 0, "claude": 0} }), PersonaInput.isSquad, false},
		{"squad 1 agent", with(base, func(p *PersonaInput) { p.AgentMessages = map[string]int{"cursor": 100} }), PersonaInput.isSquad, false},
		{"squad 2 qualifying agents", with(base, func(p *PersonaInput) { p.AgentMessages = map[string]int{"cursor": 50, "codex": 50} }), PersonaInput.isSquad, false},
		{"squad 3rd agent at 19 percent", with(base, func(p *PersonaInput) { p.AgentMessages = map[string]int{"cursor": 45, "grokbot": 36, "codex": 19} }), PersonaInput.isSquad, false},
		{"squad 3rd agent at 20 percent", with(base, func(p *PersonaInput) { p.AgentMessages = map[string]int{"cursor": 40, "grokbot": 40, "codex": 20} }), PersonaInput.isSquad, true},
		{"squad exact integer below 20 percent (20 of 101)", with(base, func(p *PersonaInput) { p.AgentMessages = map[string]int{"cursor": 41, "grokbot": 40, "codex": 20} }), PersonaInput.isSquad, false},
		{"squad exact integer at 20 percent (21 of 105)", with(base, func(p *PersonaInput) { p.AgentMessages = map[string]int{"cursor": 42, "grokbot": 42, "codex": 21} }), PersonaInput.isSquad, true},
		{"squad 4 agents 3 qualifying fixture", with(base, func(p *PersonaInput) {
			p.AgentMessages = map[string]int{"cursor": 1746, "grokbot": 1311, "codex": 796, "claude": 1}
		}), PersonaInput.isSquad, true},
		{"squad 4 qualifying agents", with(base, func(p *PersonaInput) {
			p.AgentMessages = map[string]int{"cursor": 25, "grokbot": 25, "codex": 25, "claude": 25}
		}), PersonaInput.isSquad, true},
		{"chatty at 19", with(base, func(p *PersonaInput) { p.MedianUnits = 19 }), PersonaInput.isChatty, false},
		{"chatty at 20", with(base, func(p *PersonaInput) { p.MedianUnits = 20 }), PersonaInput.isChatty, true},
		{"chatty at 21", with(base, func(p *PersonaInput) { p.MedianUnits = 21 }), PersonaInput.isChatty, true},
		{"no messages", with(base, func(p *PersonaInput) { p.Messages, p.MedianUnits = 0, 50 }), PersonaInput.isChatty, false},
	}
	for _, c := range cases {
		if got := c.axis(c.in); got != c.expect {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// The night window is 19:00 up to 06:00 local: 18:xx is day, 19:xx is night.
	loc := time.FixedZone("fixture", -8*3600)
	for _, tc := range []struct {
		hm    string
		night int
	}{
		{"18:00", 0},
		{"18:59", 0},
		{"19:00", 1},
		{"19:30", 1},
		{"05:59", 1},
		{"06:00", 0},
	} {
		at, _ := time.ParseInLocation("2006-01-02 15:04", "2026-06-01 "+tc.hm, loc)
		got := messageAxes([]session{{userTimes: []int64{at.UnixMilli()}, userUnits: []int{1}}}, loc)
		if got.TimedMessages != 1 || got.NightMessages != tc.night {
			t.Errorf("hour %s: got NightMessages=%d, want %d", tc.hm, got.NightMessages, tc.night)
		}
	}
	var times []int64
	for _, hm := range []string{"18:59", "19:00", "05:59", "06:00"} {
		at, _ := time.ParseInLocation("2006-01-02 15:04", "2026-06-01 "+hm, loc)
		times = append(times, at.UnixMilli())
	}
	in := messageAxes([]session{{userTimes: times, userUnits: []int{1, 2, 3, 4}}}, loc)
	if in.TimedMessages != 4 || in.NightMessages != 2 || in.Messages != 4 || in.MedianUnits != 2 {
		t.Fatalf("message axes %+v", in)
	}
	a := axesOf(with(base, func(p *PersonaInput) {
		p.NightMessages = 45
		p.AgentMessages = map[string]int{"cursor": 40, "grokbot": 35, "codex": 25}
		p.MedianUnits = 12
	}))
	if a.Time.Value != "night" || a.Time.NightPercent != 45 ||
		a.Crew.Value != "squad" || a.Crew.QualifyingAgents != 3 || a.Crew.MinAgents != SquadMinAgents || a.Crew.CutoffPercent != SquadAgentSharePercent ||
		a.Crew.AgentMessagePercent["cursor"] != 40 || a.Crew.AgentMessagePercent["grokbot"] != 35 || a.Crew.AgentMessagePercent["codex"] != 25 ||
		a.Talk.Value != "brief" || a.Talk.Cutoff != ChattyMedianUnits {
		t.Fatalf("axes %+v", a)
	}
}

func with(in PersonaInput, f func(*PersonaInput)) PersonaInput { f(&in); return in }

func TestEveryPersonaMapping(t *testing.T) {
	want := map[[3]bool]string{
		{false, false, false}: "sprinter", {false, false, true}: "storyteller",
		{false, true, false}: "conductor", {false, true, true}: "dungeon_master",
		{true, false, false}: "midnight_tinker", {true, false, true}: "night_philosopher",
		{true, true, false}: "dj", {true, true, true}: "vampire_lord",
	}
	names := map[string]string{"sprinter": "Sprinter", "storyteller": "Storyteller", "conductor": "Conductor", "dungeon_master": "Game Master",
		"midnight_tinker": "Midnight Tinker", "night_philosopher": "Night Philosopher", "dj": DJTitle, "vampire_lord": "Vampire Lord"}
	if len(Personas) != 8 {
		t.Fatal("persona count")
	}
	for axes, id := range want {
		in := PersonaInput{Messages: 1, TimedMessages: 10, AgentMessages: map[string]int{"cursor": 100}}
		if axes[0] {
			in.NightMessages = 10
		}
		if axes[1] {
			in.AgentMessages = map[string]int{"cursor": 40, "grokbot": 40, "codex": 20}
		}
		if axes[2] {
			in.MedianUnits = ChattyMedianUnits
		}
		got := Choose(in)
		if got.Persona != id || got.Title != names[id] || got.Art != id {
			t.Errorf("%v: %+v", axes, got)
		}
		r := Report{Persona: got, Agents: map[string]Stats{}}
		c := cardByIDIn(buildCards(r), "persona")
		if c.Lines[0] != "You're the "+names[id] || c.Vars["callsign"] != nil || c.Lines[1] != persona(id).Praise {
			t.Errorf("%s card %q", id, c.Lines)
		}
		if ValidateLine(persona(id).Praise) != nil || regexp.MustCompile(`[0-9]|\bAI\b`).MatchString(persona(id).Praise+persona(id).Title) {
			t.Errorf("%s copy", id)
		}
	}
}

func cardByIDIn(cards []Card, id string) Card {
	for _, c := range cards {
		if c.ID == id {
			return c
		}
	}
	return Card{}
}

func TestStatBars(t *testing.T) {
	a := &Axes{}
	a.Time.NightPercent, a.Time.Cutoff = 4.3, NightShareCutoff
	a.Crew.QualifyingAgents, a.Crew.MinAgents, a.Crew.CutoffPercent = 4, SquadMinAgents, SquadAgentSharePercent
	a.Crew.AgentMessagePercent = map[string]float64{"cursor": 25, "grokbot": 25, "codex": 25, "claude": 25}
	a.Talk.MedianUnits, a.Talk.Cutoff = 31, ChattyMedianUnits
	got := StatBars(a, false, true, true)
	want := []StatBar{{"time", "Day", 93, "Legendary", 93}, {"crew", "Squad", 75, "Epic", 75}, {"talk", "Chatty", 64, "Strong", 64}}
	if !slices.Equal(got, want) {
		t.Fatalf("bars %+v", got)
	}
	// Chatty cutoff (20) sits at 50 and ChattyFullUnits (60) fills to 100.
	a.Talk.MedianUnits = ChattyMedianUnits
	if got := StatBars(a, false, true, true); got[2].Fill != 50 || got[2].Marker != 50 || got[2].Trait != "Chatty" {
		t.Fatalf("chatty cutoff %+v", got[2])
	}
	a.Talk.MedianUnits = ChattyFullUnits
	if got := StatBars(a, false, true, true); got[2].Fill != 100 || got[2].Marker != 100 || got[2].Trait != "Chatty" {
		t.Fatalf("chatty full %+v", got[2])
	}
	// Full Night, pure single-agent Solo, and 0-unit Brief cap at 100 (marker at 0).
	a.Time.NightPercent, a.Talk.MedianUnits = 100, 0
	a.Crew.QualifyingAgents = 1
	a.Crew.AgentMessagePercent = map[string]float64{"cursor": 100}
	if got := StatBars(a, true, false, false); got[0].Fill != 100 || got[1].Fill != 100 || got[2].Fill != 100 || got[1].Trait != "Solo" || got[2].Trait != "Brief" || got[0].Level != "Legendary" ||
		got[0].Marker != 0 || got[1].Marker != 0 || got[2].Marker != 0 {
		t.Fatalf("full %+v", got)
	}
	// Cutoff sits at 50: 3 qualifying agents with 3rd at exactly 20%.
	a.Time.NightPercent = NightShareCutoff
	a.Crew.QualifyingAgents = 3
	a.Crew.AgentMessagePercent = map[string]float64{"cursor": 40, "grokbot": 40, "codex": 20}
	if got := StatBars(a, true, true, false); got[0].Fill != 50 || got[0].Marker != 50 || got[1].Fill != 50 || got[1].Marker != 50 {
		t.Fatalf("cutoff %+v", got)
	}
	// 5 qualifying agents (20% each) and even 3-way split (34/33/33) fill Squad toward 100.
	a.Crew.QualifyingAgents = 5
	a.Crew.AgentMessagePercent = map[string]float64{"a": 20, "b": 20, "c": 20, "d": 20, "e": 20}
	if got := StatBars(a, false, true, false); got[1].Fill != 100 || got[1].Marker != 100 {
		t.Fatalf("5-agent squad %+v", got[1])
	}
	a.Crew.QualifyingAgents = 3
	a.Crew.AgentMessagePercent = map[string]float64{"cursor": 34, "grokbot": 33, "codex": 33}
	if got := StatBars(a, false, true, false); got[1].Fill < 95 || got[1].Marker < 95 {
		t.Fatalf("even 3-way squad %+v", got[1])
	}
	// Solo with 2 agents (75/25) sits at Fill 75 / Marker 25; 3rd agent at 19% sits just left of center.
	a.Crew.QualifyingAgents = 2
	a.Crew.AgentMessagePercent = map[string]float64{"claude": 75, "cursor": 25}
	if got := StatBars(a, false, false, false); got[1].Fill != 75 || got[1].Marker != 25 {
		t.Fatalf("2-agent solo %+v", got[1])
	}
	a.Crew.AgentMessagePercent = map[string]float64{"cursor": 45, "grokbot": 36, "codex": 19}
	if got := StatBars(a, false, false, false); got[1].Fill != 51 || got[1].Marker != 49 {
		t.Fatalf("solo just below squad cutoff %+v", got[1])
	}
	// Night just past the cutoff sits just left of center; a huge median clamps Chatty to the right end.
	a.Time.NightPercent, a.Talk.MedianUnits = 37, 500
	if got := StatBars(a, true, false, true); got[0].Marker != 45 || got[2].Marker != 100 {
		t.Fatalf("sides %+v", got)
	}
	if got := StatBars(nil, true, true, true); got[0].Fill != 75 || got[0].Level != "Epic" {
		t.Fatalf("no axes %+v", got)
	}
}

var anyDigit = regexp.MustCompile(`[0-9]|\p{Nd}`)

func TestBeatsHaveNoDigits(t *testing.T) {
	var beats []Beat
	tokens := func(top10, night float64, sessions int, codexShare int64) Report {
		return Report{TokenSpread: &TokenSpread{WithCache: Spread{DayNight: DayNight{Total: 100, NightPercent: night}, Sessions: sessions, Top10Percent: top10,
			ByAgent: map[string]DayNight{"codex": {Total: codexShare}, "claude": {Total: 100 - codexShare}}}}}
	}
	for _, c := range []struct {
		r  Report
		id string
	}{
		{tokens(MarathonTopTenPercent, 0, MarathonMinSessions, 50), "marathon_sessions"},
		{tokens(MarathonTopTenPercent, 0, MarathonMinSessions-1, 50), "tokens_neutral"}, // too few sessions to judge
		{tokens(49.9, NightTokenPercent, 30, 50), "night_tokens"},
		{tokens(10, 10, 30, DominantAgentPercent), "one_agent_tokens"},
		{tokens(10, 10, 30, 79), "tokens_neutral"},
		{Report{}, "tokens_neutral"},
	} {
		b := tokensBeat(c.r)
		if b.ID != c.id {
			t.Errorf("tokens: %s, want %s", b.ID, c.id)
		}
		beats = append(beats, b)
	}
	re := func(cont, long int, units int) Report {
		return Report{Habits: &Habits{Reexplain: &Reexplain{Continuations: cont, ContinuationLongOpening: long}}, personaIn: PersonaInput{Messages: 5, MedianUnits: units}}
	}
	for _, c := range []struct {
		r  Report
		id string
	}{
		{re(20, 5, 10), "reexplaining"}, {re(20, 4, 10), "words_neutral"}, {re(4, 4, 10), "words_neutral"},
		{re(0, 0, ChattyMedianUnits), "rich_context"}, {re(0, 0, BriefMedianUnits-1), "short_asks"}, {re(0, 0, BriefMedianUnits), "words_neutral"},
	} {
		if b := wordsBeat(c.r); b.ID != c.id {
			t.Errorf("words: %s, want %s", b.ID, c.id)
		} else {
			beats = append(beats, b)
		}
	}
	crew := func(overlap, top int) Report {
		return Report{Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: overlap}, Agents: map[string]Stats{"codex": {Sessions: top}, "cursor": {Sessions: 100 - top}}}
	}
	for _, c := range []struct {
		r  Report
		id string
	}{{crew(ParallelOverlapPercent, 50), "parallel_sessions"}, {crew(10, DominantAgentPercent), "one_agent_crew"}, {crew(10, 60), "crew_neutral"}} {
		if b := crewBeat(c.r); b.ID != c.id {
			t.Errorf("crew: %s, want %s", b.ID, c.id)
		} else {
			beats = append(beats, b)
		}
	}
	rhythm := func(night, weekend, focus int) Report {
		var r Report
		r.Total.Events = 100
		r.Total.HourHistogram[23] = night
		r.Total.HourHistogram[14] = 100 - night
		r.Total.weekday = [7]int{weekend, 100 - weekend}
		r.Total.LongestFocusMinutes = focus
		return r
	}
	for _, c := range []struct {
		r  Report
		id string
	}{{rhythm(NightActivityPercent, 0, 0), "late_nights"}, {rhythm(10, WeekendActivityPercent, 0), "weekend_builds"},
		{rhythm(10, 10, LongFocusMinutes), "long_focus"}, {rhythm(10, 10, 60), "rhythm_neutral"}} {
		if b := rhythmBeat(c.r); b.ID != c.id {
			t.Errorf("rhythm: %s, want %s", b.ID, c.id)
		} else {
			beats = append(beats, b)
		}
	}
	for _, b := range beats {
		if anyDigit.MatchString(b.Insight+b.Takeaway) || regexp.MustCompile(`\bAI\b`).MatchString(b.Insight+b.Takeaway) || b.Insight == "" || b.Takeaway == "" {
			t.Errorf("beat %+v", b)
		}
	}
	// Card one's headline and subtitle hold no digits; the disclaimer uses digits
	// (5 more) and avoids AI, favorite, and em-dashes.
	for _, l := range append(append([]string{}, OpeningTitle...), OpeningLines...) {
		if anyDigit.MatchString(l) {
			t.Errorf("opening line %q", l)
		}
	}
	disclaimer := OpeningPrivacy + " " + OpeningSources(SourceNames()) + " " + OpeningDetails
	if !anyDigit.MatchString(disclaimer) || regexp.MustCompile(`(?i)\bAI\b|(?i)favou?rite|\x{2014}`).MatchString(disclaimer) {
		t.Errorf("opening disclaimer violates copy rules: %q", disclaimer)
	}
}

func TestCardOrder(t *testing.T) {
	r := Report{Agents: map[string]Stats{}, Total: Stats{Tokens: &Tokens{Total: 5}}}
	var ids []string
	for _, c := range buildCards(r) {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{"tokens", "words", "crew", "rhythm", "persona", "advice"}) {
		t.Fatalf("order %v", ids)
	}
	// The opening is the first page, not a card.
	if !slices.Equal(OpeningTitle, []string{"Your agents have", "been talking."}) || !slices.Equal(OpeningLines, []string{"About you,", "all year,", "and it's all good things..."}) {
		t.Fatalf("opening %q %q", OpeningTitle, OpeningLines)
	}
	// Nothing fired for an empty year: the advice card has only its fallback line.
	adv := cardByIDIn(buildCards(r), "advice")
	if !slices.Equal(adv.Lines, []string{"Your playbook for next year", AdviceFallback}) || len(adv.Vars["tips"].([]map[string]any)) != 0 {
		t.Fatalf("advice %q", adv.Lines)
	}
	for _, id := range []string{"tokens", "words", "crew", "rhythm"} {
		if cardByIDIn(buildCards(r), id).Beat == nil {
			t.Errorf("%s has no beat", id)
		}
	}
}

func TestParsePasted(t *testing.T) {
	for text, want := range map[string][3]string{
		"conductor | Keeps the crew moving.": {"conductor", "Keeps the crew moving.", ""},
		"  `dj` |  Night shift hero. ":       {"dj", "Night shift hero.", ""},
		"raccoon_king | Old id still works.": {"dj", "Old id still works.", ""},
		"Keeps the crew moving.":             {"", "Keeps the crew moving.", ""},
		"steady_builder | Old ids are gone.": {"", "", "unknown persona"},
		"conductor | Took 3 tries.":          {"", "", "must not contain numbers"},
		"conductor |":                        {"", "", "empty"},
	} {
		id, line, err := ParsePasted(text)
		got := [3]string{id, line, ""}
		if err != nil {
			got[2] = err.Error()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// tipsFor is the IDs of the tips that fire for r.
func tipsFor(r Report) []string {
	var ids []string
	for _, m := range adviceCard(r).Vars["tips"].([]map[string]any) {
		ids = append(ids, m["id"].(string))
	}
	return ids
}

// TestPlaybookPicksOnePerTopicAndAdvice: every topic gets a tip before any
// topic gets a second, the same advice never shows twice, and one agent
// alone is never called the dominant one.
func TestPlaybookPicksOnePerTopicAndAdvice(t *testing.T) {
	r := Report{TokenSpread: &TokenSpread{WithCache: Spread{Sessions: MarathonMinSessions, Top10Percent: MarathonTopTenPercent, DayNight: DayNight{NightPercent: NightTokenPercent,
		Total: 100}, ByAgent: map[string]DayNight{"codex": {Total: 90}, "claude": {Total: 10}}}},
		Habits:  &Habits{Reexplain: &Reexplain{Continuations: ReexplainMinSessions, ContinuationLongOpening: ReexplainMinSessions}},
		Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: ParallelOverlapPercent},
		Total:   Stats{Events: 100, LongestFocusMinutes: LongFocusMinutes}}
	r.Total.HourHistogram[23] = 100
	r.personaIn.Messages, r.personaIn.MedianUnits = 10, ChattyMedianUnits
	// Everything fires: one tip each for tokens, words, crew and rhythm, and
	// the card is full before any topic gets a second.
	if got := tipsFor(r); !slices.Equal(got, []string{"marathon_sessions", "reexplaining", "parallel_sessions", "late_nights"}) {
		t.Fatalf("one per topic: %v", got)
	}
	// With the night-token tip as the tokens pick, the rhythm slot moves past
	// late_nights, which gives the same overnight advice, to the next rhythm tip.
	r.TokenSpread.WithCache.Top10Percent = MarathonTopTenPercent - 1
	if got := tipsFor(r); !slices.Equal(got, []string{"night_tokens", "reexplaining", "parallel_sessions", "long_focus"}) {
		t.Fatalf("overnight advice once: %v", got)
	}
	// A single agent with recorded tokens is not a dominant agent.
	alone := Report{TokenSpread: &TokenSpread{WithCache: Spread{DayNight: DayNight{Total: 100}, ByAgent: map[string]DayNight{"claude": {Total: 100}}}}}
	if dominantAgent(alone) != "" || tokensBeat(alone).ID != "tokens_neutral" || len(tipsFor(alone)) != 0 {
		t.Fatalf("single agent: dominant %q, beat %s, tips %v", dominantAgent(alone), tokensBeat(alone).ID, tipsFor(alone))
	}
}

// TestTips: each tip shows only when its own trigger fires, at the exact
// threshold, with a digit-free because line; none firing gives the fallback.
func TestTips(t *testing.T) {
	for _, tip := range Tips {
		if anyDigit.MatchString(tip.Text) || tip.Rule == "" || !slices.Contains([]string{"tokens", "words", "crew", "rhythm"}, tip.Card) {
			t.Errorf("%s: bad tip", tip.ID)
		}
	}
	at := Report{TokenSpread: &TokenSpread{WithCache: Spread{Sessions: MarathonMinSessions, Top10Percent: MarathonTopTenPercent, DayNight: DayNight{NightPercent: NightTokenPercent,
		Total: 100}, ByAgent: map[string]DayNight{"codex": {Total: DominantAgentPercent}, "claude": {Total: 100 - DominantAgentPercent}}}},
		Habits: &Habits{Reexplain: &Reexplain{Continuations: ReexplainMinSessions, ContinuationLongOpening: 2}}}
	at.personaIn.Messages, at.personaIn.MedianUnits = 10, ChattyMedianUnits
	// Five tips fire at these thresholds. Tokens and words each get their
	// top tip first, spare room goes to the next ones in Tips order, and
	// rich_context is left out: reexplaining already gives its advice (keep a
	// notes file). Four fit, so the playbook never overflows the footer.
	if got := tipsFor(at); !slices.Equal(got, []string{"marathon_sessions", "night_tokens", "one_agent_tokens", "reexplaining"}) {
		t.Fatalf("at thresholds %v", got)
	}
	if n := len(tipsFor(at)); n > AdviceMaxTips {
		t.Fatalf("playbook has %d tips, max %d", n, AdviceMaxTips)
	}
	for _, m := range adviceCard(at).Vars["tips"].([]map[string]any) {
		if b := m["because"].(string); !strings.HasPrefix(b, "Because ") || anyDigit.MatchString(b) {
			t.Errorf("because %q", b)
		}
	}
	if b := adviceCard(at).Vars["tips"].([]map[string]any)[2]["because"]; b != "Because Codex handled most of the tokens your logs recorded." {
		t.Fatalf("one agent because %q", b)
	}
	var richBecause string
	for _, tip := range Tips {
		if tip.ID == "rich_context" {
			richBecause = tip.Because(at)
			break
		}
	}
	if richBecause != "Because your typical message runs past 20 words or characters." {
		t.Fatalf("rich because %q", richBecause)
	}
	// One below every threshold: nothing fires, and the fallback shows.
	below := at
	below.TokenSpread = &TokenSpread{WithCache: Spread{Sessions: MarathonMinSessions, Top10Percent: MarathonTopTenPercent - 1, DayNight: DayNight{NightPercent: NightTokenPercent - 1,
		Total: 100}, ByAgent: map[string]DayNight{"codex": {Total: DominantAgentPercent - 1}, "claude": {Total: 101 - DominantAgentPercent}}}}
	below.Habits = &Habits{Reexplain: &Reexplain{Continuations: ReexplainMinSessions, ContinuationLongOpening: 1}}
	below.personaIn.MedianUnits = ChattyMedianUnits - 1
	if got := tipsFor(below); len(got) != 0 || adviceCard(below).Lines[1] != AdviceFallback {
		t.Fatalf("below %v", got)
	}
	below.personaIn.MedianUnits = BriefMedianUnits - 1
	if got := tipsFor(below); !slices.Equal(got, []string{"short_asks"}) || adviceCard(below).Vars["tips"].([]map[string]any)[0]["because"] != "Because your typical message is under 8 words or characters." {
		t.Fatalf("short %v", got)
	}
}

// The crew and rhythm takeaways are playbook tips now, each firing at its
// own threshold and not one step below.
func TestMovedTips(t *testing.T) {
	fires := func(id string, r Report) bool {
		for _, tip := range Tips {
			if tip.ID == id {
				return tip.Fires(r)
			}
		}
		t.Fatalf("no tip %s", id)
		return false
	}
	night := Report{Total: Stats{Events: 100}}
	night.Total.HourHistogram[23] = 30
	weekend := Report{Total: Stats{Events: 100, weekday: [7]int{20, 0, 0, 0, 0, 0, 15}}}
	cases := []struct {
		id        string
		at, below Report
	}{
		{"parallel_sessions", Report{Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: ParallelOverlapPercent}}, Report{Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: ParallelOverlapPercent - 1}}},
		{"late_nights", night, Report{Total: Stats{Events: 101, HourHistogram: night.Total.HourHistogram}}},
		{"weekend_builds", weekend, Report{Total: Stats{Events: 101, weekday: weekend.Total.weekday}}},
		{"long_focus", Report{Total: Stats{LongestFocusMinutes: LongFocusMinutes}}, Report{Total: Stats{LongestFocusMinutes: LongFocusMinutes - 1}}},
	}
	for _, c := range cases {
		if !fires(c.id, c.at) || fires(c.id, c.below) {
			t.Errorf("%s threshold", c.id)
		}
	}
}

// Raccoon King is now the dj persona (DJTitle): the old ID still resolves everywhere, in
// saved JSON and in pasted lines, and never comes back out.
func TestNightDJAlias(t *testing.T) {
	if p := persona("raccoon_king"); p.ID != "dj" || p.Title != DJTitle || p.Praise != "You drop commands. Your agents drop results." || !knownPersona("raccoon_king") {
		t.Fatalf("alias %+v", p)
	}
	var got PersonaResult
	saved := `{"persona":"raccoon_king","axes":null,"title":"Raccoon King","art":"raccoon_king","praise":"Lights out, crew out. You rule the night shift."}`
	if err := json.Unmarshal([]byte(saved), &got); err != nil || got != (PersonaResult{Persona: "dj", Title: DJTitle, Art: "dj", Praise: "You drop commands. Your agents drop results."}) {
		t.Fatalf("saved result %+v %v", got, err)
	}
	var r Report
	if err := json.Unmarshal([]byte(`{"year":2026,"persona":`+saved+`}`), &r); err != nil || r.Persona.Persona != "dj" {
		t.Fatalf("saved report %+v %v", r.Persona, err)
	}
	for _, old := range []string{"raccoon_king", "night_dj", "afterhours_dj", "dj"} {
		if id, line, err := ParsePasted(old + " | Old id."); err != nil || id != "dj" || line != "Old id." {
			t.Fatalf("pasted %s: %q %q %v", old, id, line, err)
		}
	}
	if DJTitle != "Afterhours DJ" {
		t.Fatalf("title %q", DJTitle)
	}
	for _, p := range Personas {
		if strings.Contains(strings.ToLower(p.ID+p.Title+p.Praise), "raccoon") {
			t.Fatal("raccoon is back in the personas")
		}
	}
}

// The persona and its bars come from the same axes: over a grid of
// inputs, each bar's trait is the persona's side and its marker sits on
// that side of the cutoff, so a night persona never shows a day bar.
func TestBarsMatchPersona(t *testing.T) {
	crews := []map[string]int{
		nil,
		{"cursor": 100},
		{"cursor": 75, "codex": 25},
		{"cursor": 45, "grokbot": 36, "codex": 19},
		{"cursor": 40, "grokbot": 40, "codex": 20},
		{"cursor": 1746, "grokbot": 1311, "codex": 796, "claude": 1},
		{"cursor": 25, "grokbot": 25, "codex": 25, "claude": 25},
		{"a": 20, "b": 20, "c": 20, "d": 20, "e": 20},
	}
	for timed := 0; timed <= 40; timed += 8 {
		for night := 0; night <= timed; night++ {
			for _, crew := range crews {
				for _, units := range []int{0, 19, 20, 21, 90} {
					in := PersonaInput{Messages: 5, TimedMessages: timed, NightMessages: night, AgentMessages: crew, MedianUnits: units}
					res := Choose(in)
					p := persona(res.Persona)
					bars := StatBars(res.Axes, p.Night, p.Squad, p.Chatty)
					for i, side := range []bool{p.Night, p.Squad, p.Chatty} {
						ends := SpectrumEnds[bars[i].Axis]
						left := bars[i].Trait == ends[0]
						if want := map[bool]string{true: ends[0], false: ends[1]}[i == 0 == side]; bars[i].Trait != want ||
							left && bars[i].Marker > 50 || !left && bars[i].Marker < 50 {
							t.Fatalf("%+v: persona %s bar %+v", in, p.ID, bars[i])
						}
					}
				}
			}
		}
	}
}

// TestPersonalLaptopProfile verifies a synthetic 2-agent personal-laptop
// profile (75% main agent, 25% second agent by user messages, evening work
// from 19:00-21:00, and 24-unit median prompts) classifies as Night Philosopher
// (Night + Solo + Chatty) under the current cutoffs: Squad needs message share,
// cross-agent overlap, or concurrent sessions; Chatty >= 20 units.
func TestPersonalLaptopProfile(t *testing.T) {
	loc := time.FixedZone("fixture", -8*3600)
	at := func(hm string) int64 {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-06-01 "+hm, loc)
		return tm.UnixMilli()
	}
	m := func(minute int) int64 { return int64(minute) * time.Minute.Milliseconds() }

	// A single-user laptop with no concurrency stays Solo: sessions never stack.
	overlap := computeOverlap([]taggedSession{
		{"claude", session{times: []int64{m(0), m(20)}}},
		{"cursor", session{times: []int64{m(30), m(50)}}},
		{"claude", session{times: []int64{m(60), m(80)}}},
	})
	if overlap.MaxSessions != 1 || overlap.CrossAgent != 0 || overlap.Sessions != 3 {
		t.Fatalf("unexpected overlap %+v", overlap)
	}

	// 100 messages: 65 daytime (14:00), 20 evening (19:30), 15 late night (22:00);
	// all 24 units long.
	var msgTimes []int64
	var msgUnits []int
	for i := 0; i < 65; i++ {
		msgTimes = append(msgTimes, at("14:00"))
		msgUnits = append(msgUnits, 24)
	}
	for i := 0; i < 20; i++ {
		msgTimes = append(msgTimes, at("19:30"))
		msgUnits = append(msgUnits, 24)
	}
	for i := 0; i < 15; i++ {
		msgTimes = append(msgTimes, at("22:00"))
		msgUnits = append(msgUnits, 24)
	}
	r := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 75, MessagesFromMe: 75},
			"cursor": {Sessions: 25, MessagesFromMe: 25},
		},
		Overlap:   overlap,
		personaIn: messageAxes([]session{{userTimes: msgTimes, userUnits: msgUnits}}, loc),
	}
	got := Choose(PersonaInputFrom(r))
	if got.Persona != "night_philosopher" {
		t.Fatalf("persona = %s, want night_philosopher (axes: %+v)", got.Persona, got.Axes)
	}
	if got.Axes.Time.Value != "night" || got.Axes.Time.NightPercent != 35 ||
		got.Axes.Crew.Value != "solo" || got.Axes.Crew.QualifyingAgents != 2 ||
		got.Axes.Crew.AgentMessagePercent["claude"] != 75 || got.Axes.Crew.AgentMessagePercent["cursor"] != 25 ||
		got.Axes.Talk.Value != "chatty" || got.Axes.Talk.MedianUnits != 24 {
		t.Fatalf("axes = %+v", got.Axes)
	}
}

func TestSquadMessageShareRule(t *testing.T) {
	// Fixture: cursor 1746 / grokbot 1311 / codex 796 / claude 1 (total 3854) ->
	// shares 45.3 / 34.0 / 20.7 / 0.0 -> 3 qualifying agents -> Squad, even with 0 overlap.
	r := Report{
		Agents: map[string]Stats{
			"cursor":  {MessagesFromMe: 1746},
			"grokbot": {MessagesFromMe: 1311},
			"codex":   {MessagesFromMe: 796},
			"claude":  {MessagesFromMe: 1},
		},
		Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: 0},
	}
	res := Choose(PersonaInputFrom(r))
	if res.Axes.Crew.Value != "squad" || res.Axes.Crew.QualifyingAgents != 3 ||
		res.Axes.Crew.MinAgents != SquadMinAgents || res.Axes.Crew.CutoffPercent != SquadAgentSharePercent {
		t.Fatalf("squad fixture axes = %+v", res.Axes.Crew)
	}
	if res.Axes.Crew.AgentMessagePercent["cursor"] != 45.3 ||
		res.Axes.Crew.AgentMessagePercent["grokbot"] != 34.0 ||
		res.Axes.Crew.AgentMessagePercent["codex"] != 20.7 ||
		res.Axes.Crew.AgentMessagePercent["claude"] != 0.0 {
		t.Fatalf("squad fixture shares = %+v", res.Axes.Crew.AgentMessagePercent)
	}
	p := PersonaByID(res.Persona)
	bars := StatBars(res.Axes, p.Night, p.Squad, p.Chatty)
	if !p.Squad || bars[1].Trait != "Squad" || bars[1].Marker < 50 {
		t.Fatalf("squad fixture persona=%+v bar=%+v", p, bars[1])
	}
	raw, err := json.Marshal(res.Axes.Crew)
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	for _, want := range []string{`"value":"squad"`, `"qualifying_agents":3`, `"min_agents":3`, `"cutoff_percent":20`, `"agent_message_percent"`,
		`"message_share":true`, `"cross_agent_overlap":false`, `"concurrent_sessions":false`, `"cross_agent_cutoff_percent":15`, `"concurrent_cutoff":3`} {
		if !strings.Contains(js, want) {
			t.Errorf("crew json %s missing %s", js, want)
		}
	}

	// High overlap minutes with only 2 agents stays Solo when concurrency and
	// cross-agent share stay below the OR cutoffs (MaxSessions < 3, cross < 15%).
	twoAgent := Report{
		Agents: map[string]Stats{
			"cursor": {Sessions: 50, MessagesFromMe: 500},
			"codex":  {Sessions: 50, MessagesFromMe: 500},
		},
		Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: 100, ParallelMinutes: 100, MaxSessions: 2, Sessions: 100, CrossAgent: 10},
	}
	if got := Choose(PersonaInputFrom(twoAgent)); got.Axes.Crew.Value != "solo" || got.Axes.Crew.QualifyingAgents != 2 ||
		got.Axes.Crew.ConcurrentSessions || got.Axes.Crew.CrossAgentOverlap || got.Axes.Crew.MessageShare {
		t.Fatalf("2 agents below OR cutoffs = %+v, want solo", got.Axes.Crew)
	}

	// Zero total messages stays Solo.
	empty := Report{Agents: map[string]Stats{"cursor": {Sessions: 10}, "codex": {Sessions: 10}, "claude": {Sessions: 10}}}
	if got := Choose(PersonaInputFrom(empty)); got.Axes.Crew.Value != "solo" || got.Axes.Crew.QualifyingAgents != 0 {
		t.Fatalf("0 messages = %+v, want solo", got.Axes.Crew)
	}
}
