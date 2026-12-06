package predict

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// However a bracketed paste is split across reads, it arrives as one whole
// paste, none of its bytes are typed keys, and the keys around it are unchanged.
func TestPropertyPasteSplitAcrossReadsIsNeverTyping(t *testing.T) {
	proptest.Run(t, 400, func(t *testing.T, r *rand.Rand) {
		var stream strings.Builder
		var want strings.Builder
		cuts := map[int]bool{}
		var pastes, gotPastes []string
		for i := 1 + r.Intn(8); i > 0; i-- {
			if r.Intn(3) != 0 {
				token := proptest.Pick(r, proptest.Word(r, 4), " ", "\r", "\x7f", "\x1b[D")
				switch token {
				case "\r":
					want.WriteString(fmt.Sprintf("<%d>", KeyEnter))
				case "\x7f":
					want.WriteString(fmt.Sprintf("<%d>", KeyBackspace))
				case "\x1b[D":
					want.WriteString(fmt.Sprintf("<%d>", KeyLeft))
				default:
					want.WriteString(token)
				}
				stream.WriteString(token)
				cuts[stream.Len()] = true
				continue
			}
			var content strings.Builder
			for j := 1 + r.Intn(4); j > 0; j-- {
				content.WriteString(proptest.Pick(r, proptest.Printable(r, 12), "\n", "\r\n", " ", proptest.Word(r, 8)))
			}
			stream.WriteString(pasteStart)
			start := stream.Len()
			stream.WriteString(content.String())
			for k := start; k <= stream.Len(); k++ {
				if r.Intn(6) == 0 {
					cuts[k] = true
				}
			}
			pastes = append(pastes, content.String())
			stream.WriteString(pasteEnd)
			cuts[stream.Len()] = true
		}
		data := []byte(stream.String())
		var p PasteSplitter
		var got strings.Builder
		var chunks []string
		consumed := 0
		last := 0
		for i := 1; i <= len(data); i++ {
			if !cuts[i] || i != len(data) && r.Intn(2) == 0 {
				continue
			}
			chunks = append(chunks, string(data[last:i]))
			for _, key := range p.Keys(data[last:i]) {
				consumed += key.Bytes
				switch key.Kind {
				case KeyPaste:
					gotPastes = append(gotPastes, key.Text)
				case KeyNeutral:
				case KeyText:
					got.WriteString(key.Text)
				default:
					got.WriteString(fmt.Sprintf("<%d>", key.Kind))
				}
			}
			last = i
		}
		if got.String() != want.String() || consumed != len(data) {
			t.Fatalf("reads %q: typed %q (%d of %d bytes), want %q", chunks, got.String(), consumed, len(data), want.String())
		}
		if !slices.Equal(gotPastes, pastes) {
			t.Fatalf("reads %q: pastes %q, want %q", chunks, gotPastes, pastes)
		}
	})
}
