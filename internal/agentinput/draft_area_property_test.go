package agentinput

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// On a screen with Cursor's input row, a pasted placeholder is a pending
// draft exactly when it sits on that last input row or below it; delivered
// pastes in the transcript above never count.
func TestPropertyPlaceholderCountsOnlyInTheInputRow(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		placeholder := func() string {
			if r.Intn(4) == 0 {
				return fmt.Sprintf("[Pasted Content %d chars]", 1+r.Intn(9999))
			}
			return fmt.Sprintf("[Pasted text #%d +%d lines]", 1+r.Intn(9), 1+r.Intn(200))
		}
		line := func() string {
			s := strings.TrimLeft(proptest.Printable(r, 40), " \t")
			s = strings.NewReplacer("[", "(", "ctrl+c", "ctrl c").Replace(s)
			if r.Intn(5) == 0 {
				s += " see \u2192 there"
			}
			return proptest.Pick(r, "", "  ") + s
		}
		var screen []string
		for range r.Intn(12) {
			if r.Intn(3) == 0 {
				screen = append(screen, "  "+placeholder()+proptest.Pick(r, "", "The prompt is still sitting unsubmitted."))
			} else {
				screen = append(screen, line())
			}
		}
		if r.Intn(4) == 0 {
			screen = append(screen, "  \u2192 "+placeholder(), line())
		}
		draft, preview := "Add a follow-up", ""
		if r.Intn(2) == 0 {
			preview = placeholder()
			draft = preview
			for range r.Intn(2) {
				draft += placeholder()
			}
			draft += proptest.Pick(r, "", "question_id and ...")
		}
		screen = append(screen, proptest.Pick(r, "", "  ", "\t")+"\u2192 "+draft)
		for range r.Intn(4) {
			screen = append(screen, line())
		}
		got := Detect(strings.Join(screen, "\n") + "\n")
		if got.Busy {
			t.Fatalf("busy without a busy hint: %+v", got)
		}
		if want := preview != ""; got.Placeholder != want || got.Pending != want || got.Preview != preview {
			t.Fatalf("draft %q: got %+v, want placeholder=%v preview %q\n%s", draft, got, want, preview, strings.Join(screen, "\n"))
		}
		if preview != "" && got.Kind != KindPasted {
			t.Fatalf("kind %q, want %q", got.Kind, KindPasted)
		}
	})
}
