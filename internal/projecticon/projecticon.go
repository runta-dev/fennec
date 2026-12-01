// Package projecticon turns the SVG an agent draws for a project (FEN-267)
// into the PNG data URL every Fennec client already shows as the project's
// icon. It lives outside internal/board so the SVG renderer stays out of the
// iPhone framework: only fen and fennec-terminal link it, through
// board.RenderIcon.
package projecticon

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"os"
	"regexp"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// Size is the rendered icon's side in pixels. Desktop and iPhone draw project
// icons at up to about 60 pt, so 256 px stays sharp at 3x and fits well under
// the board's 256 KB icon limit.
const Size = 256

const maxSVG = 256 << 10

// FromSVGFile renders the SVG file at path; see FromSVG.
func FromSVGFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSVG+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxSVG {
		return "", fmt.Errorf("the SVG is larger than %d KB", maxSVG>>10)
	}
	return FromSVG(data)
}

// gradient finds a gradient definition. Project icons are flat (FEN-380), so
// one is refused instead of drawn.
var gradient = regexp.MustCompile(`<\s*(?:[A-Za-z_][\w.-]*:)?(?:linear|radial)Gradient\b`)

// FromSVG renders a square SVG to a Size×Size PNG data URL. It refuses what
// would not draw as written: elements the renderer doesn't support (text,
// filters, images, masks), a missing or non-square viewBox, and a blank
// result. It also refuses gradients: project icons are flat (FEN-380).
func FromSVG(data []byte) (string, error) {
	if gradient.Match(data) {
		return "", errors.New("project icons are flat: fill with solid colours only, without <linearGradient> or <radialGradient>")
	}
	icon, err := oksvg.ReadIconStream(bytes.NewReader(data), oksvg.StrictErrorMode)
	if err != nil {
		return "", fmt.Errorf("cannot draw this SVG (%v); use only paths, basic shapes, groups and transforms with solid fills", err)
	}
	box := icon.ViewBox
	if box.W <= 0 || box.H <= 0 {
		return "", errors.New(`the SVG needs a viewBox, e.g. viewBox="0 0 256 256"`)
	}
	if math.Abs(box.W-box.H) > 0.01*math.Max(box.W, box.H) {
		return "", fmt.Errorf("the SVG must be square (its viewBox is %gx%g)", box.W, box.H)
	}
	icon.SetTarget(0, 0, Size, Size)
	img := image.NewNRGBA(image.Rect(0, 0, Size, Size))
	scanner := rasterx.NewScannerGV(Size, Size, img, img.Bounds())
	icon.Draw(rasterx.NewDasher(Size, Size, scanner), 1)
	if blank(img) {
		return "", errors.New("the SVG drew nothing")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}

func blank(img *image.NRGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0 {
			return false
		}
	}
	return true
}
