package render

import (
	"bytes"
	"strings"
	"testing"

	"fennec/internal/wrapped"
)

func TestGrokBotAndGrokCLIRender(t *testing.T) {
	xaiSVG, err := assets.ReadFile("assets/xai.svg")
	if err != nil {
		t.Fatal(err)
	}
	botSVG, err := assets.ReadFile("assets/grokbot.svg")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(xaiSVG, botSVG) {
		t.Fatal("grokbot.svg must not reuse xai.svg")
	}
	lower := strings.ToLower(string(botSVG))
	for _, forbidden := range []string{"gradient", "filter", "shadow", "glow", "<defs"} {
		if strings.Contains(lower, forbidden) {
			t.Errorf("grokbot.svg must stay restrained, found %q", forbidden)
		}
	}
	if icons["grok"] != "xai.svg" || icons["grokbot"] != "grokbot.svg" {
		t.Fatalf("icons: grok=%q grokbot=%q", icons["grok"], icons["grokbot"])
	}
	if names["grok"] != "Grok CLI" || names["grokbot"] != "Grok Bot" {
		t.Fatalf("names: grok=%q grokbot=%q", names["grok"], names["grokbot"])
	}

	r := wrapped.Report{
		Year: 2026,
		Agents: map[string]wrapped.Stats{
			"grok": {
				Sessions: 5, ActiveDays: 4, MessagesFromMe: 20, WordsFromMe: 400, Events: 10,
				BusiestHour: 14, BusiestWeekday: "Tuesday", BusiestMonth: "June",
				Tokens:        &wrapped.Tokens{Input: 1000, Output: 500, Total: 1500},
				TokensByModel: map[string]wrapped.Tokens{"grok-4": {Input: 1000, Output: 500, Total: 1500}},
				Models:        &wrapped.ModelStats{Uses: 5, CountedPer: "session", Days: 4, Top: "grok-4", ByModel: map[string]int{"grok-4": 5}},
			},
			"grokbot": {
				Sessions: 8, ActiveDays: 6, MessagesFromMe: 32, WordsFromMe: 620, Events: 16,
				BusiestHour: 16, BusiestWeekday: "Wednesday", BusiestMonth: "June",
				Models:      &wrapped.ModelStats{Uses: 4, CountedPer: "session", Days: 4, Top: "grok-4.7", ByModel: map[string]int{"grok-4.7": 4}},
				Unavailable: []string{"tokens", "attention", "token_spread"},
			},
		},
		Total: wrapped.Stats{
			Sessions: 13, ActiveDays: 9, MessagesFromMe: 52, WordsFromMe: 1020, Events: 26,
			Tokens: &wrapped.Tokens{Input: 1000, Output: 500, Total: 1500},
		},
		Persona: wrapped.Choose(wrapped.PersonaInput{Sessions: 13, TopAgentSessions: 8, Agents: 2, Messages: 52, MedianUnits: 12}),
	}
	// Rebuild cards through ApplyPasted(nil) so card copy uses displayNames.
	if err := r.ApplyPasted(nil); err != nil {
		t.Fatal(err)
	}

	deck, err := Deck(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	page := string(deck)
	for _, want := range []string{"Grok CLI", "Grok Bot", "not tracked locally", `data-agent="grok"`, `data-agent="grokbot"`} {
		if !strings.Contains(page, want) {
			t.Errorf("deck missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(stripTags(page)), "favorite") {
		t.Error("visible copy contains forbidden word favorite")
	}
}
