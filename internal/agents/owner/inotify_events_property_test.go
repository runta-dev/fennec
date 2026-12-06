//go:build linux

package owner

import (
	"encoding/binary"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
	"golang.org/x/sys/unix"
)

// Any read of an inotify fd, whole, cut short or with a corrupt length,
// decodes to a prefix of the events it holds and never reads past its bytes.
func TestPropertyInotifyReadsDecodeWithinTheirBytes(t *testing.T) {
	proptest.Run(t, 2000, func(t *testing.T, r *rand.Rand) {
		var buf []byte
		var want []inotifyEvent
		var ends []int
		for i := r.Intn(6); i > 0; i-- {
			ev := inotifyEvent{wd: int32(r.Intn(64)), mask: uint32(r.Intn(1 << 16)), name: proptest.Pick(r, "", channelFile, proptest.Word(r, 30))}
			size := len(ev.name)
			if size > 0 || r.Intn(2) == 0 {
				size += 1 + r.Intn(16)
			}
			header := make([]byte, unix.SizeofInotifyEvent)
			binary.NativeEndian.PutUint32(header[0:], uint32(ev.wd))
			binary.NativeEndian.PutUint32(header[4:], ev.mask)
			binary.NativeEndian.PutUint32(header[12:], uint32(size))
			name := make([]byte, size)
			copy(name, ev.name)
			buf = append(append(buf, header...), name...)
			want = append(want, ev)
			ends = append(ends, len(buf))
		}
		switch r.Intn(3) {
		case 1:
			buf = buf[:r.Intn(len(buf)+1)]
		case 2:
			if len(want) > 0 {
				i := r.Intn(len(want))
				start := 0
				if i > 0 {
					start = ends[i-1]
				}
				binary.NativeEndian.PutUint32(buf[start+12:], uint32(len(buf)-start)+uint32(r.Intn(1<<20)))
				ends = ends[:i]
			}
		}
		whole := 0
		for _, end := range ends {
			if end <= len(buf) {
				whole++
			}
		}
		got := parseEvents(slices.Clip(buf))
		if !slices.Equal(got, want[:whole]) {
			t.Fatalf("decoded %+v from %d bytes, want the first %d of %+v", got, len(buf), whole, want)
		}
	})
}
