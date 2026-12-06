package main

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Over any sequence of nightly runs, a two-run regression stays failed
// exactly when the last good commit measured on the same fixture is faster
// by more than 20% and the slack; otherwise it is workload growth, rebases
// the metric and stops counting as slow, and other findings never change.
func TestPropertyWorkloadGrowthIsNotACodeRegression(t *testing.T) {
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		type scenario struct {
			level, growth float64
			grows         int
			code          bool
		}
		nights := 5 + r.Intn(6)
		scenarios := map[string]scenario{}
		// Grown values stay under every P95 budget, and a code slowdown clears
		// 20% and every metric's slack, so code alone decides the verdict.
		for range 1 + r.Intn(4) {
			b := budgets[r.Intn(len(budgets))]
			scenarios[b.Metric] = scenario{level: b.BudgetP95 * (0.30 + 0.02*r.Float64()), growth: 2.2 + 0.7*r.Float64(), grows: 2 + r.Intn(nights-3), code: r.Intn(2) == 0}
		}
		samples := func(level float64, metric string) []float64 {
			n := 5
			if metric == "ios.keyboard_to_pixel_ms" || metric == "ios.return_to_pixel_ms" {
				n = 50
			}
			out := make([]float64, n)
			for i := range out {
				out[i] = level * (0.99 + 0.02*r.Float64())
			}
			return out
		}
		now := time.Unix(1796256000, 0).UTC()
		var history []Run
		rebasedAt := map[string]int{}
		for night := range nights {
			values := map[string][]float64{}
			old := map[string][]float64{}
			for _, b := range budgets {
				level := b.BudgetP95 * 0.3
				oldLevel := level
				if s, ok := scenarios[b.Metric]; ok {
					level, oldLevel = s.level, s.level
					if night >= s.grows {
						level = s.level * s.growth
						if !s.code {
							oldLevel = level
						}
					}
				}
				if r.Intn(12) != 0 || night == 0 {
					values[b.Metric] = samples(level, b.Metric)
				}
				old[b.Metric] = samples(oldLevel, b.Metric)
			}
			run := evaluate(values, history, fmt.Sprintf("sha%04d", night), now.Add(time.Duration(night)*24*time.Hour))
			measured := map[string]map[string][]float64{}
			for _, f := range run.Failed {
				if f.Kind == "regression" && f.Since != "" && r.Intn(5) != 0 {
					measured[f.Since] = old
				}
			}
			before := run
			before.Failed = append([]Finding(nil), run.Failed...)
			applyReferences(&run, measured)
			var keptOther, wantOther []Finding
			for _, f := range run.Failed {
				if f.Kind != "regression" {
					keptOther = append(keptOther, f)
				}
			}
			for _, f := range before.Failed {
				if f.Kind != "regression" {
					wantOther = append(wantOther, f)
					continue
				}
				stillFailed := len(measured[f.Since][f.Metric]) == 0 || scenarios[f.Metric].code
				failed := slices.ContainsFunc(run.Failed, func(g Finding) bool { return g.Metric == f.Metric && g.Kind == "regression" })
				grew := slices.ContainsFunc(run.Growth, func(g Finding) bool { return g.Metric == f.Metric && g.Kind == "workload" })
				if failed != stillFailed || grew == stillFailed {
					t.Fatalf("night %d %s value %.2f: failed=%v grew=%v, want failed=%v (refs %v)", night, f.Metric, f.Value, failed, grew, stillFailed, measured[f.Since][f.Metric])
				}
				if grew && (!slices.Contains(run.Rebased, f.Metric) || slices.Contains(run.Slow, f.Metric)) {
					t.Fatalf("night %d %s grew but rebased=%v slow=%v", night, f.Metric, run.Rebased, run.Slow)
				}
			}
			if fmt.Sprint(keptOther) != fmt.Sprint(wantOther) {
				t.Fatalf("night %d: non-regression findings changed from %+v to %+v", night, wantOther, keptOther)
			}
			if run.Passed != (len(run.Failed) == 0) {
				t.Fatalf("night %d: passed=%v with %d failures", night, run.Passed, len(run.Failed))
			}
			for metric, at := range rebasedAt {
				if _, measuredTonight := run.Medians[metric]; measuredTonight && night > at && (slices.Contains(run.Slow, metric) || slices.ContainsFunc(run.Failed, func(g Finding) bool { return g.Metric == metric })) {
					t.Fatalf("night %d: %s is judged against the workload before its rebase on night %d", night, metric, at)
				}
			}
			for _, metric := range run.Rebased {
				rebasedAt[metric] = night
			}
			history = append(history, run)
		}
	})
}
