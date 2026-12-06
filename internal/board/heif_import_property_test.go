package board

import (
	"bytes"
	"encoding/binary"
	"image"
	pixelcolor "image/color"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"fennec/internal/proptest"
)

// Any HEIF-branded photo, whichever brand and wherever the brand sits in its
// ftyp box, is imported as an image with the converted picture's size.
func TestPropertyHEIFPhotosImportAsImages(t *testing.T) {
	bin := t.TempDir()
	picture := filepath.Join(bin, "picture.png")
	script := "#!/bin/sh\nexec /bin/cp \"" + picture + "\" \"$2\"\n"
	if err := os.WriteFile(filepath.Join(bin, "heif-convert"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("TMPDIR", t.TempDir())
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		width, height := 4+r.Intn(60), 4+r.Intn(60)
		img := image.NewNRGBA(image.Rect(0, 0, width, height))
		for i := range img.Pix {
			img.Pix[i] = byte(r.Intn(256))
		}
		img.Set(0, 0, pixelcolor.NRGBA{A: 255})
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(picture, encoded.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		brands := []string{"isom", "mp41", "msf1"}
		brands = brands[:r.Intn(len(brands))]
		brand := proptest.Pick(r, "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1")
		major := proptest.Pick(r, brand, "isom")
		at := r.Intn(len(brands) + 1)
		brands = append(brands[:at], append([]string{brand}, brands[at:]...)...)
		box := []byte("\x00\x00\x00\x00ftyp" + major + "\x00\x00\x00\x00")
		for _, b := range brands {
			box = append(box, b...)
		}
		binary.BigEndian.PutUint32(box[:4], uint32(len(box)))
		payload := make([]byte, r.Intn(512))
		r.Read(payload)
		data := append(box, payload...)
		store := Store{Home: t.TempDir()}
		attachment, err := store.ImportImage(data)
		if err != nil {
			t.Fatalf("brands %q major %q: %v", brands, major, err)
		}
		if !attachment.IsImage() || attachment.Width != width || attachment.Height != height || !store.HasAttachment(attachment) {
			t.Fatalf("brands %q: imported %+v, want a %dx%d image", brands, attachment, width, height)
		}
	})
}
