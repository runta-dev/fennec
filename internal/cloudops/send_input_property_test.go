package cloudops

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A send operation accepts a lone Enter or any non-blank text of at most
// 16384 bytes without NUL, and nothing else.
func TestPropertySendOperationAcceptsLoneEnterAndNonBlankText(t *testing.T) {
	proptest.Run(t, 1000, func(t *testing.T, r *rand.Rand) {
		var text string
		switch r.Intn(6) {
		case 0:
			text = proptest.Pick(r, "\r", "\n", "\r\n")
		case 1:
			text = strings.Repeat(proptest.Pick(r, " ", "\t", "\n", "\r", "\r\n"), r.Intn(4))
		case 2:
			text = proptest.Text(r, 40)
		case 3:
			text = strings.Repeat("x", 16380+r.Intn(10))
		case 4:
			text = proptest.Word(r, 8) + "\x00" + proptest.Word(r, 8)
		default:
			text = proptest.Pick(r, "\r", "\n", "\r\n") + proptest.Text(r, 8)
		}
		lone := text == "\r" || text == "\n" || text == "\r\n"
		want := len(text) <= 16384 && !strings.ContainsRune(text, 0) && (lone || strings.TrimSpace(text) != "")
		err := Operation{Kind: "send", Address: "t" + strings.ToLower(proptest.Word(r, 4)), SessionID: strings.Repeat("a", 32), Text: text}.Validate()
		if (err == nil) != want {
			t.Fatalf("send %q (%d bytes): err %v, want valid=%v", text, len(text), err, want)
		}
	})
}
