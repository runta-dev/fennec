package wrapped

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// The background reviewer model never counts as a model the person used: it
// is absent from every tally, and a year of only its calls has no model stats.
func TestPropertyAutoReviewModelIsNeverAUserModel(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	models := []struct{ logged, counted string }{
		{"codex-auto-review", ""},
		{" Codex-Auto-Review ", ""},
		{"gpt-5.5", "gpt-5.5"},
		{"claude-opus-4-7", "claude-opus-4-7"},
		{"kimi-k2", "kimi-k2"},
	}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		var uses []modelUse
		want := map[string]int{}
		for i := r.Intn(12); i > 0; i-- {
			model := proptest.Pick(r, models...)
			uses = append(uses, modelUse{ms: start + r.Int63n(360*24*3600*1000), model: model.logged})
			if model.counted != "" {
				want[model.counted]++
			}
		}
		m := summarizeModels(uses, time.UTC)
		total := 0
		for _, n := range want {
			total += n
		}
		if total == 0 {
			if m != nil {
				t.Fatalf("only reviewer calls in %v produced model stats %+v", uses, m)
			}
			return
		}
		if m == nil || m.Uses != total || len(m.ByModel) != len(want) {
			t.Fatalf("uses %v: got %+v, want %v", uses, m, want)
		}
		for name, n := range want {
			if m.ByModel[name] != n {
				t.Fatalf("uses %v: %s counted %d, want %d", uses, name, m.ByModel[name], n)
			}
		}
		if m.Top == "codex-auto-review" {
			t.Fatalf("the reviewer model is the top model for %v", uses)
		}
		for month, counts := range m.ByMonth {
			if _, ok := counts["codex-auto-review"]; ok || m.TopByMonth[month] == "codex-auto-review" {
				t.Fatalf("the reviewer model shows in %s: %v", month, counts)
			}
		}
	})
}
