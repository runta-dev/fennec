package main

import (
	"encoding/json"
	"os"

	"fennec/internal/wrapped"
	"fennec/internal/wrapped/render"
)

func main() {
	rank := []string{"gpt-6-astra", "gpt-5.6-sol", "claude-opus-5-5", "claude-fable-5-2", "claude-opus-5", "grok-4.6", "unknown", "gemini-4-neon", "grok-4.7", "gpt-6.2-astra", "gpt-5.5", "composer-1", "overflow"}
	share := func(model string, percent float64) wrapped.ModelShare {
		return wrapped.ModelShare{Model: model, Label: wrapped.ModelLabel(model), Percent: percent}
	}
	periods := []wrapped.ModelPeriod{
		{Label: "Sep", Model: rank[0], Name: wrapped.ModelLabel(rank[0]), Parts: []wrapped.ModelShare{share(rank[0], 70), share(rank[1], 20), share(rank[2], 10)}},
		{Label: "Oct", Model: rank[0], Name: wrapped.ModelLabel(rank[0]), Parts: []wrapped.ModelShare{share(rank[0], 60), share(rank[1], 15), share(rank[2], 15), share(rank[7], 10)}},
		{Label: "Nov", Model: rank[3], Name: wrapped.ModelLabel(rank[3]), Parts: []wrapped.ModelShare{share(rank[3], 40), share(rank[0], 30), share(rank[7], 20), share(rank[2], 10)}},
		{Label: "Dec", Model: rank[0], Name: wrapped.ModelLabel(rank[0]), Parts: []wrapped.ModelShare{share(rank[0], 40), share(rank[7], 25), share(rank[3], 20), share(rank[12], 15)}},
	}
	rows := []wrapped.AgentModels{
		{Agent: "claude", Split: []wrapped.ModelShare{share(rank[3], 80.7), share(rank[2], 19.3)}},
		{Agent: "codex", Split: []wrapped.ModelShare{share(rank[0], 77.2), share(rank[1], 17.4), share(rank[6], 3.7), share(rank[9], 1.7), share("others", 0)}},
		{Agent: "cursor", Split: []wrapped.ModelShare{share(rank[2], 53.3), share(rank[4], 17.9), share(rank[5], 13.6), share(rank[8], 7.8), share("others", 7.4)}},
		{Agent: "pi", Split: []wrapped.ModelShare{share(rank[7], 99.8), share(rank[10], 0.2), share(rank[8], 0), share(rank[0], 0), share("others", 0)}},
	}
	report := wrapped.Report{Year: 2026}
	for _, id := range wrapped.CardOrder {
		card := wrapped.Card{ID: id, Speaker: "claude"}
		switch id {
		case "models":
			card.Lines = []string{"Your most-used model", "GPT 6 Astra", "You tried thirteen models this year."}
			card.Vars = map[string]any{"ranked_models": rank, "time_periods": periods}
		case "models_by_agent":
			card.Lines = []string{"The Matchmaker", "the right model for every agent.", "4 agents · 13 models"}
			card.Footnote = "Each figure is within that agent."
			card.Vars = map[string]any{"ranked_models": rank, "rows": rows}
		case "tokens":
			card.Lines = []string{"Your crew went through", "at least 4.1 billion tokens.", "", "Your agents re-read your context to keep up with you."}
			card.Vars = map[string]any{"rows": []map[string]any{
				{"agent": "codex", "part_pct": 67}, {"agent": "claude", "part_pct": 33},
				{"agent": "pi", "part_pct": 0}, {"agent": "cursor", "untracked": true, "line": wrapped.NotTracked},
			}}
		}
		report.Cards = append(report.Cards, card)
	}
	pages := map[string]string{}
	for index, card := range report.Cards {
		if card.ID != "models" && card.ID != "models_by_agent" && card.ID != "tokens" {
			continue
		}
		page, err := render.Card(report, index+1)
		if err != nil {
			panic(err)
		}
		pages[card.ID] = string(page)
	}
	if err := json.NewEncoder(os.Stdout).Encode(pages); err != nil {
		panic(err)
	}
}
