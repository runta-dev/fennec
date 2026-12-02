package owner

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestTokenReportBoundariesAndMixedWakes(t *testing.T) {
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	var input strings.Builder
	for index, value := range []int{10, 20, 30, 1000} {
		record := usageRecord{At: start.Add(time.Duration(index) * time.Minute), Model: "test", Calls: Calls{Calls: 1, Input: value, CacheRead: 100, CacheWrite: 5, Output: 2}, WakeTypes: []string{"human", "thread_event"}}
		if index == 0 {
			record.Components = map[string]float64{"system": 10, "tool_results": 20}
		}
		if index == 1 {
			record.Components = map[string]float64{"system": 20}
		}
		json.NewEncoder(&input).Encode(record)
	}
	report, err := ReadTokenReport(strings.NewReader(input.String()), start, start.Add(3*time.Minute), nil)
	if err != nil {
		t.Fatal(err)
	}
	group := report.Groups["all"]
	if group.Runs != 3 || group.Metrics["input"].Mean != 20 || group.Metrics["input"].Median != 20 || group.Metrics["prompt"].Mean != 125 {
		t.Fatalf("wrong totals: %+v", group)
	}
	if report.Groups["wake/human+thread_event"].Runs != 3 || report.Groups["wake/human"].Runs != 0 {
		t.Fatal("mixed runs counted twice")
	}
	if group.ComponentRuns != 2 || group.Components["tool_results"].Mean != 10 {
		t.Fatalf("missing components must count as zero only for instrumented runs: %+v", group)
	}
}

func TestTokenReportLegacyAndIncompleteTail(t *testing.T) {
	start := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	record := usageRecord{At: start, Turns: 1, Messages: 1}
	data, _ := json.Marshal(record)
	history := []board.MainMessage{{ID: 1, At: start.Add(-time.Second), Wake: &board.OwnerWake{Ingestion: board.AgendaName}}}
	read := func(text string) (TokenReport, error) {
		return ReadTokenReport(strings.NewReader(text), start, start.Add(time.Hour), history)
	}
	report, err := read(string(data) + "\n{\"at\":")
	if err != nil || !report.IncompleteTail || report.Groups["wake/work_session"].Inferred != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if _, err := read(string(data) + "\ninvalid\n"); err == nil {
		t.Fatal("corruption hidden")
	}
	history[0].At = start.Add(-6 * time.Second)
	report, err = read(string(data) + "\n")
	if err != nil || report.Groups["wake/unknown"].Runs != 1 {
		t.Fatal("old messages misattributed")
	}
	if result := tokenStatistic([]float64{4, 2}); result.Median != 3 {
		t.Fatal(result)
	}
}

func TestTokenComponentsAndWakeSources(t *testing.T) {
	text := "# The person's taste\n# Taste\nKeep this.\n# Earlier in the project's channel\nHistory.\n# The project right now\nBoard.\n# New messages from the person\nHello.\n"
	parts := promptComponents([]chatMessage{{Role: "user", Content: []map[string]any{{"type": "text", "text": text}, {"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}}}}, {Role: "tool", Content: "result"}})
	var sum float64
	for name, value := range parts {
		if name != "tool_schemas" {
			sum += value
		}
	}
	if math.Abs(sum-estimatedTextTokens(text+"result")) > .001 {
		t.Fatalf("text lost or counted twice: %v", parts)
	}
	if parts["agenda_taste"] != estimatedTextTokens("# The person's taste\n# Taste\nKeep this.\n") || parts["tool_results"] == 0 || parts["channel_history"] == 0 {
		t.Fatal(parts)
	}
	var record usageRecord
	record.addWakes([]board.MainMessage{{ID: 1}, {ID: 2, Event: &board.MainEvent{}}, {ID: 3, Wake: &board.OwnerWake{Ingestion: board.DemandReviewName}}})
	record.addWakes([]board.MainMessage{{ID: 4}})
	if strings.Join(record.WakeTypes, "+") != "demand_review+human+thread_event" || len(record.MessageIDs) != 4 {
		t.Fatal(record)
	}
	data, _ := json.Marshal(ownerTools)
	if schemaTokens() != estimatedTextTokens(string(data)) {
		t.Fatal("schema estimate missed init-registered tools")
	}
}

func TestToolResultsAggregateWithoutPromptReplayMultiplication(t *testing.T) {
	start := time.Now()
	var input strings.Builder
	var measured ToolResultStatistic
	measured.Add("a long result")
	measured.Add("short")
	for index := 0; index < 2; index++ {
		json.NewEncoder(&input).Encode(usageRecord{At: start, WakeTypes: []string{"human"}, ToolResults: map[string]ToolResultStatistic{"thread_read": measured}})
	}
	json.NewEncoder(&input).Encode(usageRecord{At: start, WakeTypes: []string{"human"}})
	report, err := ReadTokenReport(strings.NewReader(input.String()), start, start.Add(time.Minute), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"all", "wake/human"} {
		if report.Groups[key].ToolResultRuns != 2 {
			t.Fatal("legacy run counted as instrumented")
		}
		stat := report.Groups[key].ToolResults["thread_read"]
		if stat.Calls != 4 || stat.Bytes != 36 || stat.Tokens != 2*measured.Tokens || stat.MaxTokens != measured.MaxTokens {
			t.Fatalf("%s: %+v", key, stat)
		}
	}
}
