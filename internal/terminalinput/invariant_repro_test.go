//go:build invariantrepro

package terminalinput

import (
	"bytes"
	"strings"
	"testing"
)

// INV-T1 counterexample (docs/invariants/README.md): a CSI prefix longer than
// 64 bytes is flushed when a read ends inside it but swallowed whole when it
// arrives in one read, so a Ctrl-C after it detaches only in the first case.
func TestReproLongEscapeSplitChangesDetach(t *testing.T) {
	prefix := "\x1b[" + strings.Repeat("0", 63)
	data := []byte(prefix + "\x03A")
	whole, wholeDetach := decodeAll(data)
	split, splitDetach := decodeAll(data[:len(prefix)], data[len(prefix):])
	if wholeDetach != splitDetach || !bytes.Equal(whole, split) {
		t.Fatalf("INV-T1 violated: in one read: %q detach=%v; split after the %d-byte prefix: %q detach=%v",
			whole, wholeDetach, len(prefix), split, splitDetach)
	}
}
