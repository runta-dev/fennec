//go:build invariantrepro

package boardwire

import (
	"bytes"
	"testing"
)

// INV-W1 counterexample (docs/invariants/README.md): Encode passes short or
// incompressible payloads through unchanged and Decode treats any payload
// that begins with the frame prefix as compressed. Board payloads are JSON
// objects, so the cost is nil today; a non-JSON payload would break.
func TestReproPrefixedPayloadIsNotRoundTripped(t *testing.T) {
	data := append(append([]byte{}, prefix...), "plain text"...)
	decoded, err := Decode(Encode(data))
	if err != nil || !bytes.Equal(decoded, data) {
		t.Fatalf("INV-W1 violated: %q came back as %q (%v)", data, decoded, err)
	}
}
