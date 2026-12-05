package boardwire

import (
	"bytes"
	"strings"
	"testing"
)

// INV-W1 (docs/invariants/README.md): Decode(Encode(x)) == x and Encode never
// grows a payload, for every payload that does not itself begin with the
// frame prefix (board payloads are JSON objects; the prefixed case is
// TestReproPrefixedPayloadIsNotRoundTripped).
func FuzzEncodeDecodeRoundTrip(f *testing.F) {
	f.Add([]byte(`{"seen":{},"events":[]}`))
	f.Add([]byte(strings.Repeat(`{"object":"projects/a/requests/1.json"}`, 64)))
	f.Add(bytes.Repeat([]byte{0xff, 0x00, 0x7f}, 700))
	f.Fuzz(func(t *testing.T, data []byte) {
		if bytes.HasPrefix(data, prefix) {
			return
		}
		encoded := Encode(data)
		if len(encoded) > len(data) {
			t.Fatalf("INV-W1: Encode grew %d bytes to %d", len(data), len(encoded))
		}
		decoded, err := Decode(encoded)
		if err != nil || !bytes.Equal(decoded, data) {
			t.Fatalf("INV-W1: %d bytes did not round-trip (%v)", len(data), err)
		}
	})
}
