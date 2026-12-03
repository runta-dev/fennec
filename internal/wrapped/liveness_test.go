package wrapped

import (
	"testing"
	"time"
)

func TestLivenessProgressPastOldFixedBudget(t *testing.T) {
	var live Liveness
	start := time.Unix(0, 0).UTC()
	// Heartbeats every 30s through past the old 120s fixed budget.
	for _, elapsed := range []time.Duration{
		30 * time.Second,
		60 * time.Second,
		90 * time.Second,
		120 * time.Second,
		150 * time.Second,
		5 * time.Minute,
	} {
		now := start.Add(elapsed)
		last := now.Add(-10 * time.Second)
		if code, _ := live.Check(now, start, last, StageCollect); code != "" {
			t.Fatalf("at %v with fresh heartbeat: %s", elapsed, code)
		}
	}
}

func TestLivenessStallTimesOut(t *testing.T) {
	var live Liveness
	start := time.Unix(0, 0).UTC()
	if code, msg := live.Check(start.Add(StallNormal), start, start, StageCollect); code != "timeout" {
		t.Fatalf("collect stall: code=%q msg=%q", code, msg)
	}
	if code, msg := live.Check(start.Add(StallAsk-time.Second), start, start, StageAsk); code != "" {
		t.Fatalf("ask still inside window: %s %s", code, msg)
	}
	if code, msg := live.Check(start.Add(StallAsk), start, start, StageAsk); code != "timeout" {
		t.Fatalf("ask stall: code=%q msg=%q", code, msg)
	}
	if _, msg := live.Check(start.Add(StallNormal), start, start, StageRender); msg == "" || msg == "Timed out while " {
		t.Fatalf("timeout message should name the stage, got %q", msg)
	}
}

func TestLivenessSafetyCap(t *testing.T) {
	var live Liveness
	start := time.Unix(0, 0).UTC()
	now := start.Add(SafetyCap)
	// Fresh heartbeat must not bypass the 15 minute safety cap.
	if code, msg := live.Check(now, start, now, StageAsk); code != "safety_cap" {
		t.Fatalf("code=%q msg=%q", code, msg)
	}
}

func TestStageLabelAskIndex(t *testing.T) {
	if got := StageLabel(StageAsk, 2, 3); got != "Asking your agents for notes (2/3)…" {
		t.Fatalf("got %q", got)
	}
	if got := StageLabel(StageCollect, 0, 0); got != "Reading your agent history…" {
		t.Fatalf("got %q", got)
	}
}
