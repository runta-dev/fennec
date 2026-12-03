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

func TestHighlightsPriorityOrder(t *testing.T) {
	// All agents have token data below the threshold: volume messages
	// -> agents_used -> models_used (top 3; days, concurrency, and time are
	// not needed once 3 slots are filled).
	r := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 80, ActiveDays: 30, MessagesFromMe: 900, Tokens: &Tokens{Total: 300_000_000}},
			"codex":  {Sessions: 40, ActiveDays: 25, MessagesFromMe: 600, Tokens: &Tokens{Total: 120_000_000}},
			"cursor": {Sessions: 22, ActiveDays: 15, MessagesFromMe: 340, Tokens: &Tokens{Total: 80_000_000}},
			"pi":     {Sessions: 4, ActiveDays: 2, MessagesFromMe: 20, Tokens: &Tokens{Total: 1_000_000}},
		},
		Total: Stats{
			Sessions:            146,
			MessagesFromMe:      1860,
			LongestBackAndForth: 64,
			LongestFocusMinutes: 255,
			ActiveDays:          365,
			Tokens:              &Tokens{Total: 501_000_000},
			Models: &ModelStats{ByModel: map[string]int{
				"claude-opus-5-5": 40,
				"gpt-6-astra":     30,
				"gemini-4-neon":   20,
				"gpt-5.6-sol":     10,
				"composer-1":      5,
			}},
		},
		Overlap:     &Overlap{MaxAgents: 3},
		highlightIn: highlightInput{busiestDayMessages: 92, longestStreak: 100},
	}
	if len(Untracked(r, "tokens")) != 0 || !tokensAvailable(r) {
		t.Fatalf("fixture must be all-tokens: untracked=%v tokensAvailable=%v", Untracked(r, "tokens"), tokensAvailable(r))
	}
	got := computeHighlights(r)
	if !slices.Equal(highlightIDs(got), []string{"messages", "agents_used", "models_used"}) {
		t.Fatalf("got %+v", got)
	}
	if got[0].Display != "1,860 messages" || got[1].Display != "4 agents" || got[2].Display != "5 models" {
		t.Fatalf("unexpected displays %+v", got)
	}
}

func TestHighlightsPartialTokensOmitTotalTokens(t *testing.T) {
	// Partial report: Total.Tokens set from the counted agent, so tokensAvailable
	// stays true, but another agent lacks tokens — volume must not be total_tokens.
	partial := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 10, ActiveDays: 8, MessagesFromMe: 120, Tokens: &Tokens{Total: 5_000_000}},
			"cursor": {Sessions: 8, ActiveDays: 6, MessagesFromMe: 90, Unavailable: []string{"tokens"}},
		},
		Total: Stats{
			Sessions:            18,
			MessagesFromMe:      210,
			LongestBackAndForth: 12,
			LongestFocusMinutes: 40,
			ActiveDays:          10,
			Tokens:              &Tokens{Total: 5_000_000},
		},
	}
	if !tokensAvailable(partial) {
		t.Fatal("tokensAvailable should remain true when Total.Tokens is set from a counted agent")
	}
	if len(Untracked(partial, "tokens")) == 0 {
		t.Fatal("expected Untracked(tokens) nonempty for the partial agent")
	}
	got := highlightIDs(computeHighlights(partial))
	if slices.Contains(got, "total_tokens") {
		t.Fatalf("partial tokens must omit total_tokens: %v", got)
	}
	if len(got) == 0 || got[0] != "messages" {
		t.Fatalf("volume fallback should be messages: %v", got)
	}

	// Hand-built fixture: tokless agent with nil Tokens and no Unavailable mark
	// must still omit total_tokens (matches production Unavailable marking).
	nilTok := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 10, ActiveDays: 8, MessagesFromMe: 100, Tokens: &Tokens{Total: 2_000_000}},
			"pi":     {Sessions: 5, ActiveDays: 3, MessagesFromMe: 40},
		},
		Total: Stats{
			Sessions:            15,
			MessagesFromMe:      140,
			LongestFocusMinutes: 30,
			ActiveDays:          9,
			Tokens:              &Tokens{Total: 2_000_000},
		},
	}
	if !tokensAvailable(nilTok) {
		t.Fatal("tokensAvailable should be true with Total.Tokens from the counted agent")
	}
	got = highlightIDs(computeHighlights(nilTok))
	if slices.Contains(got, "total_tokens") {
		t.Fatalf("nil Tokens agent must omit total_tokens: %v", got)
	}
	if len(got) == 0 || got[0] != "messages" {
		t.Fatalf("volume fallback should be messages: %v", got)
	}
}

func TestHighlightsDaysNeverAppearsWhenAgentsOrModelsQualify(t *testing.T) {
	// Even with 365 active days and a 365-day streak, days must NOT appear when
	// agents_used qualifies (time/concurrency fills the remaining slot instead).
	onlyAgents := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 4, ActiveDays: 10, MessagesFromMe: 100, Tokens: &Tokens{Total: 2_000_000}},
			"codex":  {Sessions: 4, ActiveDays: 10, MessagesFromMe: 100, Tokens: &Tokens{Total: 1_500_000}},
			"cursor": {Sessions: 4, ActiveDays: 10, MessagesFromMe: 100, Tokens: &Tokens{Total: 1_000_000}},
			"pi":     {Sessions: 3, ActiveDays: 1, MessagesFromMe: 10, Tokens: &Tokens{Total: 500_000}},
		},
		Total: Stats{
			Sessions:            33,
			MessagesFromMe:      310,
			LongestFocusMinutes: 95,
			ActiveDays:          365,
			Tokens:              &Tokens{Total: 5_000_000},
		},
		highlightIn: highlightInput{longestStreak: 365, busiestDayMessages: 80},
	}
	got := highlightIDs(computeHighlights(onlyAgents))
	if !slices.Equal(got, []string{"messages", "agents_used", "longest_focus"}) {
		t.Fatalf("agents_used must block days even at 365 active days: got %v", got)
	}

	// Same check when models_used qualifies and agents_used does not.
	onlyModels := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 4, ActiveDays: 10, MessagesFromMe: 100, Tokens: &Tokens{Total: 5_000_000}},
		},
		Total: Stats{
			Sessions:            10,
			MessagesFromMe:      100,
			LongestFocusMinutes: 95,
			ActiveDays:          365,
			Tokens:              &Tokens{Total: 5_000_000},
			Models: &ModelStats{ByModel: map[string]int{
				"claude-opus-5-5": 10,
				"gpt-6-astra":     10,
				"gemini-4-neon":   10,
				"gpt-5.6-sol":     10,
				"composer-1":      3,
			}},
		},
		highlightIn: highlightInput{longestStreak: 365, busiestDayMessages: 80},
	}
	got = highlightIDs(computeHighlights(onlyModels))
	if !slices.Equal(got, []string{"messages", "models_used", "longest_focus"}) {
		t.Fatalf("models_used must block days even at 365 active days: got %v", got)
	}
}

func TestHighlightsDaysAppearsWhenNeitherAgentsNorModelsQualify(t *testing.T) {
	r := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 4, ActiveDays: 20, MessagesFromMe: 200, Tokens: &Tokens{Total: 6_000_000}},
			"codex":  {Sessions: 4, ActiveDays: 10, MessagesFromMe: 100, Tokens: &Tokens{Total: 3_000_000}},
			"cursor": {Sessions: 4, ActiveDays: 5, MessagesFromMe: 50, Tokens: &Tokens{Total: 1_000_000}},
		},
		Total: Stats{
			Sessions:            12,
			MessagesFromMe:      350,
			LongestFocusMinutes: 120,
			ActiveDays:          42,
			Tokens:              &Tokens{Total: 10_000_000},
			Models: &ModelStats{ByModel: map[string]int{
				"claude-opus-5-5": 20,
				"gpt-6-astra":     20,
				"gemini-4-neon":   20,
				"gpt-5.6-sol":     20,
			}},
		},
		highlightIn: highlightInput{longestStreak: 14, busiestDayMessages: 45},
	}
	got := highlightIDs(computeHighlights(r))
	if !slices.Equal(got, []string{"messages", "active_days", "longest_focus"}) {
		t.Fatalf("days should appear as backup when neither agents_used nor models_used qualifies: got %v", got)
	}

	// Biggest-count pool beats time when days is shown and a candidate reaches 2.
	r.Overlap = &Overlap{MaxSessions: 3}
	got = highlightIDs(computeHighlights(r))
	if !slices.Equal(got, []string{"messages", "active_days", "max_concurrent_sessions"}) {
		t.Fatalf("max_concurrent_sessions should come before time: got %v", got)
	}
}

func TestHighlightsModelsUsedFilteringAndThreshold(t *testing.T) {
	base := func(byModel map[string]int) Report {
		return Report{
			Agents: map[string]Stats{
				"claude": {Sessions: 10, ActiveDays: 10, MessagesFromMe: 100, Tokens: &Tokens{Total: 1_000_000}},
			},
			Total: Stats{
				Sessions:            10,
				MessagesFromMe:      100,
				LongestFocusMinutes: 60,
				ActiveDays:          10,
				Tokens:              &Tokens{Total: 1_000_000},
				Models:              &ModelStats{ByModel: byModel},
			},
		}
	}

	// 4 counted models (>=3 uses) + 3 one-off models (1-2 uses) + excluded IDs must NOT qualify.
	fourPlusNoise := base(map[string]int{
		"claude-opus-5-5":   20,
		"gpt-6-astra":       15,
		"gemini-4-neon":     10,
		"gpt-5.6-sol":       3,
		"oneoff-a":          1,
		"oneoff-b":          2,
		"oneoff-c":          2,
		"codex-auto-review": 99,
		"unknown":           50,
		"":                  25,
		"default":           40,
		"auto":              40,
	})
	if got := countedModelsUsed(fourPlusNoise); got != 4 {
		t.Fatalf("countedModelsUsed = %d, want 4", got)
	}
	if ids := highlightIDs(computeHighlights(fourPlusNoise)); !slices.Equal(ids, []string{"messages", "active_days", "longest_focus"}) {
		t.Fatalf("4 counted + 3 one-offs must not qualify models_used: got %v", ids)
	}

	// Adding a 5th counted model (>=3 uses) DOES qualify models_used and blocks days.
	fiveModels := base(map[string]int{
		"claude-opus-5-5":   20,
		"gpt-6-astra":       15,
		"gemini-4-neon":     10,
		"gpt-5.6-sol":       3,
		"composer-1":        3,
		"oneoff-a":          1,
		"oneoff-b":          2,
		"codex-auto-review": 99,
		"unknown":           50,
		"":                  25,
	})
	if got := countedModelsUsed(fiveModels); got != 5 {
		t.Fatalf("countedModelsUsed = %d, want 5", got)
	}
	got := computeHighlights(fiveModels)
	if !slices.Equal(highlightIDs(got), []string{"messages", "models_used", "longest_focus"}) || got[1].Value != 5 || got[1].Display != "5 models" {
		t.Fatalf("5 counted models must qualify: got %+v", got)
	}
}

func TestHighlightsAgentsUsedThresholdAndActivityFilter(t *testing.T) {
	// 3 qualifying agents + 2 one-off agents (Sessions < 3 && ActiveDays < 2) -> does NOT qualify.
	threeAgents := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 4, ActiveDays: 5, MessagesFromMe: 80},
			"codex":  {Sessions: 3, ActiveDays: 1, MessagesFromMe: 20}, // qualifies via Sessions >= 3
			"cursor": {Sessions: 1, ActiveDays: 2, MessagesFromMe: 10}, // qualifies via ActiveDays >= 2
			"pi":     {Sessions: 2, ActiveDays: 1, MessagesFromMe: 5},  // one-off: excluded
			"grok":   {Sessions: 1, ActiveDays: 1, MessagesFromMe: 2},  // one-off: excluded
		},
		Total: Stats{Sessions: 17, MessagesFromMe: 117, LongestFocusMinutes: 45, ActiveDays: 8},
	}
	if got := countedAgentsUsed(threeAgents); got != 3 {
		t.Fatalf("countedAgentsUsed = %d, want 3", got)
	}
	if ids := highlightIDs(computeHighlights(threeAgents)); !slices.Equal(ids, []string{"messages", "active_days", "longest_focus"}) {
		t.Fatalf("3 qualifying agents must not qualify agents_used: got %v", ids)
	}

	// Adding a 4th qualifying agent (including a generic future agent key) qualifies with count 4.
	fourAgents := threeAgents
	fourAgents.Agents = map[string]Stats{
		"claude":     {Sessions: 4, ActiveDays: 5, MessagesFromMe: 80},
		"codex":      {Sessions: 3, ActiveDays: 1, MessagesFromMe: 20},
		"cursor":     {Sessions: 1, ActiveDays: 2, MessagesFromMe: 10},
		"cursor_cli": {Sessions: 3, ActiveDays: 1, MessagesFromMe: 15},
		"grok":       {Sessions: 2, ActiveDays: 1, MessagesFromMe: 2}, // still excluded
	}
	if got := countedAgentsUsed(fourAgents); got != 4 {
		t.Fatalf("countedAgentsUsed = %d, want 4", got)
	}
	got := computeHighlights(fourAgents)
	// Sessions stay under 5 so the biggest-count pool does not steal slot 3.
	if !slices.Equal(highlightIDs(got), []string{"messages", "agents_used", "longest_focus"}) || got[1].Value != 4 || got[1].Display != "4 agents" {
		t.Fatalf("4 qualifying agents must qualify with filtered count 4: got %+v", got)
	}
}

func TestHighlightsTimeFillsRemainingSlotsOnly(t *testing.T) {
	// With volume + agents_used + max_concurrent_sessions (3 slots full), time is omitted.
	// Agent sessions stay under 5 so agents_used_min_5 does not outrank MaxSessions.
	full := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 3, ActiveDays: 5, MessagesFromMe: 50},
			"codex":  {Sessions: 3, ActiveDays: 5, MessagesFromMe: 50},
			"cursor": {Sessions: 3, ActiveDays: 5, MessagesFromMe: 50},
			"pi":     {Sessions: 3, ActiveDays: 5, MessagesFromMe: 50},
		},
		Total:       Stats{Sessions: 12, MessagesFromMe: 200, LongestFocusMinutes: 180, ActiveDays: 20},
		Overlap:     &Overlap{MaxSessions: 3},
		highlightIn: highlightInput{busiestDayMessages: 50, longestStreak: 10},
	}
	if ids := highlightIDs(computeHighlights(full)); !slices.Equal(ids, []string{"messages", "agents_used", "max_concurrent_sessions"}) {
		t.Fatalf("full 3 slots must omit time: got %v", ids)
	}

	// Without a biggest-count candidate and with 1 slot left, longest_focus fills slot 3.
	oneSlot := full
	oneSlot.Overlap = nil
	if ids := highlightIDs(computeHighlights(oneSlot)); !slices.Equal(ids, []string{"messages", "agents_used", "longest_focus"}) {
		t.Fatalf("1 open slot must take longest_focus: got %v", ids)
	}

	// If longest_focus is 0 and busiest_day qualifies, busiest_day fills slot 3.
	busiestFallback := oneSlot
	busiestFallback.Total.LongestFocusMinutes = 0
	if ids := highlightIDs(computeHighlights(busiestFallback)); !slices.Equal(ids, []string{"messages", "agents_used", "busiest_day"}) {
		t.Fatalf("busiest_day should fill remaining slot when longest_focus is 0: got %v", ids)
	}

	// With volume + 2 open slots (no agents/models/days/overlap? wait: busiest_day requires ActiveDays >= 2,
	// so when agents_used qualifies and focus == 0, only busiest_day fills slot 3; when volume is absent and
	// agents_used qualifies, BOTH longest_focus and busiest_day fill slots 2 and 3).
	twoTimeSlots := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 3, ActiveDays: 5},
			"codex":  {Sessions: 3, ActiveDays: 5},
			"cursor": {Sessions: 3, ActiveDays: 5},
			"pi":     {Sessions: 3, ActiveDays: 5},
		},
		Total:       Stats{LongestFocusMinutes: 90, ActiveDays: 10},
		highlightIn: highlightInput{busiestDayMessages: 25},
	}
	if ids := highlightIDs(computeHighlights(twoTimeSlots)); !slices.Equal(ids, []string{"agents_used", "longest_focus", "busiest_day"}) {
		t.Fatalf("2 open slots should take longest_focus then busiest_day: got %v", ids)
	}
}

func TestHighlightsLightUsersAndEdgeCases(t *testing.T) {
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

	// Only 1 qualifying day stat (active_days vs longest_streak share the days slot): hidden.
	onlyDays := Report{
		Total:       Stats{ActiveDays: 20},
		highlightIn: highlightInput{longestStreak: 7},
	}
	if got := computeHighlights(onlyDays); len(got) != 0 {
		t.Fatalf("only days should hide section (<2 qualifying): got %+v", got)
	}

	// Light user with tokens and 1 active day: selects messages and sessions below the token threshold.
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
	if !slices.Equal(highlightIDs(got), []string{"messages", "sessions"}) {
		t.Fatalf("light with tokens: %+v", got)
	}
	if got[0].Display != "8 messages" || got[1].Display != "2 sessions" {
		t.Fatalf("displays: %+v", got)
	}

	// Light user without tokens: messages + sessions.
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
	if ids := highlightIDs(computeHighlights(lightNoTokens)); !slices.Equal(ids, []string{"messages", "sessions"}) {
		t.Fatalf("light no tokens: %v", ids)
	}

	// Missing time: volume + days -> 2 highlights.
	noTime := Report{
		Agents: map[string]Stats{
			"claude": {Sessions: 12, MessagesFromMe: 40, Tokens: &Tokens{Total: 50_000}},
		},
		Total: Stats{
			Sessions:       12,
			MessagesFromMe: 40,
			ActiveDays:     10,
			Tokens:         &Tokens{Total: 50_000},
		},
		highlightIn: highlightInput{longestStreak: 4},
	}
	if ids := highlightIDs(computeHighlights(noTime)); !slices.Equal(ids, []string{"messages", "active_days"}) {
		t.Fatalf("missing time: %v", ids)
	}
}

func TestHighlightsDaysTieAndVolumeFallbacks(t *testing.T) {
	// Days tie (active_days == longest_streak): longest_streak wins.
	daysTie := Report{
		Total:       Stats{Sessions: 5, MessagesFromMe: 20, LongestFocusMinutes: 45, ActiveDays: 14},
		highlightIn: highlightInput{longestStreak: 14},
	}
	if ids := highlightIDs(computeHighlights(daysTie)); !slices.Equal(ids, []string{"messages", "longest_streak", "longest_focus"}) {
		t.Fatalf("days tie: %v", ids)
	}

	// active_days > longest_streak: active_days wins.
	daysGreater := daysTie
	daysGreater.Total.ActiveDays = 25
	if ids := highlightIDs(computeHighlights(daysGreater)); !slices.Equal(ids, []string{"messages", "active_days", "longest_focus"}) {
		t.Fatalf("days greater: %v", ids)
	}

	// Tokens unavailable via nil / Total.Unavailable / all-agents unavailable -> falls back to messages.
	nilTokens := Report{
		Agents: map[string]Stats{"cursor": {Sessions: 10, MessagesFromMe: 50, Unavailable: []string{"tokens"}}},
		Total:  Stats{Sessions: 10, MessagesFromMe: 50, LongestFocusMinutes: 30, ActiveDays: 5},
	}
	if ids := highlightIDs(computeHighlights(nilTokens)); !slices.Equal(ids, []string{"messages", "active_days", "longest_focus"}) {
		t.Fatalf("nil tokens: %v", ids)
	}
	markedUnavailable := nilTokens
	markedUnavailable.Total.Tokens = &Tokens{Total: 999_999}
	markedUnavailable.Total.Unavailable = []string{"tokens"}
	if ids := highlightIDs(computeHighlights(markedUnavailable)); !slices.Equal(ids, []string{"messages", "active_days", "longest_focus"}) {
		t.Fatalf("marked unavailable on total: %v", ids)
	}
	allUntracked := nilTokens
	allUntracked.Total.Tokens = &Tokens{Total: 999_999}
	if ids := highlightIDs(computeHighlights(allUntracked)); !slices.Equal(ids, []string{"messages", "active_days", "longest_focus"}) {
		t.Fatalf("all agents untracked: %v", ids)
	}

	// Volume fallback: sessions -> longest_back_and_forth.
	sessionsOnly := Report{
		Total: Stats{Sessions: 9, LongestBackAndForth: 18},
	}
	if ids := highlightIDs(computeHighlights(sessionsOnly)); !slices.Equal(ids, []string{"sessions", "longest_back_and_forth"}) {
		t.Fatalf("sessions fallback: %v", ids)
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
	// Three sessions start on May 1/2/3 (one each) and one on May 5, one on May 6:
	// busiest day by session starts is 1. Messages still peak at 5 on May 5.
	if in.longestStreak != 3 || in.busiestDayMessages != 5 || in.busiestDaySessions != 1 {
		t.Fatalf("got %+v, want streak 3 busiestDayMessages 5 busiestDaySessions 1", in)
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
	if got := HighlightLines["total_tokens"]; got != "Tokens spun through your whole agent crew." {
		t.Errorf("total_tokens caption = %q", got)
	}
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

func TestHighlightsPartialTokensThreshold(t *testing.T) {
	for _, known := range []int64{
		wrappedTokenHighlightThreshold - 1,
		wrappedTokenHighlightThreshold,
		wrappedTokenHighlightThreshold + wrappedTokenHighlightThreshold/5,
	} {
		r := Report{
			Agents: map[string]Stats{
				"claude": {Tokens: &Tokens{Total: known - 1}},
				"codex":  {Tokens: &Tokens{Total: 1}},
				"cursor": {Unavailable: []string{"tokens"}},
				"pi":     {Tokens: &Tokens{}},
			},
			Total: Stats{MessagesFromMe: 10, Sessions: 2, Tokens: &Tokens{Total: known}},
		}
		got := computeHighlights(r)
		i := slices.Index(highlightIDs(got), "total_tokens")
		if known < wrappedTokenHighlightThreshold {
			if i >= 0 {
				t.Errorf("partial total %d unexpectedly qualified", known)
			}
			continue
		}
		if i != 0 || got[i].Value != known || got[i].Display != formatTokensHighlight(known) {
			t.Errorf("expected observed token total %d in %+v", known, got)
		}
	}
}

func TestVolumeCandidatesCompleteBelowTokenThreshold(t *testing.T) {
	s := Stats{Tokens: &Tokens{Total: wrappedTokenHighlightThreshold - 1}, MessagesFromMe: 10, Sessions: 2, LongestBackAndForth: 3}
	r := Report{Agents: map[string]Stats{"claude": s}, Total: s}
	want := []string{"messages", "sessions", "longest_back_and_forth"}
	for i := range want {
		if got := highlightIDs(volumeCandidates(r)); !slices.Equal(got, want[i:]) {
			t.Fatalf("got %v, want %v", got, want[i:])
		}
		if i == 0 {
			r.Total.MessagesFromMe = 0
		} else {
			r.Total.Sessions = 0
		}
	}
}
