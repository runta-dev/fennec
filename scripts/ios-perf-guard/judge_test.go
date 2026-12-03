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
		if b.Category == "System input" {
			m[b.Metric] = repeated(v, 50)
		}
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

func TestSystemInputMissingAndBudgetFailures(t *testing.T) {
	for metric, limit := range map[string]float64{"ios.keyboard_to_pixel_ms": 100, "ios.return_to_pixel_ms": 200} {
		t.Run(metric, func(t *testing.T) {
			values := allGoodValues()
			delete(values, metric)
			run := evaluate(values, nil, "missing", time.Now())
			if run.Passed || len(run.Failed) != 1 || run.Failed[0].Kind != "missing" {
				t.Fatalf("missing input passed: %+v", run)
			}
			values[metric] = repeated(limit+1, 50)
			run = evaluate(values, nil, "over", time.Now())
			if run.Passed || len(run.Failed) != 1 || run.Failed[0].Kind != "budget" {
				t.Fatalf("input over budget passed: %+v", run)
			}
		})
	}
}

func repeated(value float64, count int) []float64 {
	values := make([]float64, count)
	for index := range values {
		values[index] = value
	}
	return values
}

func TestSystemInputIncompleteAndRegression(t *testing.T) {
	for _, metric := range []string{"ios.keyboard_to_pixel_ms", "ios.return_to_pixel_ms"} {
		values := allGoodValues()
		values[metric] = repeated(30, 49)
		partial := evaluate(values, nil, "partial", time.Now())
		if partial.Passed || partial.Failed[0].Kind != "missing" {
			t.Fatalf("partial run accepted: %+v", partial)
		}
		values[metric] = repeated(30, 50)
		good := evaluate(values, nil, "good", time.Now())
		values[metric] = repeated(70, 50)
		first := evaluate(values, []Run{good}, "slow1", time.Now())
		second := evaluate(values, []Run{good, first}, "slow2", time.Now())
		if !first.Passed || !contains(first.Slow, metric) || second.Passed || second.Failed[0].Kind != "regression" || second.Failed[0].Since != "good" {
			t.Fatalf("regression not tracked: first=%+v second=%+v", first, second)
		}
	}
}

// twoSlowRuns builds a history whose next run with open_thread at value is a
// two-run regression since good0001.
func twoSlowRuns(t *testing.T, now time.Time) []Run {
	t.Helper()
	var history []Run
	for i := 0; i < 3; i++ {
		vals := allGoodValues()
		vals["ios.open_thread_ms"] = []float64{80, 80, 80, 80, 80}
		history = append(history, evaluate(vals, history, "good0001", now))
	}
	slow := allGoodValues()
	slow["ios.open_thread_ms"] = []float64{130, 130, 130, 130, 130}
	return append(history, evaluate(slow, history, "slow0001", now.Add(time.Hour)))
}

func TestReferenceAsSlowIsWorkloadGrowth(t *testing.T) {
	now := time.Unix(1796256000, 0).UTC()
	history := twoSlowRuns(t, now)
	slow := allGoodValues()
	slow["ios.open_thread_ms"] = []float64{135, 135, 135, 135, 135}
	run := evaluate(slow, history, "slow0002", now.Add(2*time.Hour))
	applyReferences(&run, map[string]map[string][]float64{"good0001": {"ios.open_thread_ms": {132, 133, 134}}})
	if !run.Passed || len(run.Growth) != 1 || run.Growth[0].Reference != 133 {
		t.Fatalf("expected workload growth, got failed=%+v growth=%+v", run.Failed, run.Growth)
	}
	if contains(run.Slow, "ios.open_thread_ms") || !contains(run.Rebased, "ios.open_thread_ms") {
		t.Fatalf("growth run must rebase, slow=%v rebased=%v", run.Slow, run.Rebased)
	}
	if !strings.HasPrefix(oneLineStatus(run), "PASS") || !strings.Contains(oneLineStatus(run), "workload_growth=ios.open_thread_ms") {
		t.Fatalf("status: %s", oneLineStatus(run))
	}
	if md := renderMarkdown(run, oneLineStatus(run), nil); !strings.Contains(md, "## Workload growth") || !strings.Contains(md, "| GROWTH |") {
		t.Fatalf("markdown missing growth section:\n%s", md)
	}
	// The baseline restarts at the growth run, so the next run at the same
	// level is neither slow nor failed.
	history = append(history, run)
	next := evaluate(slow, history, "next0001", now.Add(3*time.Hour))
	if !next.Passed || contains(next.Slow, "ios.open_thread_ms") {
		t.Fatalf("next run should judge against the rebased baseline: %+v slow=%v", next.Failed, next.Slow)
	}
}

func TestReferenceFasterKeepsCodeRegression(t *testing.T) {
	now := time.Unix(1796256000, 0).UTC()
	history := twoSlowRuns(t, now)
	slow := allGoodValues()
	slow["ios.open_thread_ms"] = []float64{135, 135, 135, 135, 135}
	run := evaluate(slow, history, "slow0002", now.Add(2*time.Hour))
	applyReferences(&run, map[string]map[string][]float64{"good0001": {"ios.open_thread_ms": {82, 84, 86}}})
	if run.Passed || len(run.Growth) != 0 || run.Failed[0].Reference != 84 {
		t.Fatalf("expected code regression to stay failed, got %+v", run.Failed)
	}
	if md := renderMarkdown(run, oneLineStatus(run), nil); !strings.Contains(md, "Same-fixture A/B: `good0001` measured 84.0 ms") {
		t.Fatalf("markdown missing A/B note:\n%s", md)
	}
}

func TestReferenceWithoutSamplesKeepsRegressionAndBudget(t *testing.T) {
	now := time.Unix(1796256000, 0).UTC()
	history := twoSlowRuns(t, now)
	slow := allGoodValues()
	slow["ios.open_thread_ms"] = []float64{135, 135, 135, 135, 135}
	slow["ios.cold_start_ms"] = []float64{3600, 3600, 3600, 3600, 3600}
	run := evaluate(slow, history, "slow0002", now.Add(2*time.Hour))
	applyReferences(&run, map[string]map[string][]float64{"good0001": {"ios.cold_start_ms": {3600}}})
	if run.Passed || len(run.Failed) != 2 || len(run.Growth) != 0 {
		t.Fatalf("budget and unmeasured regression must stay failed: %+v", run.Failed)
	}
}
