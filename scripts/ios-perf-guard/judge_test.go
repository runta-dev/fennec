package main

import (
	"strings"
	"testing"
	"time"
)

func allGoodValues() map[string][]float64 {
	m := map[string][]float64{}
	for _, b := range budgets {
		v := b.BudgetP95 * 0.4
		m[b.Metric] = []float64{v, v, v, v, v}
	}
	return m
}

func TestEvaluateBudgetFailure(t *testing.T) {
	vals := allGoodValues()
	vals["ios.open_channel_cold_ms"] = []float64{100, 110, 120, 130, 320}
	run := evaluate(vals, nil, "deadbeef1234", time.Unix(1796256000, 0).UTC())
	if run.Passed {
		t.Fatalf("expected budget failure, got PASS")
	}
	if len(run.Failed) != 1 || run.Failed[0].Metric != "ios.open_channel_cold_ms" || run.Failed[0].Kind != "budget" {
		t.Fatalf("unexpected failures: %+v", run.Failed)
	}
	line := oneLineStatus(run)
	if !strings.HasPrefix(line, "FAIL |") || !strings.Contains(line, "ios.open_channel_cold_ms") {
		t.Fatalf("unexpected one-line status: %s", line)
	}
}

func TestEvaluateConsecutiveTwoRunRegression(t *testing.T) {
	now := time.Unix(1796256000, 0).UTC()
	var history []Run
	for i := 0; i < 3; i++ {
		vals := allGoodValues()
		vals["ios.open_thread_ms"] = []float64{80, 80, 80, 80, 80}
		r := evaluate(vals, history, "good0001", now)
		if !r.Passed {
			t.Fatalf("baseline run %d failed: %+v", i, r.Failed)
		}
		history = append(history, r)
	}

	// First slow run (>20% and >25ms slack, still under 250ms budget): WARN only, not FAIL.
	slow1 := allGoodValues()
	slow1["ios.open_thread_ms"] = []float64{130, 130, 130, 130, 130}
	r1 := evaluate(slow1, history, "slow0001", now.Add(time.Hour))
	if !r1.Passed {
		t.Fatalf("first slow run should not fail yet, got %+v", r1.Failed)
	}
	if !contains(r1.Slow, "ios.open_thread_ms") {
		t.Fatalf("expected metric in Slow on first slow run")
	}
	history = append(history, r1)

	// Second consecutive slow run: MUST FAIL as regression with since..until.
	slow2 := allGoodValues()
	slow2["ios.open_thread_ms"] = []float64{135, 135, 135, 135, 135}
	r2 := evaluate(slow2, history, "slow0002", now.Add(2*time.Hour))
	if r2.Passed {
		t.Fatalf("second consecutive slow run must fail")
	}
	if len(r2.Failed) != 1 || r2.Failed[0].Kind != "regression" {
		t.Fatalf("expected 1 regression failure, got %+v", r2.Failed)
	}
	if r2.Failed[0].Since != "good0001" || r2.Failed[0].Until != "slow0002" {
		t.Fatalf("unexpected commit range: %s..%s", r2.Failed[0].Since, r2.Failed[0].Until)
	}
}
