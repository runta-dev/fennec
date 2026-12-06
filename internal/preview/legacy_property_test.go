package preview

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A message without any legacy preview prefix comes back trimmed with no
// references and without allocating, however long it is.
func TestPropertyOrdinaryMessagesSkipLegacyScans(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		var b strings.Builder
		for range 1 + r.Intn(8) {
			b.WriteString(proptest.Pick(r, proptest.Text(r, 80), "[Chart](https://example.com/chart.png)", "[Chart](http://localhost:47823/other/path)", "http://127.0.0.1:47823/q/x", "fennec-preview without a colon", "pv_"+strings.Repeat("a", 32)))
		}
		text := b.String()
		body, refs := ExtractLegacy(text)
		if body != strings.TrimSpace(text) || len(refs) != 0 {
			t.Fatalf("ExtractLegacy(%q) = %q, %+v", text, body, refs)
		}
		if allocs := testing.AllocsPerRun(5, func() { ExtractLegacy(text) }); allocs != 0 {
			t.Fatalf("ExtractLegacy allocated %.0f times for an ordinary %d-byte message", allocs, len(text))
		}
	})
}
