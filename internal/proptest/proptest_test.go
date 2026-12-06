package proptest

import (
	"math/rand"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestTextStaysWithinItsRuneBound(t *testing.T) {
	Run(t, 200, func(t *testing.T, r *rand.Rand) {
		limit := r.Intn(300)
		if n := utf8.RuneCountInString(Text(r, limit)); n > limit {
			t.Fatalf("Text(%d) returned %d runes", limit, n)
		}
		p := Printable(r, limit)
		if !utf8.ValidString(p) || strings.IndexFunc(p, unicode.IsControl) >= 0 {
			t.Fatalf("Printable returned %q", p)
		}
	})
}

func TestRunReplaysASeed(t *testing.T) {
	t.Setenv("FENNEC_PROPTEST_SEED", "42")
	var first, second []int
	Run(t, 3, func(t *testing.T, r *rand.Rand) { first = append(first, r.Int()) })
	Run(t, 3, func(t *testing.T, r *rand.Rand) { second = append(second, r.Int()) })
	for i := range first {
		if first[i] != second[i] {
			t.Fatalf("seeded runs differ: %v %v", first, second)
		}
	}
}
