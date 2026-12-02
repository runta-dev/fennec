package owner

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"path/filepath"
	"strings"

	"fennec/internal/board"
	_ "golang.org/x/image/webp"
)

var (
	errImageTooLarge    = errors.New("image exceeds model limits")
	errImageUnsupported = errors.New("image format could not be converted")
)

// convertExternalImage converts an image file that Go's standard decoders do
// not handle (such as HEIC/HEIF) to PNG bytes. Overridden in tests.
var convertExternalImage = board.ConvertImageToPNG

// isImageAttachment reports whether a should be delivered to the model as an
// image_url block (converting unsupported formats like WebP/HEIC first).
func isImageAttachment(a board.Attachment, data []byte) bool {
	if a.IsImage() {
		return true
	}
	mt := strings.ToLower(strings.TrimSpace(a.MediaType))
	if strings.HasPrefix(mt, "image/") && mt != "image/svg+xml" {
		return true
	}
	switch strings.ToLower(filepath.Ext(a.Name)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".heic", ".heif", ".bmp", ".tif", ".tiff":
		return true
	}
	return sniffRasterImage(data) != ""
}

// sniffRasterImage identifies common raster image formats from magic bytes.
func sniffRasterImage(data []byte) string {
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	if isHEIFData(data) {
		return "image/heic"
	}
	return ""
}

// isHEIFData reports whether data starts with an ISO BMFF ftyp box whose brand
// identifies a HEIC/HEIF still image.
func isHEIFData(data []byte) bool {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return false
	}
	boxEnd := len(data)
	if size := int(data[0])<<24 | int(data[1])<<16 | int(data[2])<<8 | int(data[3]); size >= 12 && size < boxEnd {
		boxEnd = size
	}
	for off := 8; off+4 <= boxEnd; off += 4 {
		if off == 12 {
			continue // minor_version
		}
		switch string(data[off : off+4]) {
		case "heic", "heix", "hevc", "hevx", "heim", "heis", "mif1", "msf1":
			return true
		}
	}
	return false
}

// prepareOwnerImage normalizes an image attachment to PNG or JPEG so every
// downstream model and MCP tool-result path accepts it inline. PNG and JPEG
// within model limits pass through unchanged; WebP, GIF, and HEIC/HEIF are
// converted to PNG (falling back to JPEG if PNG exceeds maxImageBytes).
func prepareOwnerImage(path string, a board.Attachment, data []byte) (string, []byte, error) {
	if len(data) == 0 {
		return "", nil, errImageUnsupported
	}
	detected := sniffRasterImage(data)
	if detected == "" {
		detected = strings.ToLower(strings.TrimSpace(a.MediaType))
	}
	// Pass through PNG and JPEG directly when already within model limits.
	if detected == "image/png" || detected == "image/jpeg" {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			if cfg.Width > maxImageSide || cfg.Height > maxImageSide || len(data) > maxImageBytes {
				return "", nil, errImageTooLarge
			}
			return detected, data, nil
		}
	}

	// Try decoding in Go first (covers WebP, GIF, and any mislabeled PNG/JPEG).
	if img, err := decodeGoImage(data); err == nil {
		return encodeModelImage(img)
	}

	// Fall back to external converters for formats Go does not decode (e.g. HEIC/HEIF).
	converted, err := convertExternalImage(path, data)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", errImageUnsupported, err)
	}
	img, _, err := image.Decode(bytes.NewReader(converted))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", errImageUnsupported, err)
	}
	return encodeModelImage(img)
}

func decodeGoImage(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageSide || cfg.Height > maxImageSide {
		return nil, errImageTooLarge
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	return img, err
}

func encodeModelImage(img image.Image) (string, []byte, error) {
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 || b.Dx() > maxImageSide || b.Dy() > maxImageSide {
		return "", nil, errImageTooLarge
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err == nil && out.Len() <= maxImageBytes {
		return "image/png", out.Bytes(), nil
	}
	// Flatten onto white before JPEG fallback so transparent pixels stay legible.
	flat := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(flat, flat.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, b.Min, draw.Over)
	for _, quality := range []int{85, 75, 60} {
		out.Reset()
		if err := jpeg.Encode(&out, flat, &jpeg.Options{Quality: quality}); err == nil && out.Len() <= maxImageBytes {
			return "image/jpeg", out.Bytes(), nil
		}
	}
	return "", nil, errImageTooLarge
}
