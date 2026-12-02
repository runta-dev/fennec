package render

import (
	"bytes"
	"image/png"
	"strings"
	"testing"

	"fennec/internal/wrapped"
)

func TestGrokBotAndGrokCLIRender(t *testing.T) {
	if _, err := assets.ReadFile("assets/xai.svg"); err != nil {
		t.Fatal(err)
	}
	botPNG, err := assets.ReadFile("assets/grokbot.png")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(botPNG))
	if err != nil {
		t.Fatalf("grokbot.png decode: %v", err)
	}
	if cfg.Width != 128 || cfg.Height != 128 {
		t.Fatalf("grokbot.png size=%dx%d, want 128x128", cfg.Width, cfg.Height)
	}
	if icons["grok"] != "xai.svg" || icons["grokbot"] != "grokbot.png" {
		t.Fatalf("icons: grok=%q grokbot=%q", icons["grok"], icons["grokbot"])
	}
	if names["grok"] != "Grok CLI" || names["grokbot"] != "Grok Bot" {
		t.Fatalf("names: grok=%q grokbot=%q", names["grok"], names["grokbot"])
	}
	if w := agent("grokbot"); !w.Full || !strings.HasPrefix(string(w.Icon), "data:image/png;base64,") {
		t.Fatalf("grokbot agent icon: full=%v iconPrefix=%q", w.Full, string(w.Icon)[:min(len(w.Icon), 32)])
	}
	if w := agent("grok"); w.Full || !strings.HasPrefix(string(w.Icon), "data:image/svg+xml;base64,") {
		t.Fatalf("grok agent icon: full=%v iconPrefix=%q", w.Full, string(w.Icon)[:min(len(w.Icon), 32)])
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
		Persona: wrapped.Choose(wrapped.PersonaInput{AgentMessages: map[string]int{"grok": 20, "grokbot": 32}, Messages: 52, MedianUnits: 12}),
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
	for _, want := range []string{"Grok CLI", "Grok Bot", "not tracked locally", `data-agent="grok"`, `data-agent="grokbot"`, `<div class="ic full"><img alt="" src="data:image/png;base64,`} {
		if !strings.Contains(page, want) {
			t.Errorf("deck missing %q", want)
		}
	}
	if strings.Contains(strings.ToLower(stripTags(page)), "favorite") {
		t.Error("visible copy contains forbidden word favorite")
	}
}

func TestCrewCardRenderCapsAtFive(t *testing.T) {
	r := wrapped.Report{
		Year: 2026,
		Agents: map[string]wrapped.Stats{
			"grokbot": {Sessions: 28, MessagesFromMe: 140, WordsFromMe: 2800, Events: 28, BusiestHour: 15},
			"claude":  {Sessions: 22, MessagesFromMe: 110, WordsFromMe: 2200, Events: 22, LongestBackAndForth: 14},
			"codex":   {Sessions: 14, MessagesFromMe: 75, WordsFromMe: 1500, Events: 14, BusiestHour: 11},
			"grok":    {Sessions: 14, MessagesFromMe: 40, WordsFromMe: 900, Events: 14, BusiestHour: 18},
			"cursor":  {Sessions: 6, MessagesFromMe: 25, WordsFromMe: 600, Events: 6, BusiestHour: 10},
			"pi":      {Sessions: 2, MessagesFromMe: 5, WordsFromMe: 100, Events: 2},
			"kimi":    {Sessions: 1, MessagesFromMe: 2, WordsFromMe: 40, Events: 1},
		},
		Total:   wrapped.Stats{Sessions: 87, ActiveDays: 30, MessagesFromMe: 397, WordsFromMe: 8140, Events: 87},
		Persona: wrapped.Choose(wrapped.PersonaInput{AgentMessages: map[string]int{"grokbot": 140, "claude": 110, "codex": 75, "grok": 40, "cursor": 25, "pi": 5, "kimi": 2}, Messages: 397, MedianUnits: 20}),
	}
	if err := r.ApplyPasted(nil); err != nil {
		t.Fatal(err)
	}
	cardHTML, err := Card(r, pos(r, "crew"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(cardHTML)
	wantOrder := []string{`data-agent="grokbot"`, `data-agent="claude"`, `data-agent="codex"`, `data-agent="grok"`, `data-agent="cursor"`}
	last := -1
	for _, marker := range wantOrder {
		idx := strings.Index(page, marker)
		if idx <= last {
			t.Fatalf("crew card order wrong for %s (idx=%d, last=%d)", marker, idx, last)
		}
		last = idx
	}
	for _, dropped := range []string{`data-agent="pi"`, `data-agent="kimi"`} {
		if strings.Contains(page, dropped) {
			t.Fatalf("crew card should drop agent past 5th: found %s", dropped)
		}
	}
	if !strings.Contains(page, `<span class="nm">Grok Bot</span>`) {
		t.Fatal("crew card speaker should be top agent Grok Bot")
	}

	// Defensive cap in render.build when a prebuilt card has more than MaxCrewRows rows.
	extra := wrapped.Report{
		Year: 2026,
		Cards: []wrapped.Card{{
			ID: "crew", Speaker: "grokbot", Lines: []string{`Grok Bot says... "You run a whole crew."`},
			Vars: map[string]any{"rows": []map[string]any{
				{"agent": "grokbot"}, {"agent": "claude"}, {"agent": "codex"},
				{"agent": "grok"}, {"agent": "cursor"}, {"agent": "pi"}, {"agent": "kimi"},
			}},
		}},
	}
	p, err := Card(extra, 1)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(p), `data-agent="`) != wrapped.MaxCrewRows {
		t.Fatalf("rendered %d rows, want %d", strings.Count(string(p), `data-agent="`), wrapped.MaxCrewRows)
	}
}
