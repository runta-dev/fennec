package wrapped

import (
	"math"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Every greeting-card note up to the maximum length gets a font size in its
// card's range at which its wrapped lines fit the note's text area, and the
// tilted note stays on the card.
func TestPropertySignedNotesFitTheirCards(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		quotes := make([]AgentQuote, 1+r.Intn(MaxAskAgents))
		for i := range quotes {
			line := strings.TrimSpace(proptest.Printable(r, MaxAgentQuoteRunes))
			if r.Intn(3) == 0 {
				line = strings.Repeat(proptest.Pick(r, "w", "m", proptest.Multibyte(r)), MaxAgentQuoteRunes)
			}
			quotes[i] = AgentQuote{Agent: proptest.Pick(r, "claude", "codex", "cursor", "pi"), Line: line}
		}
		notes := LayoutSignedNotes(quotes)
		if len(notes) != len(quotes) {
			t.Fatalf("%d quotes laid out as %d notes", len(quotes), len(notes))
		}
		hi, lo := NoteFontRange(len(quotes))
		top, padX, bot := notePadding(len(quotes))
		for _, n := range notes {
			if n.FontPx < lo || n.FontPx > hi {
				t.Fatalf("font %d outside [%d, %d]", n.FontPx, lo, hi)
			}
			runes := len([]rune(strings.TrimSpace(n.Line)))
			perLine := max(1, math.Floor((n.W-2*padX)/(float64(n.FontPx)*NoteGlyphFactor)))
			height := math.Ceil(float64(runes)/perLine) * float64(n.FontPx) * NoteLineHeight
			if room := n.H - top - bot - NoteSigRow; height > room+0.5 {
				t.Fatalf("%d runes at %dpx need %.1fpx in a %.1fpx text area: %+v", runes, n.FontPx, height, room, n)
			}
			if x0, y0, x1, y1 := NoteBounds(n); x0 < 0 || y0 < 0 || x1 > NoteCardW || y1 > NoteCardH {
				t.Fatalf("note leaves the card: %+v", n)
			}
		}
	})
}
