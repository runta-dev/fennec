// Package proptest runs randomized property checks with reproducible seeds.
//
// The normal test run executes each property a modest number of times so the
// suite stays fast. FENNEC_PROPTEST_SCALE multiplies every iteration count
// (for example FENNEC_PROPTEST_SCALE=100 for a long soak) and
// FENNEC_PROPTEST_SEED replays a reported failure.
package proptest

import (
	"math"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/quick"
	"time"
	"unicode/utf8"
)

// Scale is the multiplier applied to iteration counts.
func Scale() float64 {
	if v, err := strconv.ParseFloat(os.Getenv("FENNEC_PROPTEST_SCALE"), 64); err == nil && v > 0 {
		return v
	}
	return 1
}

func count(n int) int {
	return max(1, int(math.Ceil(float64(n)*Scale())))
}

func seed() int64 {
	if v, err := strconv.ParseInt(os.Getenv("FENNEC_PROPTEST_SEED"), 10, 64); err == nil {
		return v
	}
	return time.Now().UnixNano()
}

// Run calls check n times (scaled by Scale), each with its own generator. A
// failing iteration stops the run and reports the seed that reproduces it.
func Run(t *testing.T, n int, check func(t *testing.T, r *rand.Rand)) {
	t.Helper()
	base := seed()
	for i := 0; i < count(n); i++ {
		s := base + int64(i)
		ok := t.Run("", func(t *testing.T) {
			check(t, rand.New(rand.NewSource(s)))
		})
		if !ok {
			t.Fatalf("property failed at iteration %d; reproduce with FENNEC_PROPTEST_SEED=%d", i, s)
		}
	}
}

// Quick returns a testing/quick configuration with a scaled count and a
// seed reported through t.
func Quick(t *testing.T, n int) *quick.Config {
	t.Helper()
	s := seed()
	t.Logf("testing/quick seed %d (set FENNEC_PROPTEST_SEED to replay)", s)
	return &quick.Config{MaxCount: count(n), Rand: rand.New(rand.NewSource(s))}
}

var pieces = []string{
	"a", "Z", "0", "9", " ", "  ", "\t", "\n", "\r\n", "-", "_", ".", "/", "\\", ":", ",", ";", "|", "#", "%",
	"\"", "'", "`", "{", "}", "[", "]", "(", ")", "<", ">", "&", "=", "?", "!", "*", "+", "@", "$", "~",
	"é", "ß", "Ж", "λ", "中", "文", "、", "。", "日本", "한", "😀", "👩‍💻", "\u200b", "\u00a0", "\ufeff",
	"\x00", "\x1b", "\x7f", "\xff", "\xc3", "…", "—",
}

// Text returns up to maxRunes runes mixing ASCII words, punctuation,
// whitespace, multilingual text, emoji, control bytes and invalid UTF-8.
func Text(r *rand.Rand, maxRunes int) string {
	var b strings.Builder
	n := r.Intn(maxRunes + 1)
	for runes := 0; runes < n; {
		piece := pieces[r.Intn(len(pieces))]
		if r.Intn(4) == 0 {
			piece = Word(r, min(12, n-runes))
		}
		if c := utf8.RuneCountInString(piece); runes+c <= n {
			b.WriteString(piece)
			runes += c
		} else {
			b.WriteByte('x')
			runes++
		}
	}
	return b.String()
}

var multibyte = []string{"é", "ß", "Ж", "λ", "中", "文", "检", "、", "。", "日本", "한", "😀", "👩‍💻", "…", "—"}

// Multibyte returns one multibyte rune or grapheme: accented Latin, Cyrillic,
// Greek, CJK, Hangul, punctuation or emoji.
func Multibyte(r *rand.Rand) string {
	return multibyte[r.Intn(len(multibyte))]
}

// Printable is Text restricted to valid UTF-8 without control characters
// other than space.
func Printable(r *rand.Rand, maxRunes int) string {
	return strings.Map(func(c rune) rune {
		if c == '\uFFFD' || c < 0x20 || c == 0x7f {
			return -1
		}
		return c
	}, strings.ToValidUTF8(Text(r, maxRunes), ""))
}

// Word returns 1..maxLen ASCII letters and digits.
func Word(r *rand.Rand, maxLen int) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 1+r.Intn(max(1, maxLen)))
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

// Pick returns a random element of values.
func Pick[T any](r *rand.Rand, values ...T) T {
	return values[r.Intn(len(values))]
}

// SkipLive skips a property that documents an unfixed bug on main unless
// FENNEC_BUGFIX_LIVE=1, recording the counterexample in the skip message.
func SkipLive(t *testing.T, counterexample string) {
	t.Helper()
	if os.Getenv("FENNEC_BUGFIX_LIVE") != "1" {
		t.Skipf("live bug on main, counterexample: %s (run with FENNEC_BUGFIX_LIVE=1)", counterexample)
	}
}
