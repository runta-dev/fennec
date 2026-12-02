package owner

import (
	"context"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

// usageBoard stands in for the board's usage reader.
type usageBoard struct{ u board.Usage }

func (b usageBoard) SubscriptionUsage(context.Context) board.Usage { return b.u }

func boardReading(now time.Time) board.Usage {
	return board.Usage{ReadAt: now, Providers: []board.ProviderUsage{
		{Provider: "claude", Name: "Claude Code", Plan: "team", Account: "a@example.com", Windows: []board.UsageWindow{
			{Name: "5 hours", Used: 3, Left: 97, ResetsAt: now.Add(4 * time.Hour), SpanSecs: 18000},
			{Name: "7 days", Used: 83, Left: 17, ResetsAt: now.Add(120 * time.Hour), SpanSecs: 604800},
		}},
		{Provider: "zai", Name: "Z.ai", Plan: "max", Windows: []board.UsageWindow{{Name: "5 hours", Left: 100, SpanSecs: 18000}}},
		{Provider: "grok", Name: "Grok", Error: "signed out"},
	}}
}

// FEN-472 → FEN-471: the board's reading becomes the owner agent's quota:
// readable accounts only, left as Magpie said it, renewals and window
// lengths kept.
func TestQuotaFromTheBoard(t *testing.T) {
	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	u := boardQuota(usageBoard{boardReading(now)})()
	if u == nil || len(u.Providers) != 2 || u.Providers[0].User != "a@example.com" {
		t.Fatalf("usage = %+v", u)
	}
	w := u.Providers[0].Windows[1]
	if w.Used != 83 || w.WindowSecs != 604800 || w.ResetsAt == nil || !w.ResetsAt.Equal(now.Add(120*time.Hour)) {
		t.Fatalf("7 days = %+v", w)
	}
	if z := u.Providers[1].Windows[0]; z.ResetsAt != nil || z.Used != 0 {
		t.Fatalf("z.ai = %+v", z)
	}
	// 17% left of the week with 29% of it gone: on pace to run out.
	if got := u.Level(now); got != QuotaTight {
		t.Fatalf("level = %s", got)
	}
	// Nothing readable (Magpie down before its first read, or every
	// account signed out) is unknown, not "plenty".
	if got := boardQuota(usageBoard{board.Usage{Providers: []board.ProviderUsage{{Name: "Grok", Error: "signed out"}}}})(); got != nil {
		t.Fatalf("signed out only = %+v", got)
	}
	if got := fromBoard(board.Usage{}).Level(now); got != QuotaUnknown {
		t.Fatalf("empty = %s", got)
	}
}

// A wake that isn't the person's message (a finding here) carries the
// Quota line read through the board; a turn answering the person doesn't.
func TestWakesCarryTheQuotaFromTheBoard(t *testing.T) {
	s, p := setup(t)
	if _, err := s.WakeOwner(p.ID, board.OwnerWake{Ingestion: "board-patrol", Kind: "stuck", Ref: p.Key + "-1", Number: 1, Finding: "stuck 12 min"}, "## Board patrol: stuck"); err != nil {
		t.Fatal(err)
	}
	c := mustMain(t, s, p)
	r := Runner{Store: s, Usage: boardQuota(usageBoard{boardReading(time.Now())})}
	text := r.firstPromptIn(p.ID, c, c.MainPending())
	if !strings.Contains(text, "Quota: tight — ") || !strings.Contains(text, "Claude Code tight (5 hours 97% left, resets ") || strings.Contains(text, "Grok") {
		t.Fatalf("prompt:\n%s", text)
	}
	if _, err := s.PostMain(p.ID, "shiqimei", "hi", false); err != nil {
		t.Fatal(err)
	}
	c = mustMain(t, s, p)
	if text := r.firstPromptIn(p.ID, c, c.MainPending()); strings.Contains(text, "Quota:") {
		t.Fatalf("a turn answering the person carries the quota:\n%s", text)
	}
}

// A reading that doesn't come in time leaves the wake at "unknown" instead
// of holding it.
func TestQuotaDoesNotWaitForASlowRead(t *testing.T) {
	start := time.Now()
	if got := boardQuota(slowBoard{})(); got != nil {
		t.Fatalf("got %+v", got)
	}
	if d := time.Since(start); d > quotaWait+time.Second {
		t.Fatalf("waited %v", d)
	}
}

type slowBoard struct{}

func (slowBoard) SubscriptionUsage(ctx context.Context) board.Usage {
	<-ctx.Done()
	return board.Usage{}
}
