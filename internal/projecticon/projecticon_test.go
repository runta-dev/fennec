package projecticon

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"
	"testing"
)

// A project icon in the house style (FEN-380): one solid background colour
// behind one flat white mark.
const styled = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 256 256">
  <rect width="256" height="256" fill="#4f7be0"/>
  <path d="M128 70 L186 104 L186 160 L128 194 L70 160 L70 104 Z" fill="#ffffff"/>
  <path d="M128 112 L150 128 L128 144 L106 128 Z" fill="#2f55b0"/>
</svg>`

func TestFromSVGRendersTheBackgroundAndTheMark(t *testing.T) {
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
	// The corners are the flat blue background, the mark is white, and its
	// centre is the deeper blue detail.
	for _, at := range [][2]int{{4, 4}, {4, Size - 5}, {Size - 5, 4}} {
		r, g, b, a := img.At(at[0], at[1]).RGBA()
		if a>>8 != 255 || r>>8 != 0x4f || g>>8 != 0x7b || b>>8 != 0xe0 {
			t.Fatalf("background at %v: %x,%x,%x", at, r>>8, g>>8, b>>8)
		}
	}
	if r, g, b, _ := img.At(Size/2, 90).RGBA(); r>>8 < 0xf0 || g>>8 < 0xf0 || b>>8 < 0xf0 {
		t.Fatalf("mark %x,%x,%x", r>>8, g>>8, b>>8)
	}
	if r, _, b, _ := img.At(Size/2, Size/2).RGBA(); b>>8 < 0x90 || r>>8 > 0x60 {
		t.Fatalf("centre %x %x", r>>8, b>>8)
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
		"gradient":   `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><defs><linearGradient id="g"><stop offset="0" stop-color="#fff"/><stop offset="1" stop-color="#000"/></linearGradient></defs><rect width="10" height="10" fill="url(#g)"/></svg>`,
		"radial":     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><radialGradient id="g"/><rect width="10" height="10" fill="#f00"/></svg>`,
	} {
		if _, err := FromSVG([]byte(svg)); err == nil {
			t.Errorf("%s: rendered", name)
		}
	}
}
