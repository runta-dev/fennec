//go:build invariantrepro

package audit

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// INV-A2 counterexample (docs/invariants/README.md): Redact bounds length by
// slicing bytes, so it can cut a multibyte character in half; audit entries
// and start-failure text then carry invalid UTF-8.
func TestReproRedactSplitsMultibyteText(t *testing.T) {
	got := Redact("rm "+strings.Repeat("€", 10), 10)
	if !utf8.ValidString(got) {
		t.Fatalf("INV-A2 violated: Redact returned invalid UTF-8 %q", got)
	}
}
