package projecticon

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/png"
	"math"
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A line's stroke width is in viewBox units, so the drawn line is as thick as
// the width scaled by the icon size over the viewBox size.
func TestPropertyStrokeWidthScalesWithViewBox(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		box := proptest.Pick(r, 12.0, 16.0, 24.0, 32.0, 48.0, 64.0, 100.0, 128.0, 512.0)
		scale := Size / box
		want := 3 + r.Float64()*30
		width := want / scale
		svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %g %g"><path d="M0 %g H%g" stroke="#000000" stroke-width="%g" fill="none"/></svg>`, box, box, box/2, box, width)
		url, err := FromSVG([]byte(svg))
		if err != nil {
			t.Fatalf("%s: %v", svg, err)
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(url, "data:image/png;base64,"))
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		var covered float64
		for y := range Size {
			_, _, _, a := img.At(Size/2, y).RGBA()
			covered += float64(a) / 0xffff
		}
		if math.Abs(covered-want) > 1.5 {
			t.Fatalf("%s: line is %.1f px thick, want %.1f", svg, covered, want)
		}
	})
}
