package wrapped

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// The total-tokens highlight is offered exactly when the observed total
// reaches one billion, whatever share of the agents tracked tokens.
func TestPropertyTokenHighlightOnlyAtOneBillion(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		report := Report{Agents: map[string]Stats{}}
		var total int64
		for _, agent := range Agents {
			if r.Intn(2) == 0 {
				continue
			}
			s := Stats{Sessions: 1 + r.Intn(20)}
			switch r.Intn(3) {
			case 0:
				s.Unavailable = []string{"tokens"}
			case 1:
				n := proptest.Pick(r, int64(r.Intn(1000)), r.Int63n(2_000_000_000), 1_000_000_000-int64(r.Intn(3)), 1_000_000_000+int64(r.Intn(3)))
				s.Tokens = &Tokens{Total: n}
				total += n
			}
			report.Agents[agent] = s
		}
		if total > 0 {
			report.Total.Tokens = &Tokens{Total: total}
		}
		report.Total.MessagesFromMe = r.Intn(50)
		report.Total.Sessions = r.Intn(50)
		offered := false
		for _, h := range volumeCandidates(report) {
			offered = offered || h.ID == "total_tokens"
		}
		if want := total >= 1_000_000_000; offered != want {
			t.Fatalf("total %d over %d agents: offered=%v, want %v", total, len(report.Agents), offered, want)
		}
	})
}
