package computer

import (
	"encoding/binary"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// However a viewer's RFB stream is cut into chunks, the scanner reports input
// for exactly the chunks in which a key, pointer or clipboard event ends and never gives
// up on a well-formed stream.
func TestPropertyInputScannerSeesEveryKeyAndPointerAcrossChunks(t *testing.T) {
	payload := func(r *rand.Rand, n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(proptest.Pick(r, 0, 2, 3, 4, 5, 6, 150, 248, 251, 255, r.Intn(256)))
		}
		return b
	}
	message := func(r *rand.Rand) ([]byte, bool) {
		switch r.Intn(10) {
		case 0:
			return append([]byte{0}, payload(r, 19)...), false
		case 1:
			n := r.Intn(6)
			b := []byte{2, 0, 0, 0}
			binary.BigEndian.PutUint16(b[2:], uint16(n))
			return append(b, payload(r, 4*n)...), false
		case 2:
			return append([]byte{3}, payload(r, 9)...), false
		case 3:
			return append([]byte{4}, payload(r, 7)...), true
		case 4:
			return append([]byte{5}, payload(r, 5)...), true
		case 5:
			n := r.Intn(20)
			b := make([]byte, 8)
			b[0] = 6
			length := int32(n)
			if r.Intn(2) == 0 {
				length = -length
			}
			binary.BigEndian.PutUint32(b[4:], uint32(length))
			// Pasting into the screen is operating it (FEN-1198).
			return append(b, payload(r, n)...), true
		case 6:
			return append([]byte{150}, payload(r, 9)...), false
		case 7:
			n := r.Intn(8)
			b := append([]byte{248}, payload(r, 7)...)
			return append(append(b, byte(n)), payload(r, n)...), false
		case 8:
			n := r.Intn(3)
			b := append([]byte{251}, payload(r, 5)...)
			return append(append(b, byte(n), 0), payload(r, 16*n)...), false
		default:
			return append([]byte{255, 0}, payload(r, 10)...), true
		}
	}
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		stream := append([]byte("RFB 003.008\n"), 1, 1)
		var inputEnds []int
		for range r.Intn(12) {
			b, input := message(r)
			stream = append(stream, b...)
			if input {
				inputEnds = append(inputEnds, len(stream))
			}
		}
		scanner := newInputScanner()
		for start := 0; start < len(stream); {
			end := min(len(stream), start+1+r.Intn(24))
			want := false
			for _, at := range inputEnds {
				if at > start && at <= end {
					want = true
				}
			}
			if got := scanner.feed(stream[start:end]); got != want {
				t.Fatalf("chunk [%d,%d) of %x: input=%t, want %t (input ends %v)", start, end, stream, got, want, inputEnds)
			}
			start = end
		}
		if !scanner.feed([]byte{4, 1, 0, 0, 0, 0, 0, 'a'}) {
			t.Fatalf("scanner stopped seeing input after the well-formed stream %x", stream)
		}
	})
}
