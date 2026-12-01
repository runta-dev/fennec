package wrapped

import (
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
	base := PersonaInput{Messages: 10, TimedMessages: 100, ActiveMinutes: 100, Sessions: 100, TopAgentSessions: 100}
	cases := []struct {
		name   string
		in     PersonaInput
		axis   func(PersonaInput) bool
		expect bool
	}{
		{"night at cutoff", with(base, func(p *PersonaInput) { p.NightMessages = NightShareCutoff }), PersonaInput.isNightAxis, true},
		{"night below cutoff", with(base, func(p *PersonaInput) { p.NightMessages = NightShareCutoff - 1 }), PersonaInput.isNightAxis, false},
		{"no timed messages", with(base, func(p *PersonaInput) { p.TimedMessages, p.NightMessages = 0, 0 }), PersonaInput.isNightAxis, false},
		{"overlap at cutoff", with(base, func(p *PersonaInput) { p.OverlapMinutes = TeamOverlapCutoff }), PersonaInput.isTeam, true},
		{"overlap below cutoff", with(base, func(p *PersonaInput) { p.OverlapMinutes = TeamOverlapCutoff - 1 }), PersonaInput.isTeam, false},
		{"mix at cutoff", with(base, func(p *PersonaInput) { p.TopAgentSessions = 100 - TeamMixCutoff }), PersonaInput.isTeam, true},
		{"mix below cutoff", with(base, func(p *PersonaInput) { p.TopAgentSessions = 100 - TeamMixCutoff + 1 }), PersonaInput.isTeam, false},
		{"chatty at cutoff", with(base, func(p *PersonaInput) { p.MedianUnits = ChattyMedianUnits }), PersonaInput.isChatty, true},
		{"brief below cutoff", with(base, func(p *PersonaInput) { p.MedianUnits = ChattyMedianUnits - 1 }), PersonaInput.isChatty, false},
		{"no messages", with(base, func(p *PersonaInput) { p.Messages, p.MedianUnits = 0, 50 }), PersonaInput.isChatty, false},
	}
	for _, c := range cases {
		if got := c.axis(c.in); got != c.expect {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	// The night window is 21:00 up to 06:00 local.
	loc := time.FixedZone("fixture", -8*3600)
	var times []int64
	for _, hm := range []string{"20:59", "21:00", "05:59", "06:00"} {
		at, _ := time.ParseInLocation("2006-01-02 15:04", "2026-06-01 "+hm, loc)
		times = append(times, at.UnixMilli())
	}
	in := messageAxes([]session{{userTimes: times, userUnits: []int{1, 2, 3, 4}}}, loc)
	if in.TimedMessages != 4 || in.NightMessages != 2 || in.Messages != 4 || in.MedianUnits != 2 {
		t.Fatalf("message axes %+v", in)
	}
	a := axesOf(with(base, func(p *PersonaInput) { p.NightMessages = 45; p.OverlapMinutes = 37; p.MedianUnits = 12 }))
	if a.Time.Value != "night" || a.Time.NightPercent != 45 || a.Crew.Value != "team" || a.Crew.OverlapPercent != 37 || a.Talk.Value != "brief" || a.Talk.Cutoff != ChattyMedianUnits {
		t.Fatalf("axes %+v", a)
	}
}

func with(in PersonaInput, f func(*PersonaInput)) PersonaInput { f(&in); return in }

func TestEveryPersonaMapping(t *testing.T) {
	want := map[[3]bool]string{
		{false, false, false}: "speedrunner", {false, false, true}: "storyteller",
		{false, true, false}: "conductor", {false, true, true}: "dungeon_master",
		{true, false, false}: "midnight_tinkerer", {true, false, true}: "night_philosopher",
		{true, true, false}: "raccoon_king", {true, true, true}: "vampire_ceo",
	}
	names := map[string]string{"speedrunner": "Speedrunner", "storyteller": "Storyteller", "conductor": "Conductor", "dungeon_master": "Dungeon Master",
		"midnight_tinkerer": "Midnight Tinkerer", "night_philosopher": "Night Philosopher", "raccoon_king": "Raccoon King", "vampire_ceo": "Vampire CEO"}
	if len(Personas) != 8 {
		t.Fatal("persona count")
	}
	for axes, id := range want {
		in := PersonaInput{Messages: 1, TimedMessages: 10, Sessions: 10, TopAgentSessions: 10}
		if axes[0] {
			in.NightMessages = 10
		}
		if axes[1] {
			in.TopAgentSessions = 5
		}
		if axes[2] {
			in.MedianUnits = ChattyMedianUnits
		}
		got := Choose(nil, in)
		if got.Persona != id || got.Title != names[id] || got.Art != id || got.Fallback {
			t.Errorf("%v: %+v", axes, got)
		}
		r := Report{Persona: got, Agents: map[string]Stats{}}
		c := cardByIDIn(buildCards(r), "persona")
		if c.Lines[0] != "You're the "+names[id] || c.Vars["callsign"] != "They gave you a callsign." || c.Lines[1] != persona(id).Praise {
			t.Errorf("%s card %q", id, c.Lines)
		}
		if ValidateChoice(PersonaChoice{id, persona(id).Praise}) != nil || regexp.MustCompile(`[0-9]|\bAI\b`).MatchString(persona(id).Praise+persona(id).Title) {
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
	a.Crew.OverlapPercent, a.Crew.OverlapCutoff, a.Crew.OtherPercent, a.Crew.MixCutoff = 36.9, TeamOverlapCutoff, 44.7, TeamMixCutoff
	a.Talk.MedianUnits, a.Talk.Cutoff = 21, ChattyMedianUnits
	got := StatBars(a, false, true, true)
	want := []StatBar{{"time", "Day", 93, "Legendary", 93}, {"crew", "Team", 63, "Strong", 63}, {"talk", "Chatty", 51, "Rising", 51}}
	if !slices.Equal(got, want) {
		t.Fatalf("bars %+v", got)
	}
	// Night at the cutoff is half full; full Night, Solo and Brief cap at a hundred.
	a.Time.NightPercent, a.Crew.OverlapPercent, a.Crew.OtherPercent, a.Talk.MedianUnits = 100, 0, 0, 0
	// Left-end traits put the marker left of center, clamped to the end.
	if got := StatBars(a, true, false, false); got[0].Fill != 100 || got[1].Fill != 100 || got[2].Fill != 100 || got[2].Trait != "Brief" || got[0].Level != "Legendary" ||
		got[0].Marker != 0 || got[1].Marker != 0 || got[2].Marker != 0 {
		t.Fatalf("full %+v", got)
	}
	// The cutoff sits exactly at the center.
	a.Time.NightPercent = NightShareCutoff
	if got := StatBars(a, true, false, false); got[0].Fill != 50 || got[0].Marker != 50 {
		t.Fatalf("cutoff %+v", got[0])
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
	}{{crew(TeamOverlapCutoff, 50), "parallel_sessions"}, {crew(10, DominantAgentPercent), "one_agent_crew"}, {crew(10, 60), "crew_neutral"}} {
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
	// Card one holds no digits either.
	for _, c := range buildCards(Report{Agents: map[string]Stats{}}) {
		if c.ID == "opening" {
			for _, l := range append(c.Lines, c.Footnote) {
				if anyDigit.MatchString(l) {
					t.Errorf("%s line %q", c.ID, l)
				}
			}
		}
	}
}

func TestCardOrder(t *testing.T) {
	r := Report{Agents: map[string]Stats{}, Total: Stats{Tokens: &Tokens{Total: 5}}}
	var ids []string
	for _, c := range buildCards(r) {
		ids = append(ids, c.ID)
	}
	if !slices.Equal(ids, []string{"opening", "tokens", "words", "crew", "rhythm", "persona", "advice"}) {
		t.Fatalf("order %v", ids)
	}
	o := cardByIDIn(buildCards(r), "opening")
	if !slices.Equal(o.Lines, []string{"Your agents have", "been talking.", "About you.", "All year.", "It's all good things."}) || o.Vars["title_lines"] != 2 || anyDigit.MatchString(strings.Join(o.Lines, " ")) {
		t.Fatalf("opening %q", o.Lines)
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
		"conductor | Keeps the crew moving.":     {"conductor", "Keeps the crew moving.", ""},
		"  `raccoon_king` |  Night shift hero. ": {"raccoon_king", "Night shift hero.", ""},
		"Keeps the crew moving.":                 {"", "Keeps the crew moving.", ""},
		"steady_builder | Old ids are gone.":     {"", "", "unknown persona"},
		"conductor | Took 3 tries.":              {"", "", "must not contain numbers"},
		"conductor |":                            {"", "", "empty"},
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

// TestTips: each tip shows only when its own trigger fires, at the exact
// threshold, with a digit-free because line; none firing gives the fallback.
func TestTips(t *testing.T) {
	for _, tip := range Tips {
		if anyDigit.MatchString(tip.Text) || tip.Rule == "" || tip.Card != "tokens" && tip.Card != "words" {
			t.Errorf("%s: bad tip", tip.ID)
		}
	}
	at := Report{TokenSpread: &TokenSpread{WithCache: Spread{Sessions: MarathonMinSessions, Top10Percent: MarathonTopTenPercent, DayNight: DayNight{NightPercent: NightTokenPercent,
		Total: 100}, ByAgent: map[string]DayNight{"codex": {Total: DominantAgentPercent}, "claude": {Total: 100 - DominantAgentPercent}}}},
		Habits: &Habits{Reexplain: &Reexplain{Continuations: ReexplainMinSessions, ContinuationLongOpening: 2}}}
	at.personaIn.Messages, at.personaIn.MedianUnits = 10, ChattyMedianUnits
	if got := tipsFor(at); !slices.Equal(got, []string{"marathon_sessions", "night_tokens", "one_agent_tokens", "reexplaining", "rich_context"}) {
		t.Fatalf("at thresholds %v", got)
	}
	for _, m := range adviceCard(at).Vars["tips"].([]map[string]any) {
		if b := m["because"].(string); !strings.HasPrefix(b, "Because ") || anyDigit.MatchString(b) {
			t.Errorf("because %q", b)
		}
	}
	if b := adviceCard(at).Vars["tips"].([]map[string]any)[2]["because"]; b != "Because Codex burned most of the tokens your logs recorded." {
		t.Fatalf("one agent because %q", b)
	}
	if b := adviceCard(at).Vars["tips"].([]map[string]any)[4]["because"]; b != "Because your typical message runs past twenty words." {
		t.Fatalf("rich because %q", b)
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
	if got := tipsFor(below); !slices.Equal(got, []string{"short_asks"}) || adviceCard(below).Vars["tips"].([]map[string]any)[0]["because"] != "Because your typical message is under eight words." {
		t.Fatalf("short %v", got)
	}
}
