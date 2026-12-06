package wrapped

import (
	"fmt"
	"math"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// Year-only token totals spread across the months with recorded model use so
// that each model's months add back up to its year total.
func TestPropertyYearTokensSplitAcrossMonthsExactly(t *testing.T) {
	models := []string{"gpt-5.5", "claude-opus-4-7", "kimi-k2", "codex-auto-review"}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		s := Stats{TokensByModel: map[string]Tokens{}, Models: &ModelStats{ByModel: map[string]int{}, ByMonth: map[string]map[string]int{}}}
		for _, m := range models {
			if r.Intn(3) > 0 {
				s.TokensByModel[m] = Tokens{Total: 1 + r.Int63n(1e9)}
			}
		}
		for i := 1 + r.Intn(6); i > 0; i-- {
			month := fmt.Sprintf("2026-%02d", 1+r.Intn(12))
			if s.Models.ByMonth[month] == nil {
				s.Models.ByMonth[month] = map[string]int{}
			}
			m := proptest.Pick(r, models...)
			n := 1 + r.Intn(40)
			s.Models.ByMonth[month][m] += n
			s.Models.ByModel[m] += n
			s.Models.Uses += n
		}
		byMonth, year, per := agentModelProfile(s)
		if per != "tokens" || len(year) == 0 {
			return
		}
		userUses := 0
		for m, n := range s.Models.ByModel {
			if m != "codex-auto-review" {
				userUses += n
			}
		}
		if userUses == 0 {
			return
		}
		for m, total := range year {
			sum := 0.0
			for month, counts := range byMonth {
				if _, ok := s.Models.ByMonth[month]; !ok {
					t.Fatalf("tokens placed in %s, a month with no recorded use", month)
				}
				sum += counts[m]
			}
			if math.Abs(sum-total) > 1e-6*total {
				t.Fatalf("%s: months add up to %.1f tokens, year is %.1f (by month %v)", m, sum, total, byMonth)
			}
		}
	})
}
