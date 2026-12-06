package owner

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// Every decodable raster attachment, however labeled, reaches the model as a
// PNG or JPEG of the same size.
func TestPropertyOwnerImagesReachTheModelAsPNGOrJPEG(t *testing.T) {
	s, _ := setup(t)
	runner := Runner{Store: s}
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		w, h := 1+r.Intn(40), 1+r.Intn(40)
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for i := range img.Pix {
			img.Pix[i] = byte(r.Intn(256))
		}
		var buf bytes.Buffer
		format := proptest.Pick(r, "png", "jpeg", "gif")
		var err error
		switch format {
		case "png":
			err = png.Encode(&buf, img)
		case "jpeg":
			err = jpeg.Encode(&buf, img, &jpeg.Options{Quality: 1 + r.Intn(100)})
		case "gif":
			err = gif.Encode(&buf, img, &gif.Options{NumColors: 2 + r.Intn(255)})
		}
		if err != nil {
			t.Fatal(err)
		}
		a := board.Attachment{
			ID:        "shot",
			Name:      "shot" + proptest.Pick(r, ".png", ".jpg", ".gif", ".webp", ".heic", ""),
			MediaType: proptest.Pick(r, "image/"+format, "image/webp", "image/heic", "application/octet-stream", ""),
			Width:     w, Height: h,
		}
		path := s.AttachmentPath(a)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		url := ""
		for _, part := range runner.content("", []board.MainMessage{{Attachments: []board.Attachment{a}}}) {
			if part["type"] == "image_url" {
				url = part["image_url"].(map[string]any)["url"].(string)
			}
		}
		header, encoded, _ := strings.Cut(url, ";base64,")
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			t.Fatal(err)
		}
		cfg, got, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || (got != "png" && got != "jpeg") || header != "data:image/"+got || cfg.Width != w || cfg.Height != h {
			t.Fatalf("a %dx%d %s labeled %q %q reached the model as %.40q, a %dx%d %s (%v)", w, h, format, a.Name, a.MediaType, url, cfg.Width, cfg.Height, got, err)
		}
	})
}
