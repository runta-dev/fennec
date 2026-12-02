package owner

import (
	"testing"
	"time"

	"fennec/internal/board"
)

// FEN-653: Cursor with its Other Models pool spent but Cursor Models and the
// Total roomy is not tight: the cursor agent runs on Auto, which draws on
// Cursor Models only. The board marks the other pool aside, and neither the
// quota level nor sharing work across agents counts it: with Claude tight,
// work goes to Cursor.
func TestCursorIsNotTightForAPoolItsAgentDoesNotUse(t *testing.T) {
	now := time.Date(2026, 12, 3, 2, 0, 0, 0, time.UTC)
	resets := now.Add(116 * time.Hour)
	reading := board.Usage{ReadAt: now, Providers: []board.ProviderUsage{
		{Provider: "cursor", Name: "Cursor", Plan: "Team", Windows: []board.UsageWindow{
			{Name: "Cursor Models", Used: 8, Left: 92, ResetsAt: resets},
			{Name: "Other Models", Used: 100, Left: 0, ResetsAt: resets, Aside: true},
			{Name: "Total", Used: 23, Left: 77, ResetsAt: resets},
		}},
		{Provider: "claude", Name: "Claude Code", Windows: []board.UsageWindow{{Name: "7 days", Used: 95, Left: 5, ResetsAt: now.Add(72 * time.Hour), SpanSecs: 604800}}},
	}}
	u := fromBoard(reading)
	if u == nil || len(u.Providers) != 2 || len(u.Providers[0].Windows) != 2 {
		t.Fatalf("usage = %+v", u)
	}
	if level, ok := agentLevel(u, "cursor", now); !ok || level == QuotaTight {
		t.Fatalf("cursor level = %s %v", level, ok)
	}
	p := board.Project{Workers: []board.Worker{{Agent: "claude", On: true}, {Agent: "cursor", On: true}}, Dispatch: board.DispatchMultiple, Agents: []string{"cursor", "claude"}}
	if got := pickAgent(p, "", u, now, nil); got != "cursor" {
		t.Fatalf("picked %q, want cursor", got)
	}

	// Were Cursor Models itself spent, Cursor would be tight too.
	reading.Providers[0].Windows[0].Left, reading.Providers[0].Windows[0].Used = 2, 98
	if level, _ := agentLevel(fromBoard(reading), "cursor", now); level != QuotaTight {
		t.Fatalf("cursor with Cursor Models spent = %s, want tight", level)
	}
}
