package commandstream

import (
	"bytes"
	"testing"
)

// INV-W2 (docs/invariants/README.md): one record read back is the record
// sent, and consecutive records keep their boundaries.
func FuzzRecordFraming(f *testing.F) {
	f.Add(byte(1), []byte("hello"), []byte{})
	f.Add(byte(0), []byte{}, bytes.Repeat([]byte{0}, chunk+1))
	f.Fuzz(func(t *testing.T, kind byte, first, second []byte) {
		var wire bytes.Buffer
		w := &records{out: &wire}
		if err := w.send(kind, first); err != nil {
			t.Fatal(err)
		}
		if err := w.send(kind^0xff, second); err != nil {
			t.Fatal(err)
		}
		for _, want := range []struct {
			kind byte
			data []byte
		}{{kind, first}, {kind ^ 0xff, second}} {
			gotKind, data, err := readRecord(&wire)
			if err != nil || gotKind != want.kind || !bytes.Equal(data, want.data) {
				t.Fatalf("INV-W2: sent kind %d, %d bytes; read kind %d, %d bytes, %v", want.kind, len(want.data), gotKind, len(data), err)
			}
		}
		if wire.Len() != 0 {
			t.Fatalf("INV-W2: %d bytes left after two records", wire.Len())
		}
	})
}
