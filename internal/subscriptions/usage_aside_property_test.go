package subscriptions

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A Cursor subscription's tightest window is the least-left pool its agent
// draws on; Other Models and Grok Bot never make it tight, and it has no
// tightest window when those are all it reports.
func TestPropertyCursorAsidePoolsNeverTightest(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		type window struct {
			Name string  `json:"name"`
			Used float64 `json:"used"`
		}
		var windows []window
		names := map[string]bool{}
		for range r.Intn(5) {
			name := proptest.Pick(r, "Cursor Models", "Other Models", "Grok Bot", "Total", proptest.Word(r, 8))
			if names[name] {
				continue
			}
			names[name] = true
			windows = append(windows, window{Name: name, Used: float64(r.Intn(101))})
		}
		providers := subscriptionReadings(t, map[string]any{"data": []any{map[string]any{"provider": "cursor", "kind": "subscription", "windows": windows}}})[0].Providers
		limiting := []window{}
		for _, w := range windows {
			if w.Name != "Other Models" && w.Name != "Grok Bot" {
				limiting = append(limiting, w)
			}
		}
		if len(providers) == 0 {
			if len(windows) != 0 {
				t.Fatalf("windows %+v dropped the account", windows)
			}
			return
		}
		tightest, ok := providers[0].Tightest()
		if ok != (len(limiting) > 0) {
			t.Fatalf("windows %+v: tightest ok=%v", windows, ok)
		}
		if !ok {
			return
		}
		if tightest.Aside || tightest.Name == "Other Models" || tightest.Name == "Grok Bot" {
			t.Fatalf("windows %+v: tightest is the aside pool %q", windows, tightest.Name)
		}
		for _, w := range limiting {
			if 100-w.Used < tightest.Left {
				t.Fatalf("windows %+v: tightest %q has %v left, %q has less", windows, tightest.Name, tightest.Left, w.Name)
			}
		}
	})
}
