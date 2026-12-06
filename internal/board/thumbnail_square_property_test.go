package board

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"image/png"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Any image's thumbnail is a square JPEG as wide as the image's short side up
// to ThumbnailSide, and keeps a uniform image's colour.
func TestPropertyThumbnailIsSharpSquare(t *testing.T) {
	const prefix = "data:image/jpeg;base64,"
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		width, height := 1+r.Intn(400), 1+r.Intn(400)
		src := image.NewNRGBA(image.Rect(0, 0, width, height))
		shade := [3]uint8{uint8(r.Intn(256)), uint8(r.Intn(256)), uint8(r.Intn(256))}
		for i := 0; i < len(src.Pix); i += 4 {
			src.Pix[i], src.Pix[i+1], src.Pix[i+2], src.Pix[i+3] = shade[0], shade[1], shade[2], 255
		}
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, src); err != nil {
			t.Fatal(err)
		}
		attachment, err := NewAttachment(encoded.Bytes())
		if err != nil || !strings.HasPrefix(attachment.Thumbnail, prefix) {
			t.Fatalf("%dx%d: thumbnail %.40q, %v", width, height, attachment.Thumbnail, err)
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(attachment.Thumbnail, prefix))
		if err != nil {
			t.Fatal(err)
		}
		thumb, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		side := min(width, height, ThumbnailSide)
		if b := thumb.Bounds(); b.Dx() != side || b.Dy() != side {
			t.Fatalf("%dx%d: thumbnail is %dx%d, want %d square", width, height, b.Dx(), b.Dy(), side)
		}
		cr, cg, cb, _ := thumb.At(side/2, side/2).RGBA()
		for i, got := range []uint32{cr >> 8, cg >> 8, cb >> 8} {
			if diff := int(got) - int(shade[i]); diff < -12 || diff > 12 {
				t.Fatalf("%dx%d: centre channel %d is %d, want about %d", width, height, i, got, shade[i])
			}
		}
	})
}
