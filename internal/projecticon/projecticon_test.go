package projecticon

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
)

// A project icon in the house style: a soft vertical gradient behind one flat
// geometric mark.
const styled = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256">
  <defs>
    <linearGradient id="bg" x1="0" y1="0" x2="0" y2="1">
      <stop offset="0" stop-color="#f3f8ff"/>
      <stop offset="1" stop-color="#d9e8ff"/>
    </linearGradient>
  </defs>
  <rect width="256" height="256" fill="url(#bg)"/>
  <g transform="translate(58 58)">
    <path d="M70 0 L140 40 L70 80 L0 40 Z" fill="#5b8def"/>
    <path d="M0 40 L70 80 L70 140 L0 100 Z" fill="#3f6fd1"/>
    <path d="M140 40 L70 80 L70 140 L140 100 Z" fill="#2a54ad"/>
  </g>
</svg>`

func TestFromSVGRendersTheGradientAndTheMark(t *testing.T) {
	url, err := FromSVG([]byte(styled))
	if err != nil {
		t.Fatal(err)
	}
	encoded, ok := strings.CutPrefix(url, "data:image/png;base64,")
	if !ok {
		t.Fatal(url[:40])
	}
	data, _ := base64.StdEncoding.DecodeString(encoded)
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != Size || img.Bounds().Dy() != Size {
		t.Fatalf("%v %v", err, img.Bounds())
	}
	// Top and bottom of the background differ (the gradient), and the centre
	// is the mark's blue.
	tr, tg, tb, ta := img.At(4, 4).RGBA()
	br, bg, bb, _ := img.At(4, Size-5).RGBA()
	if ta>>8 != 255 || [3]uint32{tr, tg, tb} == [3]uint32{br, bg, bb} || tr>>8 < 0xe0 {
		t.Fatalf("background %x,%x,%x → %x,%x,%x", tr>>8, tg>>8, tb>>8, br>>8, bg>>8, bb>>8)
	}
	cr, _, cb, _ := img.At(Size/2, Size/2+20).RGBA()
	if cb>>8 < 0x90 || cr>>8 > 0x70 {
		t.Fatalf("centre %x %x", cr>>8, cb>>8)
	}
	if len(url) > 256<<10 {
		t.Fatalf("icon is %d bytes", len(url))
	}
}

func TestFromSVGRefusesWhatWouldNotDraw(t *testing.T) {
	for name, svg := range map[string]string{
		"text":       `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><text x="1" y="5">A</text></svg>`,
		"filter":     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><filter id="f"/><rect width="10" height="10"/></svg>`,
		"not square": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 10"><rect width="20" height="10"/></svg>`,
		"no viewBox": `<svg xmlns="http://www.w3.org/2000/svg"><rect width="20" height="20"/></svg>`,
		"blank":      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="none"/></svg>`,
		"not svg":    `hello`,
	} {
		if _, err := FromSVG([]byte(svg)); err == nil {
			t.Errorf("%s: rendered", name)
		}
	}
}
