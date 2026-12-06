package cli

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// The wrapped confirmation reads history only for y, yes or a bare Enter;
// end of input without an answer is a no.
func TestPropertyWrappedPromptEndOfInputIsNo(t *testing.T) {
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		answer := proptest.Pick(r, "", "", " ", "\t", "y", "Y", "yes", " YES ", "n", "no", proptest.Word(r, 5))
		newline := r.Intn(2) == 0
		input := answer
		if newline {
			input += "\n" + proptest.Pick(r, "", "y\n", "n\n")
		}
		a := strings.ToLower(strings.TrimSpace(answer))
		want := 0
		if a == "y" || a == "yes" || a == "" && newline {
			want = 1
		}
		f := newWrappedFake(t, []string{"claude"}, input, true)
		if err := runWrapped(nil, f.io); err != nil {
			t.Fatalf("input %q: %v", input, err)
		}
		if f.collected != want {
			t.Fatalf("input %q read history %d times, want %d", input, f.collected, want)
		}
	})
}
