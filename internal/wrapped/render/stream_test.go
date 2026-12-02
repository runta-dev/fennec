package render

import (
	"strings"
	"testing"

	"fennec/internal/wrapped"
)

func TestColumnsSVG(t *testing.T) {
	periods := []wrapped.ModelPeriod{
		{Key: "2026-09", Label: "Sep", Model: "gpt-5.3", Name: "GPT 5.3", Parts: []wrapped.ModelShare{{Model: "gpt-5.3", Label: "GPT 5.3", Percent: 70}, {Model: "grok-code", Label: "Grok Code", Percent: 30}}},
		{Key: "2026-10", Label: "Oct", Missing: true, Name: wrapped.NotInLocalHistory},
		{Key: "2026-11", Label: "Nov", Model: "composer-1", Name: "Composer 1", Parts: []wrapped.ModelShare{{Model: "composer-1", Label: "Composer 1", Percent: 55}, {Model: "gpt-5.3", Label: "GPT 5.3", Percent: 45}}},
		{Key: "2026-12", Label: "Dec so far", Model: "composer-1", Name: "Composer 1", Parts: []wrapped.ModelShare{{Model: "composer-1", Label: "Composer 1", Percent: 100}}},
	}
	svg := string(columnsSVG(periods, nil))
	for _, want := range []string{`<svg class="cols"`, "<rect", "Dec so far", wrapped.NotInLocalHistory, `class="gap"`, "GPT 5.3", "Composer 1", "70%", "100%",
		`fill="#f07818"`, `fill="` + lighten("#7b4dff", 0.5) + `"`} {
		if !strings.Contains(svg, want) {
			t.Errorf("svg lacks %q", want)
		}
	}
	if strings.Contains(svg, "no usage") || strings.Contains(svg, "<script") || strings.Contains(svg, "http") || strings.Contains(svg, "<path") ||
		strings.Contains(svg, `class="col hit"`) || strings.Contains(svg, `opacity="0.55"`) || strings.Contains(svg, `class="top"`) ||
		strings.Contains(svg, " · ") {
		t.Fatal("forbidden")
	}
	if !strings.Contains(svg, `class="seg name"`) || !strings.Contains(svg, `class="seg pct"`) {
		t.Fatal("top model should be a two-line label inside the segment")
	}
	if columnsSVG(nil, nil) != "" || columnsSVG([]wrapped.ModelPeriod{{Label: "Sep", Missing: true, Name: wrapped.NotInLocalHistory}}, nil) != "" {
		t.Fatal("empty chart")
	}
}

func TestTopSegKind(t *testing.T) {
	if got := topSegKind("gpt-5.3", 0.70, 400, 154); got != "two" {
		t.Fatalf("tall segment: %q", got)
	}
	if got := topSegKind("gpt-5.3", 0.579, 50, 154); got != "one" {
		t.Fatalf("short segment: %q", got)
	}
	if got := topSegKind("gpt-5.3", 0.20, 30, 40); got != "" && got != "pct" {
		t.Fatalf("tiny segment: %q", got)
	}
}

func TestLightenTint(t *testing.T) {
	if got := lighten("#f07818", 0.5); got != "#f8bc8c" {
		t.Fatalf("lighten %s", got)
	}
	if lighten("bad", 0.5) != "bad" {
		t.Fatal("passthrough")
	}
}

func TestFlowSeriesFoldsSmallAndTail(t *testing.T) {
	// Seven models at or above minNamedMax plus one below: the cap keeps
	// maxNamedSeries named models and folds the overflow and small model into Other.
	shares := []wrapped.ModelShare{
		{Model: "a", Label: "a", Percent: 17},
		{Model: "b", Label: "b", Percent: 16},
		{Model: "c", Label: "c", Percent: 15},
		{Model: "d", Label: "d", Percent: 14},
		{Model: "e", Label: "e", Percent: 13},
		{Model: "f", Label: "f", Percent: 11},
		{Model: "g", Label: "g", Percent: 10},
		{Model: "h", Label: "h", Percent: 4},
	}
	models, values, ok := flowSeries([]wrapped.ModelPeriod{{Key: "2026-09", Label: "Sep", Parts: shares}})
	if !ok || models[len(models)-1] != "others" || len(models) != maxNamedSeries+1 || values[len(models)-1][0] == 0 {
		t.Fatalf("%v %v", models, values)
	}
	// A tiny model folds into Other even when there is room under the cap.
	small := []wrapped.ModelShare{{Model: "big", Label: "Big", Percent: 92}, {Model: "tiny", Label: "Tiny", Percent: 8}}
	models, values, ok = flowSeries([]wrapped.ModelPeriod{{Key: "2026-09", Label: "Sep", Model: "big", Parts: small}})
	if !ok || len(models) != 2 || models[0] != "big" || models[1] != "others" || values[1][0] < 0.07 {
		t.Fatalf("small fold %v %v", models, values)
	}
}

func TestColorsByRankStable(t *testing.T) {
	rank := []string{"gpt-5.3", "composer-1", "grok-code"}
	a, b := colorsByRank(rank), colorsByRank(rank)
	if a["gpt-5.3"] != b["gpt-5.3"] || a["gpt-5.3"] != modelColors[0] || a["composer-1"] != modelColors[1] || a["others"] != "#c9c9c9" {
		t.Fatalf("%v", a)
	}
}

func TestColumnLegendListsEveryModel(t *testing.T) {
	periods := []wrapped.ModelPeriod{
		{Label: "Sep", Model: "gpt-5.3", Name: "GPT 5.3", Parts: []wrapped.ModelShare{{Model: "gpt-5.3", Percent: 60}, {Model: "grok-code", Percent: 40}}},
		{Label: "Oct", Model: "gpt-5.3", Name: "GPT 5.3", Parts: []wrapped.ModelShare{{Model: "gpt-5.3", Percent: 70}, {Model: "grok-code", Percent: 30}, {Model: "tiny", Percent: 8}}},
	}
	leg := columnLegend(periods, nil)
	got := make([]string, len(leg))
	for i, s := range leg {
		got[i] = s.Label + ":" + s.Color
	}
	// tiny folds into Other. Colors follow overall rank in this fixture
	// (gpt, then grok, then others) when no year rank is passed.
	want := []string{"GPT 5.3:" + modelColors[0], "Grok Code:" + modelColors[1], "Other:#c9c9c9"}
	if len(leg) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("legend %+v want %v", got, want)
	}
}

func TestMultiAgentLegendShowsEveryMeaningfulModel(t *testing.T) {
	// Five models with >= 10% share in at least one month (including a single
	// recent month for Claude Fable 5.2) must all appear in the Card 05 legend.
	base := []wrapped.ModelShare{
		{Model: "gpt-6-astra", Label: "GPT 6 Astra", Percent: 45.3},
		{Model: "gemini-4-neon", Label: "Gemini 4 Neon", Percent: 17.6},
		{Model: "claude-opus-5-5", Label: "Claude Opus 5.5", Percent: 14.1},
		{Model: "gpt-5.6-sol", Label: "GPT 5.6 Sol", Percent: 10.0},
		{Model: "default", Label: "Auto", Percent: 7.1},
		{Model: "gpt-5.6-mini", Label: "GPT 5.6 Mini", Percent: 3.5},
		{Model: "composer-1", Label: "Composer 1", Percent: 2.4},
	}
	nov := []wrapped.ModelShare{
		{Model: "gpt-6-astra", Label: "GPT 6 Astra", Percent: 33.5},
		{Model: "claude-fable-5-2", Label: "Claude Fable 5.2", Percent: 20.9},
		{Model: "gemini-4-neon", Label: "Gemini 4 Neon", Percent: 13.0},
		{Model: "claude-opus-5-5", Label: "Claude Opus 5.5", Percent: 10.4},
		{Model: "gpt-5.6-sol", Label: "GPT 5.6 Sol", Percent: 7.4},
		{Model: "default", Label: "Auto", Percent: 5.2},
		{Model: "claude-sonnet-5-5", Label: "Claude Sonnet 5.5", Percent: 5.2},
		{Model: "gpt-5.6-mini", Label: "GPT 5.6 Mini", Percent: 2.6},
		{Model: "composer-1", Label: "Composer 1", Percent: 1.7},
	}
	periods := []wrapped.ModelPeriod{
		{Key: "2026-09", Label: "Sep", Model: "gpt-6-astra", Name: "GPT 6 Astra", Parts: base},
		{Key: "2026-10", Label: "Oct", Model: "gpt-6-astra", Name: "GPT 6 Astra", Parts: base},
		{Key: "2026-11", Label: "Nov", Model: "gpt-6-astra", Name: "GPT 6 Astra", Parts: nov},
		{Key: "2026-12", Label: "Dec", Model: "gpt-6-astra", Name: "GPT 6 Astra", Parts: base},
	}
	rank := []string{"gpt-6-astra", "gemini-4-neon", "claude-opus-5-5", "gpt-5.6-sol", "claude-fable-5-2"}
	leg := columnLegend(periods, rank)
	labels := make([]string, len(leg))
	for i, s := range leg {
		labels[i] = s.Label
	}
	for _, want := range []string{"GPT 6 Astra", "Gemini 4 Neon", "Claude Opus 5.5", "GPT 5.6 Sol", "Claude Fable 5.2"} {
		found := false
		for _, got := range labels {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("legend %v missing meaningful model %q", labels, want)
		}
	}
}
