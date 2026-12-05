package audit

import (
	"strings"
	"testing"
)

// INV-A1 (docs/invariants/README.md): Redact never lets a credential it
// recognizes through, and its output is at most maxChars bytes plus the
// ellipsis.
func FuzzRedactRemovesCredentials(f *testing.F) {
	f.Add("curl -H", "abcdefghijklmnop", "done", 1024)
	f.Add("€", "A1b2C3d4E5f6G7h8", "☃", 40)
	f.Fuzz(func(t *testing.T, before, body, after string, maxChars int) {
		const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
		var token strings.Builder
		for i := 0; i < len(body); i++ {
			token.WriteByte(alphabet[int(body[i])%len(alphabet)])
		}
		for token.Len() < 16 {
			token.WriteByte('x')
		}
		if maxChars <= 0 || maxChars > 1<<16 {
			maxChars = 1024
		}
		if strings.Contains(before+after, token.String()) {
			return
		}
		for _, secret := range []string{"sk-" + token.String(), "ghp_" + token.String()} {
			for _, line := range []string{
				before + " " + secret + " " + after,
				before + " Authorization: Bearer " + token.String() + " " + after,
				before + " OPENAI_API_KEY=" + token.String() + " " + after,
			} {
				got := Redact(line, maxChars)
				if strings.Contains(got, token.String()) {
					t.Fatalf("INV-A1: Redact(%q) kept the credential: %q", line, got)
				}
				if len(got) > maxChars+len("…") {
					t.Fatalf("INV-A1: Redact(_, %d) returned %d bytes", maxChars, len(got))
				}
			}
		}
	})
}
