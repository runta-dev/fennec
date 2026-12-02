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
		{"team both at cutoff", with(base, func(p *PersonaInput) { p.OverlapMinutes = TeamOverlapCutoff; p.TopAgentSessions = 100 - TeamMixCutoff }), PersonaInput.isTeam, true},
		{"team overlap below cutoff", with(base, func(p *PersonaInput) {
			p.OverlapMinutes = TeamOverlapCutoff - 1
			p.TopAgentSessions = 100 - TeamMixCutoff
		}), PersonaInput.isTeam, false},
		{"team mix below cutoff", with(base, func(p *PersonaInput) {
			p.OverlapMinutes = TeamOverlapCutoff
			p.TopAgentSessions = 100 - TeamMixCutoff + 1
		}), PersonaInput.isTeam, false},
		{"team only overlap holds", with(base, func(p *PersonaInput) { p.OverlapMinutes = 80; p.TopAgentSessions = 100 }), PersonaInput.isTeam, false},
		{"team only mix holds", with(base, func(p *PersonaInput) { p.OverlapMinutes = 0; p.TopAgentSessions = 50 }), PersonaInput.isTeam, false},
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
		p.OverlapMinutes = 60
		p.TopAgentSessions = 60
		p.MedianUnits = 12
	}))
	if a.Time.Value != "night" || a.Time.NightPercent != 45 || a.Crew.Value != "team" || a.Crew.OverlapPercent != 60 || a.Crew.OtherPercent != 40 || a.Talk.Value != "brief" || a.Talk.Cutoff != ChattyMedianUnits {
		t.Fatalf("axes %+v", a)
	}
}

func with(in PersonaInput, f func(*PersonaInput)) PersonaInput { f(&in); return in }

func TestEveryPersonaMapping(t *testing.T) {
	want := map[[3]bool]string{
		{false, false, false}: "speedrunner", {false, false, true}: "storyteller",
		{false, true, false}: "conductor", {false, true, true}: "dungeon_master",
		{true, false, false}: "midnight_tinker", {true, false, true}: "night_philosopher",
		{true, true, false}: "dj", {true, true, true}: "vampire_ceo",
	}
	names := map[string]string{"speedrunner": "Speedrunner", "storyteller": "Storyteller", "conductor": "Conductor", "dungeon_master": "Dungeon Master",
		"midnight_tinker": "Midnight Tinker", "night_philosopher": "Night Philosopher", "dj": DJTitle, "vampire_ceo": "Vampire CEO"}
	if len(Personas) != 8 {
		t.Fatal("persona count")
	}
	for axes, id := range want {
		in := PersonaInput{Messages: 1, TimedMessages: 10, ActiveMinutes: 100, Sessions: 100, TopAgentSessions: 100}
		if axes[0] {
			in.NightMessages = 10
		}
		if axes[1] {
			in.OverlapMinutes = TeamOverlapCutoff
			in.TopAgentSessions = 100 - TeamMixCutoff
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
	a.Crew.OverlapPercent, a.Crew.OverlapCutoff, a.Crew.OtherPercent, a.Crew.MixCutoff = 75, TeamOverlapCutoff, 67.5, TeamMixCutoff
	a.Talk.MedianUnits, a.Talk.Cutoff = 31, ChattyMedianUnits
	got := StatBars(a, false, true, true)
	want := []StatBar{{"time", "Day", 93, "Legendary", 93}, {"crew", "Team", 75, "Epic", 75}, {"talk", "Chatty", 64, "Strong", 64}}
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
	// Night at the cutoff is half full; full Night, Solo and Brief cap at a hundred.
	a.Time.NightPercent, a.Crew.OverlapPercent, a.Crew.OtherPercent, a.Talk.MedianUnits = 100, 0, 0, 0
	// Left-end traits put the marker left of center, clamped to the end.
	if got := StatBars(a, true, false, false); got[0].Fill != 100 || got[1].Fill != 100 || got[2].Fill != 100 || got[2].Trait != "Brief" || got[0].Level != "Legendary" ||
		got[0].Marker != 0 || got[1].Marker != 0 || got[2].Marker != 0 {
		t.Fatalf("full %+v", got)
	}
	// The cutoff sits exactly at the center; Team strength uses the weaker of the two AND ratios.
	a.Time.NightPercent = NightShareCutoff
	a.Crew.OverlapPercent, a.Crew.OtherPercent = float64(TeamOverlapCutoff), 90
	if got := StatBars(a, true, true, false); got[0].Fill != 50 || got[0].Marker != 50 || got[1].Fill != 50 || got[1].Marker != 50 {
		t.Fatalf("cutoff %+v", got)
	}
	a.Crew.OverlapPercent, a.Crew.OtherPercent = 60, 87
	if got := StatBars(a, true, true, false); got[1].Fill != 60 || got[1].Marker != 60 {
		t.Fatalf("team limited by weaker condition %+v", got[1])
	}
	// Solo strength reflects the larger margin below either cutoff.
	a.Crew.OverlapPercent, a.Crew.OtherPercent = 0, 50
	if got := StatBars(a, false, false, false); got[1].Fill != 100 || got[1].Marker != 0 {
		t.Fatalf("solo when only mix holds %+v", got[1])
	}
	a.Crew.OverlapPercent, a.Crew.OtherPercent = 49, 60
	if got := StatBars(a, false, false, false); got[1].Fill != 51 || got[1].Marker != 49 {
		t.Fatalf("solo just below overlap cutoff %+v", got[1])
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
	// Card one's headline and subtitle hold no digits; the disclaimer uses digits
	// (0 tokens, 8 agents) and avoids AI, favorite, and em-dashes.
	for _, l := range append(append([]string{}, OpeningTitle...), OpeningLines...) {
		if anyDigit.MatchString(l) {
			t.Errorf("opening line %q", l)
		}
	}
	disclaimer := OpeningNote + " " + OpeningSources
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
	// Five tips fire at these thresholds; the card keeps the first four
	// in Tips order so the playbook never overflows the footer.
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
	if b := adviceCard(at).Vars["tips"].([]map[string]any)[2]["because"]; b != "Because Codex burned most of the tokens your logs recorded." {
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
		{"parallel_sessions", Report{Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: TeamOverlapCutoff}}, Report{Overlap: &Overlap{ActiveMinutes: 100, OverlapMinutes: TeamOverlapCutoff - 1}}},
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
	for timed := 0; timed <= 40; timed += 8 {
		for night := 0; night <= timed; night++ {
			for _, ov := range []int{0, 49, 50, 51, 100} {
				for _, top := range []int{100, 66, 65, 64, 50} {
					for _, units := range []int{0, 29, 30, 31, 90} {
						in := PersonaInput{Messages: 5, TimedMessages: timed, NightMessages: night, ActiveMinutes: 100, OverlapMinutes: ov,
							Sessions: 100, TopAgentSessions: top, MedianUnits: units}
						res := Choose(in)
						p := persona(res.Persona)
						bars := StatBars(res.Axes, p.Night, p.Team, p.Chatty)
						for i, side := range []bool{p.Night, p.Team, p.Chatty} {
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
}

// TestPersonalLaptopProfile verifies a synthetic 2-agent personal-laptop
// profile (75% main agent, 25% second agent, mostly 1-2 concurrent sessions
// with brief 3-session overlap, evening work from 19:00-21:00, and 24-unit
// median prompts) classifies as Night Philosopher (Night + Solo + Chatty) under
// the current cutoffs (Chatty >= 20 units).
func TestPersonalLaptopProfile(t *testing.T) {
	loc := time.FixedZone("fixture", -8*3600)
	at := func(hm string) int64 {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", "2026-06-01 "+hm, loc)
		return tm.UnixMilli()
	}
	m := func(minute int) int64 { return int64(minute) * time.Minute.Milliseconds() }

	// 100 active minutes: 60 serial (0-60), 35 with 2 sessions (60-95),
	// 5 with 3 sessions (95-100).
	overlap := computeOverlap([]taggedSession{
		{"claude", session{times: []int64{m(0), m(25), m(50), m(75), m(100)}}},
		{"cursor", session{times: []int64{m(60), m(80), m(100)}}},
		{"claude", session{times: []int64{m(95), m(100)}}},
	})
	if overlap.ActiveMinutes != 100 || overlap.OverlapMinutes != 40 || overlap.ParallelMinutes != 5 {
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
			"claude": {Sessions: 75},
			"cursor": {Sessions: 25},
		},
		Overlap:   overlap,
		personaIn: messageAxes([]session{{userTimes: msgTimes, userUnits: msgUnits}}, loc),
	}
	got := Choose(PersonaInputFrom(r))
	if got.Persona != "night_philosopher" {
		t.Fatalf("persona = %s, want night_philosopher (axes: %+v)", got.Persona, got.Axes)
	}
	if got.Axes.Time.Value != "night" || got.Axes.Time.NightPercent != 35 ||
		got.Axes.Crew.Value != "solo" || got.Axes.Crew.OverlapPercent != 40 || got.Axes.Crew.OtherPercent != 25 ||
		got.Axes.Talk.Value != "chatty" || got.Axes.Talk.MedianUnits != 24 {
		t.Fatalf("axes = %+v", got.Axes)
	}
}

func TestTeamAxisTwoConcurrentBoundary(t *testing.T) {
	m := func(minute int) int64 { return int64(minute) * time.Minute.Milliseconds() }

	run := func(overlapMins, topSessions, otherSessions int) (PersonaResult, []StatBar) {
		// 100 active minutes with at most 2 concurrent sessions (ParallelMinutes == 0):
		// session A runs 0..100, session B overlaps for [100-overlapMins, 100].
		var tagged []taggedSession
		tagged = append(tagged, taggedSession{"claude", session{times: []int64{m(0), m(25), m(50), m(75), m(100)}}})
		if overlapMins > 0 {
			start := 100 - overlapMins
			var pts []int64
			for cur := start; cur < 100; cur += 20 {
				pts = append(pts, m(cur))
			}
			pts = append(pts, m(100))
			tagged = append(tagged, taggedSession{"codex", session{times: pts}})
		}
		ov := computeOverlap(tagged)
		if ov.ActiveMinutes != 100 || ov.OverlapMinutes != overlapMins || ov.ParallelMinutes != 0 {
			t.Fatalf("overlap(%d) = %+v, want Active=100 Overlap=%d Parallel=0", overlapMins, ov, overlapMins)
		}
		r := Report{
			Agents: map[string]Stats{
				"claude": {Sessions: topSessions},
				"codex":  {Sessions: otherSessions},
			},
			Overlap: ov,
		}
		res := Choose(PersonaInputFrom(r))
		p := PersonaByID(res.Persona)
		bars := StatBars(res.Axes, p.Night, p.Team, p.Chatty)
		return res, bars
	}

	// 2 concurrent at >= 50% (0 minutes at 3+) plus mix >= 35% -> Team.
	teamRes, teamBars := run(50, 65, 35)
	if teamRes.Axes.Crew.Value != "team" || teamRes.Axes.Crew.OverlapPercent != 50 || teamRes.Axes.Crew.OtherPercent != 35 {
		t.Fatalf("50%% overlap + 35%% mix = %+v, want team", teamRes.Axes)
	}
	if teamBars[1].Trait != "Team" || teamBars[1].Marker < 50 {
		t.Fatalf("team stat bar = %+v, want Team marker >= 50", teamBars[1])
	}

	// 2 concurrent at 49% plus mix >= 35% -> Solo.
	lowOverlapRes, lowOverlapBars := run(49, 65, 35)
	if lowOverlapRes.Axes.Crew.Value != "solo" || lowOverlapRes.Axes.Crew.OverlapPercent != 49 {
		t.Fatalf("49%% overlap + 35%% mix = %+v, want solo", lowOverlapRes.Axes)
	}
	if lowOverlapBars[1].Trait != "Solo" || lowOverlapBars[1].Marker >= 50 {
		t.Fatalf("low-overlap stat bar = %+v, want Solo marker < 50", lowOverlapBars[1])
	}

	// 2+ concurrent at >= 50% plus mix 34% -> Solo.
	lowMixRes, lowMixBars := run(60, 66, 34)
	if lowMixRes.Axes.Crew.Value != "solo" || lowMixRes.Axes.Crew.OverlapPercent != 60 || lowMixRes.Axes.Crew.OtherPercent != 34 {
		t.Fatalf("60%% overlap + 34%% mix = %+v, want solo", lowMixRes.Axes)
	}
	if lowMixBars[1].Trait != "Solo" || lowMixBars[1].Marker >= 50 {
		t.Fatalf("low-mix stat bar = %+v, want Solo marker < 50", lowMixBars[1])
	}
}
