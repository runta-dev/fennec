package traffic

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Ten seconds of known egress above what the probe measured raise the applied
// budget to at least the slowest of those seconds, capped at MaxBudget;
// observations never lower it, and fewer than ten known seconds never raise it.
func TestPropertySustainedEgressOnlyRaisesTheBudget(t *testing.T) {
	cfg := DefaultCapacityConfig()
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		m := NewCapacityMonitor()
		probe := 20_000 + r.Intn(400_000)
		budget := ConfigForCapacity(probe).BytesPerSecond
		m.mu.Lock()
		m.bps, m.budget = probe, budget
		m.mu.Unlock()
		applied := budget
		m.SetTarget(func(c Config) error { applied = c.BytesPerSecond; return nil })
		var h capacityHistory
		type sample struct {
			bps   uint64
			valid bool
		}
		var samples []sample
		start := time.Now()
		level := uint64(r.Intn(1_000_000))
		for i := range sustainedSamples + r.Intn(30) {
			if r.Intn(8) == 0 {
				level = uint64(r.Intn(1_000_000))
			}
			bps, valid := level, r.Intn(15) > 0
			if r.Intn(10) == 0 {
				bps = uint64(r.Intn(5_000_000))
			}
			samples = append(samples, sample{bps, valid})
			h.record(start.Add(time.Duration(i)*time.Second), bps, valid, cfg.IdleWindow)
			detected := m.Detected()
			m.observe(h.sustained(sustainedSamples), cfg)
			if applied < budget || applied > max(budget, cfg.MaxBudget) {
				t.Fatalf("budget %d -> %d (cap %d)", budget, applied, cfg.MaxBudget)
			}
			known, slowest := len(samples) >= sustainedSamples, uint64(0)
			for j, s := range samples[max(0, len(samples)-sustainedSamples):] {
				known = known && s.valid
				if j == 0 || s.bps < slowest {
					slowest = s.bps
				}
			}
			if !known && applied != budget {
				t.Fatalf("budget %d -> %d over a window with an unknown sample", budget, applied)
			}
			floor := min(ConfigForCapacity(int(slowest)).BytesPerSecond, cfg.MaxBudget)
			if known && int(slowest) > detected+detected/10 && applied < floor {
				t.Fatalf("ten known seconds of at least %d over probe %d left budget %d, want at least %d", slowest, detected, applied, floor)
			}
			budget = applied
		}
	})
}
