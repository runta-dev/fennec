package main

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// A second consecutive slow run fails as a code regression only when it is
// also more than 20% and the slack slower than the baseline commit measured
// on the same fixture; otherwise it passes as a data change.
func TestPropertySameFixtureComparisonSeparatesDataFromCode(t *testing.T) {
	const metric = "desktop.open_channel_ms"
	var slack float64
	for _, b := range budgets {
		if b.Metric == metric {
			slack = b.Slack
		}
	}
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		dir := t.TempDir()
		results := filepath.Join(dir, "results")
		base := float64(30 + r.Intn(30))
		slow := base*1.2 + slack + 1 + float64(r.Intn(int(195-base*1.2-slack)))
		for i := range 3 {
			if err := judge([]string{"-results", results, "-source", fmt.Sprintf("base%d", i), writeReport(t, dir, "r.json", fullRequiredOK(base, 20))}); err != nil {
				t.Fatalf("baseline run: %v", err)
			}
		}
		if err := judge([]string{"-results", results, "-source", "slow1", writeReport(t, dir, "r.json", fullRequiredOK(slow, 20))}); err != nil {
			t.Fatalf("first slow run failed: %v", err)
		}
		compare := base - 5 + float64(r.Intn(int(slow-base)+15))
		cmp := writeReport(t, dir, "cmp.json", map[string][]float64{metric: {compare, compare, compare}})
		err := judge([]string{"-results", results, "-source", "slow2", "-compare-source", "base2", "-compare", cmp, writeReport(t, dir, "r.json", fullRequiredOK(slow, 20))})
		_, run := latest(t, results)
		code := slow > compare*1.2 && slow-compare > slack
		if code != (err != nil) || code != (len(run.Failed) == 1 && run.Failed[0].Kind == "regression") || !code != (len(run.DataChanges) == 1 && run.DataChanges[0].CompareValue == compare) {
			t.Fatalf("base %.0f, slow %.0f, same fixture %.0f: err=%v failed=%+v data=%+v", base, slow, compare, err, run.Failed, run.DataChanges)
		}
	})
}
