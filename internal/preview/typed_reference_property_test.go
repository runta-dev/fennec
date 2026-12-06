package preview

import (
	"encoding/json"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A typed attachment reference on its own line of a session log becomes a
// card part, in order, while the surrounding text is kept; inside a code
// fence it stays literal text.
func TestPropertyTypedReferenceLinesBecomeCards(t *testing.T) {
	const hex = "0123456789abcdef"
	lower := func(r *rand.Rand, n int) string {
		var b strings.Builder
		for range n {
			b.WriteByte(byte('a' + r.Intn(26)))
		}
		return b.String()
	}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		var lines []string
		var refs []Reference
		var text strings.Builder
		for range 1 + r.Intn(8) {
			if r.Intn(3) == 0 {
				ref := Reference{Ref: "pv_", Title: strings.TrimSpace(proptest.Printable(r, 40))}
				for range 32 {
					ref.Ref += string(hex[r.Intn(len(hex))])
				}
				if r.Intn(2) == 0 {
					ref.Session = lower(r, 3+r.Intn(10)) + "-" + lower(r, 3+r.Intn(10))
				} else {
					for range 32 {
						ref.Session += string(hex[r.Intn(len(hex))])
					}
				}
				if r.Intn(2) == 0 {
					ref.Name, ref.MIME, ref.Size = proptest.Word(r, 8)+".png", "image/png", int64(r.Intn(1<<20))
				}
				data, _ := json.Marshal(ref)
				lines = append(lines, string(data))
				refs = append(refs, ref)
				continue
			}
			line := proptest.Word(r, 8) + " " + proptest.Word(r, 8)
			lines = append(lines, line)
			text.WriteString(line + "\n")
		}
		input := strings.Join(lines, "\n") + "\n"
		fenced := r.Intn(4) == 0
		if fenced {
			input = "```json\n" + input + "```\n"
		}
		var gotRefs []Part
		var gotText strings.Builder
		for _, part := range Parse(input) {
			if part.Ref != "" {
				gotRefs = append(gotRefs, part)
			}
			gotText.WriteString(part.Text)
		}
		if fenced {
			if len(gotRefs) != 0 || gotText.String() != input {
				t.Fatalf("fenced example %q parsed as %v", input, gotRefs)
			}
			return
		}
		if len(gotRefs) != len(refs) {
			t.Fatalf("%q: %d cards, want %d", input, len(gotRefs), len(refs))
		}
		for i, ref := range refs {
			if gotRefs[i].Ref != ref.Ref || gotRefs[i].Session != ref.Session {
				t.Fatalf("%q: card %d is %+v, want %s/%s", input, i, gotRefs[i], ref.Session, ref.Ref)
			}
		}
		if gotText.String() != text.String() {
			t.Fatalf("%q: text %q, want %q", input, gotText.String(), text.String())
		}
	})
}
