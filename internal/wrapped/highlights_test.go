package wrapped

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func highlightIDs(hs []Highlight) []string {
	ids := make([]string, len(hs))
	for i, h := range hs {
		ids[i] = h.ID
	}
	return ids
}

func TestHighlightsThreeCategories(t *testing.T) {
	r := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 80, MessagesFromMe: 900, Tokens: &Tokens{Total: 300_000_000}},
			"codex":  {Sessions: 40, MessagesFromMe: 600, Tokens: &Tokens{Total: 120_000_000}},
			"cursor": {Sessions: 22, MessagesFromMe: 340, Unavailable: []string{"tokens"}},
		},
		Total: Stats{
			Sessions:            142,
			MessagesFromMe:      1840,
			LongestBackAndForth: 64,
			LongestFocusMinutes: 255,
			ActiveDays:          90,
			Tokens:              &Tokens{Total: 420_000_000},
		},
		Overlap:     &Overlap{MaxAgents: 3},
		highlightIn: highlightInput{busiestDayMessages: 92, longestStreak: 14},
	}
	got := computeHighlights(r)
	if !slices.Equal(highlightIDs(got), []string{"total_tokens", "longest_focus", "active_days"}) {
		t.Fatalf("got %+v", got)
	}
	if got[0].Category != CategoryVolume || got[0].Display != "420M tokens" ||
		got[1].Category != CategoryTime || got[1].Display != "4h 15m" ||
		got[2].Category != CategoryConsistency || got[2].Display != "90 days" {
		t.Fatalf("unexpected highlights %+v", got)
	}
}

func TestHighlightsTwoCategoriesNoFallbackThird(t *testing.T) {
	// Missing time: volume + consistency only -> 2 highlights, no third fallback.
	noTime := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 12, MessagesFromMe: 40, Tokens: &Tokens{Total: 50_000}},
		},
		Total: Stats{
			Sessions:            12,
			MessagesFromMe:      40,
			LongestBackAndForth: 10,
			ActiveDays:          10,
			Tokens:              &Tokens{Total: 50_000},
		},
		highlightIn: highlightInput{longestStreak: 4},
	}
	if got := highlightIDs(computeHighlights(noTime)); !slices.Equal(got, []string{"total_tokens", "active_days"}) {
		t.Fatalf("missing time: %v", got)
	}

	// Missing consistency: volume + time only -> 2 highlights, no third fallback.
	noConsistency := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 2, MessagesFromMe: 12, Tokens: &Tokens{Total: 25_000}},
		},
		Total: Stats{
			Sessions:            2,
			MessagesFromMe:      12,
			LongestFocusMinutes: 35,
			ActiveDays:          1,
			Tokens:              &Tokens{Total: 25_000},
		},
		highlightIn: highlightInput{longestStreak: 1, busiestDayMessages: 12},
	}
	if got := highlightIDs(computeHighlights(noConsistency)); !slices.Equal(got, []string{"total_tokens", "longest_focus"}) {
		t.Fatalf("missing consistency: %v", got)
	}

	// Missing volume: time + consistency only -> 2 highlights.
	noVolume := Report{
		Total:       Stats{LongestFocusMinutes: 60, ActiveDays: 5},
		highlightIn: highlightInput{longestStreak: 5},
	}
	if got := highlightIDs(computeHighlights(noVolume)); !slices.Equal(got, []string{"longest_focus", "longest_streak"}) {
		t.Fatalf("missing volume: %v", got)
	}
}

func TestHighlightsFallbackToTwoWhenSingleCategory(t *testing.T) {
	// Light user with tokens: only volume has data -> total_tokens + messages.
	lightWithTokens := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 2, MessagesFromMe: 8, Tokens: &Tokens{Total: 18_500}},
		},
		Total: Stats{
			Sessions:            2,
			MessagesFromMe:      8,
			LongestBackAndForth: 6,
			ActiveDays:          1,
			Tokens:              &Tokens{Total: 18_500},
		},
		highlightIn: highlightInput{longestStreak: 1, busiestDayMessages: 8},
	}
	got := computeHighlights(lightWithTokens)
	if !slices.Equal(highlightIDs(got), []string{"total_tokens", "messages"}) {
		t.Fatalf("light with tokens: %+v", got)
	}
	if got[0].Display != "18,500 tokens" || got[1].Display != "8 messages" {
		t.Fatalf("displays: %+v", got)
	}

	// Light user without tokens: only volume has data -> messages + sessions.
	lightNoTokens := Report{
		Agents: map[string]Stats{
			"cursor": {Sessions: 2, MessagesFromMe: 8, Unavailable: []string{"tokens"}},
		},
		Total: Stats{
			Sessions:            2,
			MessagesFromMe:      8,
			LongestBackAndForth: 6,
			ActiveDays:          1,
		},
		highlightIn: highlightInput{longestStreak: 1, busiestDayMessages: 8},
	}
	if got := highlightIDs(computeHighlights(lightNoTokens)); !slices.Equal(got, []string{"messages", "sessions"}) {
		t.Fatalf("light no tokens: %v", got)
	}

	// Single category (consistency) with two same-unit stats: active_days then longest_streak.
	onlyConsistencyDays := Report{
		Total:       Stats{ActiveDays: 20},
		highlightIn: highlightInput{longestStreak: 7},
	}
	if got := highlightIDs(computeHighlights(onlyConsistencyDays)); !slices.Equal(got, []string{"active_days", "longest_streak"}) {
		t.Fatalf("only consistency days: %v", got)
	}

	// Single category (consistency) crossing units: active_days then agents_used.
	onlyConsistencyCross := Report{
		Agents: map[string]Stats{"claude": {}, "codex": {}, "pi": {}},
		Total:  Stats{ActiveDays: 10},
	}
	if got := highlightIDs(computeHighlights(onlyConsistencyCross)); !slices.Equal(got, []string{"active_days", "agents_used"}) {
		t.Fatalf("only consistency cross-unit: %v", got)
	}

	// Single category (time): longest_focus + busiest_day.
	onlyTime := Report{
		Total:       Stats{LongestFocusMinutes: 90, ActiveDays: 2},
		highlightIn: highlightInput{busiestDayMessages: 15},
	}
	// ActiveDays >= 2 also qualifies consistency, so verify pure single-category by testing timeCandidates + pickCategory.
	if cands := timeCandidates(onlyTime); len(cands) != 2 || cands[0].ID != "longest_focus" || cands[1].ID != "busiest_day" {
		t.Fatalf("time candidates: %+v", cands)
	}
}

func TestHighlightsEdgeCaseFewerThanTwoStats(t *testing.T) {
	// Zero stats: section hidden (nil).
	if got := computeHighlights(Report{}); len(got) != 0 {
		t.Fatalf("empty report: %+v", got)
	}
	// Exactly one qualifying stat in total: section hidden (nil).
	oneStat := Report{
		Agents: map[string]Stats{"claude": {Sessions: 1}},
		Total:  Stats{Sessions: 1},
	}
	if got := computeHighlights(oneStat); len(got) != 0 {
		t.Fatalf("single stat should hide section, got %+v", got)
	}
}

func TestHighlightsSameUnitComparisonAndTies(t *testing.T) {
	// Days tie (active_days == longest_streak): longest_streak wins by preference order.
	daysTie := Report{
		Total:       Stats{Sessions: 5, MessagesFromMe: 20, LongestFocusMinutes: 45, ActiveDays: 14},
		highlightIn: highlightInput{longestStreak: 14},
	}
	if got := highlightIDs(computeHighlights(daysTie)); !slices.Equal(got, []string{"messages", "longest_focus", "longest_streak"}) {
		t.Fatalf("days tie: %v", got)
	}

	// Days raw comparison (active_days > longest_streak): active_days wins.
	daysGreater := daysTie
	daysGreater.Total.ActiveDays = 25
	if got := highlightIDs(computeHighlights(daysGreater)); !slices.Equal(got, []string{"messages", "longest_focus", "active_days"}) {
		t.Fatalf("days greater: %v", got)
	}

	// Agents tie (peak_concurrent_agents == agents_used, no multi-day data): peak_concurrent_agents wins.
	agentsTie := Report{
		Agents:  map[string]Stats{"claude": {}, "codex": {}, "cursor": {}},
		Total:   Stats{Sessions: 6, MessagesFromMe: 30, LongestFocusMinutes: 60, ActiveDays: 1},
		Overlap: &Overlap{MaxAgents: 3},
	}
	if got := highlightIDs(computeHighlights(agentsTie)); !slices.Equal(got, []string{"messages", "longest_focus", "peak_concurrent_agents"}) {
		t.Fatalf("agents tie: %v", got)
	}

	// Agents raw comparison (agents_used > peak_concurrent_agents): agents_used wins.
	agentsGreater := agentsTie
	agentsGreater.Overlap = &Overlap{MaxAgents: 2}
	if got := highlightIDs(computeHighlights(agentsGreater)); !slices.Equal(got, []string{"messages", "longest_focus", "agents_used"}) {
		t.Fatalf("agents greater: %v", got)
	}
}

func TestHighlightsPreferenceOrderAndUnavailable(t *testing.T) {
	// Tokens unavailable via nil Total.Tokens -> falls back to messages.
	nilTokens := Report{
		Agents: map[string]Stats{"cursor": {Sessions: 10, MessagesFromMe: 50, Unavailable: []string{"tokens"}}},
		Total:  Stats{Sessions: 10, MessagesFromMe: 50, LongestFocusMinutes: 30, ActiveDays: 5},
	}
	if got := highlightIDs(computeHighlights(nilTokens)); !slices.Equal(got, []string{"messages", "longest_focus", "active_days"}) {
		t.Fatalf("nil tokens: %v", got)
	}

	// Tokens marked unavailable on Total even if non-nil -> skipped, never estimated.
	markedUnavailable := nilTokens
	markedUnavailable.Total.Tokens = &Tokens{Total: 999_999}
	markedUnavailable.Total.Unavailable = []string{"tokens"}
	if got := highlightIDs(computeHighlights(markedUnavailable)); !slices.Equal(got, []string{"messages", "longest_focus", "active_days"}) {
		t.Fatalf("marked unavailable on total: %v", got)
	}

	// All agents mark tokens unavailable -> skipped.
	allUntracked := nilTokens
	allUntracked.Total.Tokens = &Tokens{Total: 999_999}
	if got := highlightIDs(computeHighlights(allUntracked)); !slices.Equal(got, []string{"messages", "longest_focus", "active_days"}) {
		t.Fatalf("all agents untracked: %v", got)
	}

	// Volume preference fallback: no tokens, no messages -> sessions, then longest_back_and_forth.
	sessionsOnly := Report{
		Total: Stats{Sessions: 9, LongestBackAndForth: 18},
	}
	if got := highlightIDs(computeHighlights(sessionsOnly)); !slices.Equal(got, []string{"sessions", "longest_back_and_forth"}) {
		t.Fatalf("sessions fallback: %v", got)
	}

	// Time preference fallback: LongestFocusMinutes == 0, ActiveDays >= 2 -> busiest_day.
	busiestDay := Report{
		Total:       Stats{Sessions: 10, MessagesFromMe: 40, ActiveDays: 4},
		highlightIn: highlightInput{busiestDayMessages: 22, longestStreak: 4},
	}
	if got := highlightIDs(computeHighlights(busiestDay)); !slices.Equal(got, []string{"messages", "busiest_day", "longest_streak"}) {
		t.Fatalf("busiest day fallback: %v", got)
	}
}

func TestHighlightsGenericAcrossAgents(t *testing.T) {
	// Any future collector key in Report.Agents (such as Cursor CLI) counts automatically.
	r := Report{
		Agents: map[string]Stats{
			"claude":     {Sessions: 4, MessagesFromMe: 20},
			"cursor_cli": {Sessions: 3, MessagesFromMe: 15},
		},
		Total: Stats{Sessions: 7, MessagesFromMe: 35, LongestFocusMinutes: 25, ActiveDays: 1},
	}
	got := computeHighlights(r)
	if !slices.Equal(highlightIDs(got), []string{"messages", "longest_focus", "agents_used"}) || got[2].Value != 2 || got[2].Display != "2 agents" {
		t.Fatalf("generic agents: %+v", got)
	}
}

func TestHighlightInputsStreakAndBusiestDay(t *testing.T) {
	tz := time.FixedZone("PT", -8*3600)
	ts := func(s string) int64 {
		tm, err := time.ParseInLocation("2006-01-02 15:04", s, tz)
		if err != nil {
			t.Fatal(err)
		}
		return tm.UnixMilli()
	}
	tagged := []taggedSession{
		{agent: "claude", s: session{
			times:     []int64{ts("2026-05-01 09:00"), ts("2026-05-02 10:00"), ts("2026-05-03 11:00")},
			userTimes: []int64{ts("2026-05-01 09:00"), ts("2026-05-02 10:00"), ts("2026-05-02 10:05"), ts("2026-05-03 11:00")},
		}},
		// Gap on May 4, then two days May 5-6, with a Grok-style session (user count without userTimes).
		{agent: "grok", s: session{
			times: []int64{ts("2026-05-05 14:00"), ts("2026-05-05 14:20")},
			user:  5,
		}},
		{agent: "codex", s: session{
			times:     []int64{ts("2026-05-06 08:00")},
			userTimes: []int64{ts("2026-05-06 08:00")},
		}},
	}
	in := highlightInputs(tagged, tz)
	if in.longestStreak != 3 || in.busiestDayMessages != 5 {
		t.Fatalf("got %+v, want streak 3 busiestDayMessages 5", in)
	}
}

func TestHighlightFormatting(t *testing.T) {
	for n, want := range map[int64]string{
		1:             "1 token",
		18_500:        "18,500 tokens",
		999_999:       "999,999 tokens",
		1_000_000:     "1M tokens",
		1_250_000:     "1.3M tokens",
		420_000_000:   "420M tokens",
		2_449_000_000: "2.4B tokens",
	} {
		if got := formatTokensHighlight(n); got != want {
			t.Errorf("formatTokensHighlight(%d) = %q, want %q", n, got, want)
		}
	}
	for mins, want := range map[int]string{1: "1 min", 45: "45 min", 60: "1h", 120: "2h", 255: "4h 15m"} {
		if got := formatFocusDuration(mins); got != want {
			t.Errorf("formatFocusDuration(%d) = %q, want %q", mins, got, want)
		}
	}
}

func TestHighlightCopyRules(t *testing.T) {
	forbiddenAI := regexp.MustCompile(`(?i)\bAI\b`)
	forbiddenWords := regexp.MustCompile(`(?i)favou?rite|agent persona`)
	for id, line := range HighlightLines {
		if err := ValidateLine(line); err != nil {
			t.Errorf("%s line %q failed ValidateLine: %v", id, line, err)
		}
		if words := len(strings.Fields(line)); words < 6 || words > 8 {
			t.Errorf("%s line %q has %d words, want 6-8", id, line, words)
		}
		if forbiddenAI.MatchString(line) {
			t.Errorf("%s line %q mentions AI", id, line)
		}
		if forbiddenWords.MatchString(line) {
			t.Errorf("%s line %q contains forbidden phrase", id, line)
		}
		if strings.Contains(line, "\u2014") {
			t.Errorf("%s line %q contains em-dash", id, line)
		}
		for _, leak := range []string{"%", "/", "share"} {
			if strings.Contains(strings.ToLower(line), leak) {
				t.Errorf("%s line %q contains %q", id, line, leak)
			}
		}
	}
}
