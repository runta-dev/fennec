package terminalinput

import (
	"bytes"
	"testing"
)

// decodeAll feeds data in the given pieces and flushes what is left, as the
// attach loop does once input goes idle.
func decodeAll(pieces ...[]byte) ([]byte, bool) {
	var d Decoder
	var out []byte
	for _, piece := range pieces {
		got, detach := d.Feed(piece)
		out = append(out, got...)
		if detach {
			return out, true
		}
	}
	return append(out, d.Flush()...), false
}

// longControl reports an escape sequence longer than the decoder holds
// across reads (64 bytes for CSI, 512 for string controls).
func longControl(data []byte) bool {
	for i := 0; i+1 < len(data); i++ {
		if data[i] != 27 {
			continue
		}
		limit, end := 64, i+2
		if stringControl(data[i:]) {
			limit = 512
			for end < len(data) && data[end] != 7 && !(data[end] == 27 && end+1 < len(data) && data[end+1] == '\\') {
				end++
			}
		} else if data[i+1] == '[' {
			for end < len(data) && (data[end] < 0x40 || data[end] > 0x7e) {
				end++
			}
		} else {
			continue
		}
		if end-i > limit {
			return true
		}
	}
	return false
}

// INV-T1 (docs/invariants/README.md): how transport reads split the input
// does not change what reaches the agent or whether it detaches, for input
// whose escape sequences fit the decoder's hold limits. Longer ones are the
// open counterexample TestReproLongEscapeSplitChangesDetach.
func FuzzDecoderIgnoresReadBoundaries(f *testing.F) {
	for _, seed := range []string{"abc\x03def", "\x1b[99;5u", "\x1b[27;5;99~", "\x1b[200~paste\x03\x1b[201~", "\x1b]11;rgb:0000/0000/0000\x07x", "\x1b\x1b[A", "plain"} {
		f.Add([]byte(seed), uint8(1))
	}
	f.Fuzz(func(t *testing.T, data []byte, split uint8) {
		if longControl(data) {
			return
		}
		cut := int(split) % (len(data) + 1)
		whole, wholeDetach := decodeAll(data)
		parts, partsDetach := decodeAll(data[:cut], data[cut:])
		if wholeDetach != partsDetach || !bytes.Equal(whole, parts) {
			t.Fatalf("INV-T1: %q split at %d: whole gives %q detach=%v, split gives %q detach=%v", data, cut, whole, wholeDetach, parts, partsDetach)
		}
	})
}
