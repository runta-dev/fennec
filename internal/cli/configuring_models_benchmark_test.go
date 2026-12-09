package cli

import (
	"context"
	"fennec/internal/setup"
	"sync/atomic"
	"testing"
	"time"
)

// Models the cold preparation inventory with known local configuration
// problems. The download delay is controlled, not a network measurement.
// Run before/after with identical -benchtime and compare published-result time.
func BenchmarkConfiguringModels(b *testing.B) {
	for _, delay := range []time.Duration{0, 25 * time.Millisecond} {
		b.Run(delay.String(), func(b *testing.B) {
			agents := []setup.Agent{{ID: "codex"}, {ID: "claude"}, {ID: "agy"}, {ID: "cursor"}, {ID: "grok"}, {ID: "pi"}, {ID: "opencode"}, {ID: "zcode"}}
			routes := make([]setup.AgentRoute, len(agents))
			for i, a := range agents {
				routes[i] = setup.AgentRoute{Agent: a.ID, Problem: "model_selection_required"}
			}
			var calls atomic.Int64
			var firstTotal, installTotal atomic.Int64
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				started := time.Now()
				first := true
				err := prepareAgentsIndependently(context.Background(), agents, routes, func(context.Context, setup.Agent) error {
					begin := time.Now()
					calls.Add(1)
					time.Sleep(delay)
					installTotal.Add(time.Since(begin).Nanoseconds())
					return nil
				}, func(_ context.Context, r setup.AgentRoute) ([]setup.RouteResult, error) {
					return []setup.RouteResult{{Agent: r.Agent, Status: r.Problem}}, nil
				}, func(results []setup.RouteResult) {
					if first {
						firstTotal.Add(time.Since(started).Nanoseconds())
						first = false
					}
					for _, r := range results {
						if r.Status != "model_selection_required" {
							b.Fatalf("unexpected result: %+v", r)
						}
					}
				})
				if err != nil {
					b.Fatal(err)
				}
			}
			b.ReportMetric(float64(calls.Load())/float64(b.N), "installs/op")
			b.ReportMetric(float64(firstTotal.Load())/float64(b.N), "first-result-ns/op")
			b.ReportMetric(float64(installTotal.Load())/float64(b.N), "install-sum-ns/op")
		})
	}
}
