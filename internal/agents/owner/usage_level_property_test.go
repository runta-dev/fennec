package owner

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// The overall quota level is the level of the provider with the most room:
// exhausted plans and the provider the owner agent runs on never hold it back.
func TestPropertyQuotaLevelFollowsTheRoomiestProvider(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	room := map[string]int{QuotaUnknown: 0, QuotaTight: 1, QuotaNormal: 2, QuotaPlenty: 3}
	proptest.Run(t, 1000, func(t *testing.T, r *rand.Rand) {
		u := &Usage{}
		names := []string{"claude", "codex", "zai", "cursor", "kimi"}
		r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		for _, name := range names[:r.Intn(len(names)+1)] {
			p := UsageProvider{Provider: name, Name: name}
			for i := r.Intn(4); i > 0; i-- {
				w := UsageWindow{Name: proptest.Pick(r, "5h", "week", "7d"), Used: float64(r.Intn(101))}
				switch r.Intn(8) {
				case 0:
					w.Text = true
				case 1:
					w.Unlimited = true
				}
				if r.Intn(4) > 0 {
					reset := now.Add(time.Duration(r.Int63n(int64(7 * 24 * time.Hour))))
					w.ResetsAt = &reset
					w.WindowSecs = proptest.Pick(r, int64(0), int64(5*3600), int64(7*24*3600))
				}
				p.Windows = append(p.Windows, w)
			}
			u.Providers = append(u.Providers, p)
		}
		want := QuotaUnknown
		for _, p := range u.Providers {
			if l := (&Usage{Providers: []UsageProvider{p}}).Level(now); room[l] > room[want] {
				want = l
			}
		}
		for _, own := range append([]string{""}, names...) {
			u.Own = own
			if got := u.Level(now); got != want {
				t.Fatalf("owner on %q: level %s, but the roomiest provider is %s (%+v)", own, got, want, u.Providers)
			}
		}
	})
}
