//go:build invariantrepro

package owner

import (
	"strings"
	"testing"

	"fennec/internal/board"
)

// INV-O1 counterexample (docs/invariants/README.md): an owner turn that ends
// without posting has its last text posted for it, cut to board.MainMaxBody
// bytes. The cut is by byte, and PostMainReply refuses invalid UTF-8, so a
// long reply whose cut lands inside a multibyte character is dropped (only a
// daemon log line remains). An ASCII reply of the same length is posted.
func TestReproLongMultibyteOwnerReplyIsDropped(t *testing.T) {
	for _, tail := range []string{"xx", "€"} {
		s, project := setup(t)
		text := strings.Repeat("x", board.MainMaxBody-1) + tail
		Runner{Store: s}.fail(project.ID, 1, text, nil)
		channel, err := s.Main(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(channel.Messages) == 0 {
			t.Fatalf("INV-O1 violated: a %d-byte reply ending in %q was cut mid-character and never posted", len(text), tail)
		}
	}
}
