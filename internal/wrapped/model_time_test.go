package wrapped

import (
	"slices"
	"strings"
	"testing"
)

func modelStats(byMonth map[string]map[string]int) *ModelStats {
	byModel := map[string]int{}
	topMonth := map[string]string{}
	uses := 0
	for month, counts := range byMonth {
		topMonth[month] = top(counts)
		for model, n := range counts {
			byModel[model] += n
			uses += n
		}
	}
	return &ModelStats{Uses: uses, ByModel: byModel, TopByMonth: topMonth, ByMonth: byMonth, Top: top(byModel), Days: 3}
}

func agentStats(msgs int, first, last string, byMonth map[string]map[string]int) Stats {
	return Stats{MessagesFromMe: msgs, FirstDate: first, LastDate: last, Models: modelStats(byMonth)}
}

func periodsByKey(periods []ModelPeriod) map[string]ModelPeriod {
	out := map[string]ModelPeriod{}
	for _, p := range periods {
		out[p.Key] = p
	}
	return out
}

func TestModelTimeGrain(t *testing.T) {
	// Four quarters with data: quarterly, including a gap quarter in the span.
	if g, keys := modelTimeGrain([]string{"2026-01", "2026-04", "2026-07", "2026-12"}); g != TimeGrainQuarter ||
		!slices.Equal(keys, []string{"2026-Q1", "2026-Q2", "2026-Q3", "2026-Q4"}) {
		t.Fatalf("four quarters: %s %v", g, keys)
	}
	// A few consecutive months: monthly, first-to-last inclusive.
	if g, keys := modelTimeGrain([]string{"2026-09", "2026-10", "2026-11", "2026-12"}); g != TimeGrainMonth ||
		!slices.Equal(keys, []string{"2026-09", "2026-10", "2026-11", "2026-12"}) {
		t.Fatalf("fall months: %s %v", g, keys)
	}
	// A gap that still covers at least half the span stays monthly.
	if g, keys := modelTimeGrain([]string{"2026-09", "2026-11", "2026-12"}); g != TimeGrainMonth ||
		!slices.Equal(keys, []string{"2026-09", "2026-10", "2026-11", "2026-12"}) {
		t.Fatalf("month gap: %s %v", g, keys)
	}
	// One month, or a sparse scatter (Jan and Dec), fall back to the year total.
	if g, keys := modelTimeGrain([]string{"2026-11"}); g != TimeGrainYear || keys != nil {
		t.Fatalf("one month: %s %v", g, keys)
	}
	if g, keys := modelTimeGrain([]string{"2026-01", "2026-12"}); g != TimeGrainYear || keys != nil {
		t.Fatalf("sparse: %s %v", g, keys)
	}
	if g, keys := modelTimeGrain(nil); g != TimeGrainYear || keys != nil {
		t.Fatalf("empty: %s %v", g, keys)
	}
}

// Quarter tops sum the month counts, so a late burst can beat two earlier
// month winners.
func TestModelTimeQuarterAggregatesCounts(t *testing.T) {
	r := Report{Year: 2026, Agents: map[string]Stats{
		"codex": agentStats(20, "2026-01-10", "2026-12-20", map[string]map[string]int{
			"2026-01": {"model-a": 3, "model-b": 1},
			"2026-02": {"model-a": 3, "model-b": 1},
			"2026-03": {"model-a": 1, "model-b": 10}, // month winner B; Q1 counts: A=7, B=12
			"2026-04": {"model-a": 5},
			"2026-07": {"model-a": 5},
			"2026-10": {"model-a": 5},
		}),
	}}
	grain, periods, _ := modelTime(r)
	if grain != TimeGrainQuarter || len(periods) != 4 {
		t.Fatalf("grain %s periods %+v", grain, periods)
	}
	by := periodsByKey(periods)
	if by["2026-Q1"].Model != "model-b" || by["2026-Q1"].Label != "Jan\u2013Mar" {
		t.Fatalf("Q1 must follow counts, not month winners: %+v", by["2026-Q1"])
	}
	if by["2026-Q2"].Model != "model-a" || by["2026-Q2"].Missing || by["2026-Q4"].Label != "Oct\u2013Dec so far" {
		t.Fatalf("other quarters %+v", periods)
	}
}

// A typical span of a few months is listed month by month.
func TestModelTimeMonths(t *testing.T) {
	r := Report{Year: 2026, Total: Stats{LastDate: "2026-12-01"}, Agents: map[string]Stats{
		"codex":  agentStats(40, "2026-09-01", "2026-11-30", map[string]map[string]int{"2026-09": {"gpt-a": 8}, "2026-10": {"gpt-a": 8}, "2026-11": {"gpt-a": 4}}),
		"cursor": agentStats(30, "2026-09-16", "2026-12-01", map[string]map[string]int{"2026-09": {"cursor-a": 4}, "2026-10": {"cursor-a": 4}, "2026-11": {"cursor-a": 4}, "2026-12": {"cursor-a": 2}}),
		"claude": agentStats(10, "2026-11-30", "2026-11-30", map[string]map[string]int{"2026-11": {"claude-a": 6}}),
	}}
	grain, periods, note := modelTime(r)
	if grain != TimeGrainMonth || !note || len(periods) != 4 {
		t.Fatalf("grain %s note %v periods %+v", grain, note, periods)
	}
	if periods[0].Key != "2026-09" || periods[0].Label != "Sep" || periods[3].Key != "2026-12" || periods[3].Label != "Dec so far" || periods[3].Missing {
		t.Fatalf("labels %+v", periods)
	}
	for _, p := range periods[:3] {
		if p.Missing || p.Name == NotInLocalHistory {
			t.Fatalf("unexpected gap %+v", p)
		}
	}
}

func TestModelTimeAggregate(t *testing.T) {
	r := Report{Agents: map[string]Stats{
		"claude": agentStats(8, "2026-11-30", "2026-11-30", map[string]map[string]int{"2026-11": {"claude-a": 3}}),
	}}
	grain, periods, note := modelTime(r)
	if grain != TimeGrainYear || periods != nil || note {
		t.Fatalf("short: %s %+v note %v", grain, periods, note)
	}
	// Jan and December only is too sparse for a month list.
	r = Report{Agents: map[string]Stats{
		"codex": agentStats(8, "2026-01-15", "2026-12-15", map[string]map[string]int{"2026-01": {"gpt-a": 2}, "2026-12": {"gpt-b": 2}}),
	}}
	grain, periods, note = modelTime(r)
	if grain != TimeGrainYear || periods != nil || note {
		t.Fatalf("sparse: %s %+v note %v", grain, periods, note)
	}
}

func TestModelTimeEmptyPeriod(t *testing.T) {
	r := Report{Year: 2026, Agents: map[string]Stats{
		"pi": agentStats(12, "2026-09-02", "2026-12-10", map[string]map[string]int{
			"2026-09": {"pi-a": 4},
			"2026-11": {"pi-b": 4},
			"2026-12": {"pi-b": 2},
		}),
	}}
	grain, periods, _ := modelTime(r)
	if grain != TimeGrainMonth || len(periods) != 4 {
		t.Fatalf("grain %s %+v", grain, periods)
	}
	by := periodsByKey(periods)
	if !by["2026-10"].Missing || by["2026-10"].Name != NotInLocalHistory || by["2026-10"].Model != "" {
		t.Fatalf("October must be not in local history: %+v", by["2026-10"])
	}
	if by["2026-09"].Missing || by["2026-11"].Model != "pi-b" {
		t.Fatalf("recorded months %+v", periods)
	}
}

// Every collected agent can contribute; agents with no model field are
// skipped; an unknown future agent still affects the tops and not the grain.
func TestModelTimeManyAgents(t *testing.T) {
	r := Report{Year: 2026, Agents: map[string]Stats{
		"claude": agentStats(8, "2026-11-30", "2026-11-30", map[string]map[string]int{"2026-11": {"claude-a": 10}}),
		"codex":  agentStats(20, "2026-09-01", "2026-11-30", map[string]map[string]int{"2026-09": {"gpt-a": 10}, "2026-10": {"gpt-a": 10}, "2026-11": {"gpt-a": 2}}),
		"cursor": agentStats(16, "2026-09-16", "2026-12-01", map[string]map[string]int{"2026-09": {"cursor-a": 4}, "2026-10": {"cursor-a": 4}, "2026-11": {"cursor-a": 4}, "2026-12": {"cursor-a": 4}}),
		"grok":   agentStats(6, "2026-09-20", "2026-09-20", map[string]map[string]int{"2026-09": {"grok-a": 1}}),
		"pi":     agentStats(10, "2026-10-05", "2026-10-20", map[string]map[string]int{"2026-10": {"pi-a": 5}}),
		"kimi":   {MessagesFromMe: 40, FirstDate: "2026-01-01", LastDate: "2026-12-01", Unavailable: []string{"models"}},
		"agy":    {MessagesFromMe: 40, FirstDate: "2026-02-01", LastDate: "2026-11-01", Unavailable: []string{"models"}},
		// A new agent is included without changing the grain function.
		"nova": agentStats(50, "2026-12-01", "2026-12-01", map[string]map[string]int{"2026-12": {"nova-a": 9}}),
	}}
	// Kimi and Antigravity would stretch the span to January if they were counted.
	grain, periods, note := modelTime(r)
	if grain != TimeGrainMonth || !note {
		t.Fatalf("grain %s note %v (kimi/agy must not stretch the span)", grain, note)
	}
	if len(periods) != 4 || periods[0].Key != "2026-09" || periods[3].Key != "2026-12" {
		t.Fatalf("span %+v", periods)
	}
	by := periodsByKey(periods)
	if by["2026-12"].Model != "nova-a" {
		t.Fatalf("new agent should win December: %+v", by["2026-12"])
	}
	c, ok := modelsCard(r)
	if !ok {
		t.Fatal("no card")
	}
	if c.Vars["time_grain"] != TimeGrainMonth {
		t.Fatalf("card grain %v", c.Vars["time_grain"])
	}
	rows := c.Vars["time_periods"].([]ModelPeriod)
	if len(rows) != 4 || rows[2].Key != "2026-11" {
		t.Fatalf("card periods %+v", rows)
	}
	if c.Vars["time_headline"] != "Sep you mostly used GPT A; by Dec it was Nova A" {
		t.Fatalf("headline %q", c.Vars["time_headline"])
	}
	if anyDigit.MatchString(c.Lines[0]) {
		t.Fatal("digits in models copy")
	}
	if !containsString(c.Footnote, ClaudeCleanupNote) || anyDigit.MatchString(strings.Replace(c.Footnote, ClaudeCleanupNote, "", 1)) {
		t.Fatalf("footnote %q", c.Footnote)
	}
	ba, ok := modelsByAgentCard(r)
	if !ok {
		t.Fatal("no by-agent card")
	}
	missing, _ := ba.Vars["unavailable"].([]string)
	if !slices.Equal(missing, []string{"Kimi", "Antigravity"}) {
		t.Fatalf("unavailable %v", missing)
	}
	if ba.Lines[0] != MatchmakerName || ba.Lines[2] != "6 agents · 6 models" {
		t.Fatalf("hero %q", ba.Lines[0])
	}
	tops := ba.Vars["rows"].([]AgentModels)
	for _, a := range tops {
		if a.Agent == "kimi" || a.Agent == "agy" || len(a.Split) == 0 {
			t.Fatalf("untracked agent in rows %+v", a)
		}
	}
	if !containsRow(tops, "nova") || !containsRow(tops, "pi") || !containsRow(tops, "grok") {
		t.Fatalf("rows %+v", tops)
	}
	if len(rows[3].Parts) == 0 || rows[3].Model == "" {
		t.Fatalf("December needs shares %+v", rows[3])
	}
}

func containsRow(rows []AgentModels, id string) bool {
	for _, a := range rows {
		if a.Agent == id {
			return true
		}
	}
	return false
}

func TestShiftHeadline(t *testing.T) {
	if got := shiftHeadline([]ModelPeriod{
		{Label: "Sep", Model: "gpt-a", Name: "GPT A"},
		{Label: "Oct", Model: "gpt-a", Name: "GPT A"},
		{Label: "Nov", Model: "gpt-a", Name: "GPT A"},
		{Label: "Dec so far", Model: "composer-1", Name: "Composer 1"},
	}); got != "Sep you mostly used GPT A; by Dec it was Composer 1" {
		t.Fatalf("switch: %q", got)
	}
	if got := shiftHeadline([]ModelPeriod{
		{Label: "Sep", Model: "gpt-a", Name: "GPT A"},
		{Label: "Oct", Missing: true, Name: NotInLocalHistory},
		{Label: "Nov", Model: "gpt-a", Name: "GPT A"},
		{Label: "Dec so far", Model: "gpt-a", Name: "GPT A"},
	}); got != "You stayed loyal: GPT A" {
		t.Fatalf("loyal across a gap: %q", got)
	}
	if got := shiftHeadline(nil); got != "" {
		t.Fatalf("empty: %q", got)
	}
}

func containsString(s, sub string) bool { return strings.Contains(s, sub) }

func TestClaudeCleanupNoteOnCard(t *testing.T) {
	r := Report{Agents: map[string]Stats{
		"claude": agentStats(8, "2026-11-30", "2026-11-30", map[string]map[string]int{"2026-11": {"claude-a": 3}}),
		"codex":  agentStats(20, "2026-09-01", "2026-11-30", map[string]map[string]int{"2026-09": {"gpt-a": 4}, "2026-10": {"gpt-a": 4}, "2026-11": {"gpt-a": 4}}),
	}}
	c, _ := modelsCard(r)
	if !containsString(c.Footnote, ClaudeCleanupNote) {
		t.Fatalf("missing cleanup note: %q", c.Footnote)
	}
	// A long Claude history does not get the note.
	r.Agents["claude"] = agentStats(20, "2026-09-01", "2026-12-01", map[string]map[string]int{
		"2026-09": {"claude-a": 2}, "2026-10": {"claude-a": 2}, "2026-11": {"claude-a": 2}, "2026-12": {"claude-a": 2},
	})
	c, _ = modelsCard(r)
	if containsString(c.Footnote, ClaudeCleanupNote) {
		t.Fatalf("unexpected note: %q", c.Footnote)
	}
}

func TestPeriodShares(t *testing.T) {
	got := periodShares(map[string]float64{"gpt-a": 75, "cursor-a": 25, "auto": 0})
	if len(got) != 2 || got[0] != (ModelShare{"gpt-a", "GPT A", 75}) || got[1].Model != "cursor-a" || got[1].Percent != 25 {
		t.Fatalf("%+v", got)
	}
	if periodShares(nil) != nil {
		t.Fatal("empty")
	}
}
