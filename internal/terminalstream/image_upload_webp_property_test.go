package terminalstream

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"os"
	"testing"

	"fennec/internal/clipboard"
	"fennec/internal/pasteimage"
	"fennec/internal/proptest"
)

// A pasted image uploaded in any chunking, as PNG or as compressed WebP,
// reaches the agent as a valid PNG with the original dimensions.
func TestPropertyPastedImageUploadReachesAgentAsPNG(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		width, height := 1+r.Intn(24), 1+r.Intn(24)
		img := image.NewNRGBA(image.Rect(0, 0, width, height))
		for i := range img.Pix {
			img.Pix[i] = byte(r.Intn(256))
		}
		img.Set(0, 0, color.NRGBA{A: 255})
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, img); err != nil {
			t.Fatal(err)
		}
		data := encoded.Bytes()
		if r.Intn(3) != 0 {
			var err error
			if data, err = pasteimage.Compress(data); err != nil {
				t.Fatal(err)
			}
		}
		var upload imageUpload
		var path string
		for offset, first := 0, true; offset < len(data); first = false {
			n := min(len(data)-offset, 1+r.Intn(len(data)))
			frame := Frame{Data: data[offset:min(offset+n, len(data))]}
			if first {
				frame.Bytes = len(data)
			}
			offset += n
			got, err := upload.accept(frame)
			if err != nil {
				t.Fatalf("%dx%d upload of %d bytes (%q...) refused: %v", width, height, len(data), data[:min(12, len(data))], err)
			}
			if got != "" && offset < len(data) {
				t.Fatal("image delivered before its last chunk")
			}
			path = got
		}
		if path == "" {
			t.Fatal("complete upload delivered no image")
		}
		saved, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := clipboard.ValidatePNG(saved); err != nil {
			t.Fatalf("agent received a non-PNG image: %v", err)
		}
		config, err := png.DecodeConfig(bytes.NewReader(saved))
		if err != nil || config.Width != width || config.Height != height {
			t.Fatalf("agent image %dx%d (%v), want %dx%d", config.Width, config.Height, err, width, height)
		}
	})
}
