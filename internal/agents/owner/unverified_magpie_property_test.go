package owner

import (
	"context"
	"math/rand"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// However many messages wait, an owner agent whose Magpie lists no usable
// model never claims them: Working stays off and nothing is marked handled.
func TestPropertyUnverifiedMagpieNeverClaimsChannel(t *testing.T) {
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		s, p := setup(t)
		f := newFakeMagpie(t)
		if r.Intn(2) == 0 {
			f.listed = []string{}
		} else {
			f.noLabel = true
		}
		for range 1 + r.Intn(4) {
			text := strings.TrimSpace(proptest.Printable(r, 60))
			if text == "" {
				text = "Hello"
			}
			if _, err := s.PostMain(p.ID, "shiqimei", text, false); err != nil {
				t.Fatal(err)
			}
		}
		before, err := s.Main(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		runner := Runner{Store: s, Magpie: f.magpie(), Agenda: AgendaConfig{Off: true}}
		if err := runner.answer(context.Background(), p.ID, before, time.Now()); err == nil {
			t.Fatal("answer succeeded without a usable model")
		}
		for deadline := time.Now().Add(30 * time.Millisecond); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
			after, err := s.Main(p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Working || after.Handled != before.Handled {
				t.Fatalf("unverified Magpie claimed the channel: working=%v handled %d -> %d", after.Working, before.Handled, after.Handled)
			}
		}
	})
}
