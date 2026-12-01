package wrapped

import (
	"regexp"
	"slices"
	"testing"
	"time"
)

func shownIDs(b *Badges) []string {
	var ids []string
	for _, x := range b.Earned {
		ids = append(ids, x.ID)
	}
	return ids
}

func rungOf(r Report, id string) string { return computeBadges(r).Checks[id].Tier }

// spanReport is a year from June 1 over span days with active of them.
func spanReport(span, active int) Report {
	r := Report{Agents: map[string]Stats{}}
	r.Total = Stats{FirstDate: "2026-06-01", LastDate: time.Date(2026, 6, span, 0, 0, 0, 0, time.UTC).Format(time.DateOnly), ActiveDays: active, Events: 1}
	return r
}

func TestAttendanceLadder(t *testing.T) {
	for _, c := range []struct {
		span, active int
		want         string
	}{{29, 29, ""}, {30, 15, Common}, {30, 14, ""}, {59, 59, Common}, {60, 39, Epic}, {60, 38, Common}, {89, 89, Epic}, {90, 72, Legendary}, {90, 71, Epic}} {
		if got := rungOf(spanReport(c.span, c.active), "attendance"); got != c.want {
			t.Errorf("span %d active %d: %q, want %q", c.span, c.active, got, c.want)
		}
	}
}

func TestClockBucketing(t *testing.T) {
	for hour, want := range map[int]int{0: 4, 4: 4, 5: 0, 8: 0, 9: 1, 16: 1, 17: 2, 20: 2, 21: 3, 23: 3} {
		if got := ClockWindow(hour); got != want {
			t.Errorf("hour %d: window %d, want %d", hour, got, want)
		}
	}
	// Midnight edge: 23:59 is Night Owl, 00:00 Witching Hour, bucketed by local time.
	loc := time.FixedZone("PT", -8*3600)
	at := func(h, m int) int64 { return time.Date(2026, 6, 1, h, m, 0, 0, loc).UnixMilli() }
	in := badgeInputs([]taggedSession{{"codex", session{userTimes: []int64{at(23, 59), at(23, 30), at(0, 0)}, userWords: []int{1, 1, 1}}}}, loc)
	if in.clock != [5]int{0, 0, 0, 2, 1} || in.timed != 3 {
		t.Fatalf("clock %v", in.clock)
	}
	r := spanReport(30, ClockMinActiveDays)
	r.badgeIn.clock, r.badgeIn.timed = [5]int{0, 0, 0, 3, 7}, 10
	if b := computeBadges(r); b.Checks["witching_hour"].Tier != Epic || b.Checks["night_owl"].Earned {
		t.Fatalf("witching %+v", b.Checks)
	}
	// 30 percent is enough, 29 is not; under 20 active days nothing earns.
	r.badgeIn.clock, r.badgeIn.timed = [5]int{30, 25, 25, 20, 0}, 100
	if rungOf(r, "early_bird") != Epic {
		t.Fatal("early bird at the cutoff")
	}
	r.badgeIn.clock = [5]int{29, 25, 25, 21, 0}
	if rungOf(r, "early_bird") != "" {
		t.Fatal("early bird below the cutoff")
	}
	r.badgeIn.clock, r.Total.ActiveDays = [5]int{0, 100, 0, 0, 0}, ClockMinActiveDays-1
	if rungOf(r, "prime_timer") != "" {
		t.Fatal("prime timer with too few days")
	}
}

// Two sessions are live together only with messages within ten minutes.
func TestConcurrencyWindow(t *testing.T) {
	base := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).UnixMilli()
	min := time.Minute.Milliseconds()
	got := maxConcurrent([]sessionMsg{{base, 0}, {base + 10*min, 1}, {base + 21*min, 2}}, ConcurrencyWindow, time.UTC)
	if got["2026-06-01"] != 2 {
		t.Fatalf("ten minutes apart %v", got)
	}
	got = maxConcurrent([]sessionMsg{{base, 0}, {base + 10*min + 1, 1}}, ConcurrencyWindow, time.UTC)
	if got["2026-06-01"] != 1 {
		t.Fatalf("just over ten minutes %v", got)
	}
	r := spanReport(30, 30)
	r.badgeIn.timed = 1
	r.badgeIn.dayMax = map[string]int{"a": 3, "b": 3, "c": 3}
	if rungOf(r, "concurrency") != Common {
		t.Fatal("common")
	}
	r.badgeIn.dayMax["c"] = 2
	if rungOf(r, "concurrency") != "" {
		t.Fatal("two days")
	}
	r.badgeIn.dayMax = map[string]int{}
	for d := 0; d < ConcurrencyEpicDays; d++ {
		r.badgeIn.dayMax[string(rune('a'+d))] = ConcurrencyEpic
	}
	if rungOf(r, "concurrency") != Epic {
		t.Fatal("epic")
	}
	for d := 0; d < ConcurrencyLegendaryDays; d++ {
		r.badgeIn.dayMax[string(rune('A'+d))] = ConcurrencyLegendary
	}
	if rungOf(r, "concurrency") != Legendary {
		t.Fatal("legendary")
	}
}

func TestFocusWordsAgentsModelsLadders(t *testing.T) {
	r := spanReport(30, 1)
	for _, c := range []struct {
		longest, days int
		want          string
	}{{119, 0, ""}, {120, 0, Common}, {239, 29, Common}, {240, 0, Epic}, {120, 30, Legendary}} {
		r.badgeIn.focusLongest, r.badgeIn.focusDays = c.longest, c.days
		if got := rungOf(r, "focus"); got != c.want {
			t.Errorf("focus %d/%d: %q, want %q", c.longest, c.days, got, c.want)
		}
	}
	for words, want := range map[int]string{9999: "", 10000: Common, 39999: Common, 40000: Epic, 99999: Epic, 100000: Legendary} {
		r.Total.WordsFromMe = words
		if got := rungOf(r, "words"); got != want {
			t.Errorf("words %d: %q, want %q", words, got, want)
		}
	}
	for n, want := range map[int]string{1: "", 2: Common, 3: Common, 4: Epic, 6: Epic, 7: Legendary} {
		r.Agents = map[string]Stats{}
		for _, a := range Agents[:n] {
			r.Agents[a] = Stats{ActiveDays: AgentMinActiveDays}
		}
		if got := rungOf(r, "agents"); got != want {
			t.Errorf("%d agents: %q, want %q", n, got, want)
		}
	}
	// An agent under five active days does not count.
	r.Agents = map[string]Stats{"codex": {ActiveDays: 5}, "cursor": {ActiveDays: 4}}
	if rungOf(r, "agents") != "" {
		t.Fatal("agent with four days counted")
	}
	// Models need a five percent share each; Auto never counts.
	r.Total.Models = &ModelStats{ByModel: map[string]int{"a": 40, "b": 40, "c": 5, "d": 4, "default": 500}}
	if c := computeBadges(r).Checks["models"]; c.Tier != Common || c.Value != 3 { // d holds under five percent
		t.Fatalf("models %+v", computeBadges(r).Checks["models"])
	}
	r.Total.Models.ByModel = map[string]int{"a": 20, "b": 20, "c": 20, "d": 20, "e": 19, "f": 1}
	if rungOf(r, "models") != Epic {
		t.Fatal("five models")
	}
	r.Total.Models.ByModel = map[string]int{"a": 34, "b": 33, "c": 33}
	if rungOf(r, "models") != Common {
		t.Fatal("three models")
	}
}

func TestStyleAndBreadthBadges(t *testing.T) {
	r := spanReport(90, 10)
	prompts := func(n, words int) []int {
		p := make([]int, n)
		for i := range p {
			p[i] = words
		}
		return p
	}
	r.badgeIn.prompts = prompts(NovelistMinPrompts, NovelistMedianWords)
	if rungOf(r, "novelist") != Epic {
		t.Fatal("novelist")
	}
	r.badgeIn.prompts = prompts(NovelistMinPrompts-1, 90)
	if rungOf(r, "novelist") != "" {
		t.Fatal("novelist too few")
	}
	r.badgeIn.prompts = prompts(EconomistMinPrompts, EconomistMedianWords)
	if rungOf(r, "word_economist") != Epic {
		t.Fatal("economist")
	}
	r.badgeIn.prompts = prompts(EconomistMinPrompts, EconomistMedianWords+1)
	if rungOf(r, "word_economist") != "" {
		t.Fatal("economist at seven words")
	}
	// Heavy Lifter leaves cache reads out: a huge cache read alone earns nothing.
	r.Agents = map[string]Stats{"codex": {WordsFromMe: 100, Tokens: &Tokens{Input: 100, Output: 100, CacheRead: 1e9}}}
	if c := computeBadges(r).Checks["heavy_lifter"]; c.Earned || c.Value != 2 {
		t.Fatalf("cache read counted %+v", c)
	}
	r.Agents["codex"] = Stats{WordsFromMe: 100, Tokens: &Tokens{Input: 20000, Output: 5000, CacheWrite: 5000, CacheRead: 1e9}}
	if rungOf(r, "heavy_lifter") != Epic {
		t.Fatal("heavy lifter at the cutoff")
	}
	// Loyal Maestro: nine in ten messages to one agent over ninety days.
	r.Total.MessagesFromMe = 100
	r.Agents = map[string]Stats{"codex": {MessagesFromMe: 90}, "cursor": {MessagesFromMe: 10}}
	if rungOf(r, "loyal_maestro") != Epic {
		t.Fatal("loyal")
	}
	r.Agents["codex"] = Stats{MessagesFromMe: 89}
	if rungOf(r, "loyal_maestro") != "" {
		t.Fatal("loyal below")
	}
	// Year-Rounder: ten months in a row, no gap.
	r.badgeIn.months = [12]bool{true, true, true, true, true, true, true, true, true, true}
	if rungOf(r, "year_rounder") != Legendary {
		t.Fatal("year rounder")
	}
	r.badgeIn.months[4] = false
	if rungOf(r, "year_rounder") != "" {
		t.Fatal("year rounder with a gap")
	}
}

// One badge per family, at most three, Legendary > Epic > Common with ties
// in BadgeOrder; the floor badge only when nothing else is earned.
func TestBadgeSelection(t *testing.T) {
	r := spanReport(90, 80)                                                          // attendance Legendary (rhythm)
	r.badgeIn.focusLongest = 240                                                     // focus Epic (rhythm, deduped)
	r.Total.WordsFromMe = 40000                                                      // words Epic (style)
	r.badgeIn.prompts = []int{1}                                                     // keep the style family to words
	r.badgeIn.clock, r.badgeIn.timed = [5]int{0, 10, 0, 0, 0}, 10                    // prime timer Epic (clock)
	r.Agents = map[string]Stats{"codex": {ActiveDays: 9}, "cursor": {ActiveDays: 9}} // agents Common (breadth)
	b := computeBadges(r)
	if got := shownIDs(b); !slices.Equal(got, []string{"attendance", "prime_timer", "words"}) {
		t.Fatalf("shown %v", got)
	}
	if b.Earned[0].Tier != Legendary || b.Earned[0].Name != "Perfect Attendance" || b.Earned[0].Family != FamilyRhythm || b.Earned[2].Name != "Wordsmith" {
		t.Fatalf("earned %+v", b.Earned)
	}
	if !b.Checks["focus"].Earned || !b.Checks["agents"].Earned || b.Checks["fresh_recruit"].Earned {
		t.Fatal("checks")
	}
	// Nothing earned: the floor badge.
	if got := computeBadges(Report{}); !slices.Equal(shownIDs(got), []string{"fresh_recruit"}) || got.Earned[0].Tier != Common || got.Earned[0].Name != "Fresh Recruit" {
		t.Fatalf("floor %+v", got.Earned)
	}
	for _, id := range BadgeOrder {
		if BadgeFamily[id] == "" || len(badgeRungs[id]) == 0 {
			t.Errorf("%s has no family or rungs", id)
		}
		for tier, rg := range badgeRungs[id] {
			if tierRank[tier] == 0 && tier != Legendary || rg.name == "" || ValidateLine(rg.perk) != nil || regexp.MustCompile(`[0-9]`).MatchString(rg.name) {
				t.Errorf("%s %s rung %+v", id, tier, rg)
			}
		}
	}
}

// Focus stretches split on a pause longer than FocusGap.
func TestFocusInput(t *testing.T) {
	start := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC).UnixMilli()
	var times []int64
	for m := 0; m <= 130; m += 10 {
		times = append(times, start+int64(m)*time.Minute.Milliseconds())
	}
	in := badgeInputs([]taggedSession{{"codex", session{times: times}}}, time.UTC)
	if in.focusLongest != 130 || in.focusDays != 1 || !in.months[5] {
		t.Fatalf("focus %+v", in)
	}
}
