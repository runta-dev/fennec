package terminalstream

import (
	"bufio"
	"bytes"
	"io"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// However a frame stream is chunked, the frame scanner yields exactly the
// newline-terminated frames and never the fragment a cut connection leaves.
func TestPropertyFrameScannerDropsCutTail(t *testing.T) {
	unbroken := strings.NewReplacer("\n", "", "\r", "")
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		var stream bytes.Buffer
		var want []string
		for range r.Intn(6) {
			frame := unbroken.Replace(proptest.Text(r, 30))
			want = append(want, frame)
			stream.WriteString(frame + proptest.Pick(r, "\n", "\r\n"))
		}
		if r.Intn(2) == 0 {
			stream.WriteString(`{"type":"output","data":"` + proptest.Word(r, 20))
		}
		data := stream.Bytes()
		scanner := bufio.NewScanner(&chunkedFrameReader{data: data, r: r})
		scanner.Split(scanFrameLines)
		var got []string
		for scanner.Scan() {
			got = append(got, scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("stream %q scanned as %q, want %q", data, got, want)
		}
	})
}

type chunkedFrameReader struct {
	data []byte
	r    *rand.Rand
}

func (c *chunkedFrameReader) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, io.EOF
	}
	n := min(len(p), len(c.data), 1+c.r.Intn(16))
	copy(p, c.data[:n])
	c.data = c.data[n:]
	return n, nil
}
