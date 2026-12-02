package board

import (
	"bytes"
	"encoding/binary"
	"image"
	pixelcolor "image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestConvertImageToPNGFromHEIC(t *testing.T) {
	enc, err := exec.LookPath("heif-enc")
	if err != nil {
		t.Skip("heif-enc not installed")
	}
	dir := t.TempDir()
	srcPNG := filepath.Join(dir, "in.png")
	heicPath := filepath.Join(dir, "in.heic")

	img := image.NewNRGBA(image.Rect(0, 0, 32, 24))
	for y := 0; y < 24; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, pixelcolor.NRGBA{R: 200, G: 80, B: 40, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(srcPNG, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(enc, "-o", heicPath, srcPNG).CombinedOutput(); err != nil {
		// Fall back to AVIF/HEIF container if no HEVC encoder plugin is installed.
		if out2, err2 := exec.Command(enc, "-A", "-o", heicPath, srcPNG).CombinedOutput(); err2 != nil {
			t.Skipf("heif-enc cannot encode test fixture: %v (%s) / %v (%s)", err, out, err2, out2)
		}
	}
	heicBytes, err := os.ReadFile(heicPath)
	if err != nil {
		t.Fatal(err)
	}
	converted, err := ConvertImageToPNG(heicPath, heicBytes)
	if err != nil {
		t.Fatalf("ConvertImageToPNG: %v", err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(converted))
	if err != nil || format != "png" || cfg.Width != 32 || cfg.Height != 24 {
		t.Fatalf("decoded = %s %dx%d (err=%v), want png 32x24", format, cfg.Width, cfg.Height, err)
	}
	store := Store{Home: t.TempDir()}
	attachment, err := store.ImportImage(heicBytes)
	if err != nil {
		t.Fatal(err)
	}
	if !attachment.IsImage() || attachment.Width != 32 || attachment.Height != 24 || attachment.Thumbnail == "" || !store.HasAttachment(attachment) {
		t.Fatalf("HEIC did not become a stored image: %+v", attachment)
	}
	large := append(append([]byte(nil), heicBytes...), make([]byte, MaxFileBytes)...)
	if _, err := store.ImportImage(large); err != nil {
		t.Fatalf("image above the ordinary file limit: %v", err)
	}
}

func TestHEIFImageBrands(t *testing.T) {
	for _, brand := range []string{"heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1", "mp42", "avif"} {
		header := append([]byte{0, 0, 0, 20}, []byte("ftypisom\x00\x00\x00\x00"+brand)...)
		want := brand != "mp42" && brand != "avif"
		if got := isHEIFImage(header); got != want {
			t.Errorf("brand %s: got %v want %v", brand, got, want)
		}
		binary.BigEndian.PutUint32(header[:4], 16)
		if isHEIFImage(header) {
			t.Errorf("brand outside ftyp box accepted: %s", brand)
		}
	}
	for _, data := range [][]byte{nil, []byte("not an image"), []byte("\x00\x00\x00\x40ftypheic")} {
		if isHEIFImage(data) {
			t.Fatalf("invalid container accepted: %x", data)
		}
	}
}
