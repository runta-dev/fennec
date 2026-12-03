package wrapped

import (
	"hash/fnv"
	"math"
)

// NotePalette is the greeting card's one paper palette. Every note's color
// comes from it, and no two notes on a card share one.
var NotePalette = []string{
	"#FFF4DA", // butter
	"#FBE3D6", // peach
	"#E3F0E6", // sage
	"#E4ECF7", // powder blue
}

// NoteLayout is one note on the greeting card, in card pixels (1080x1920).
type NoteLayout struct {
	Agent  string  `json:"agent"`
	Line   string  `json:"line"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Rotate float64 `json:"rotate"` // degrees, 3 to 6 either way
	Color  string  `json:"color"`
}

const (
	noteCardW  = 1080.0
	noteMinRot = 3.0
	noteMaxRot = 6.0
	// noteGap is the space between unrotated notes. A note of at most
	// 720x480 turned 6° grows by under 30px a side, so 72px keeps every
	// pair apart for any seed.
	noteGap = 72.0
)

// LayoutSignedNotes places 1 to 3 notes: one or two centered, three as a
// loose collage of two above one. Positions are fixed per count and the
// tilt and color come from the agent name, so the same notes always land
// the same way.
func LayoutSignedNotes(quotes []AgentQuote) []NoteLayout {
	if len(quotes) == 0 {
		return nil
	}
	if len(quotes) > MaxAskAgents {
		quotes = quotes[:MaxAskAgents]
	}
	slots := noteSlots(len(quotes))
	used := map[int]bool{}
	out := make([]NoteLayout, 0, len(quotes))
	for i, q := range quotes {
		seed := noteSeed(q.Agent)
		c := int(seed % uint32(len(NotePalette)))
		for used[c] {
			c = (c + 1) % len(NotePalette)
		}
		used[c] = true
		s := slots[i]
		out = append(out, NoteLayout{Agent: q.Agent, Line: q.Line, X: s.x, Y: s.y, W: s.w, H: s.h,
			Rotate: noteRotation(seed, i), Color: NotePalette[c]})
	}
	return out
}

type noteSlot struct{ x, y, w, h float64 }

func noteSlots(n int) []noteSlot {
	switch n {
	case 1:
		w, h := 760.0, 520.0
		return []noteSlot{{(noteCardW - w) / 2, 600, w, h}}
	case 2:
		// Side by side, tilted outward; tall enough for a 120-character line.
		w, h := 460.0, 580.0
		x0 := (noteCardW - 2*w - noteGap) / 2
		return []noteSlot{{x0, 540, w, h}, {x0 + w + noteGap, 600, w, h}}
	}
	// Two rows: two on top (outward tilt) and one centered below, clear of the
	// headline and fully inside the card at the 120-character cap.
	w, h := 400.0, 360.0
	x0 := (noteCardW - 2*w - noteGap) / 2
	return []noteSlot{
		{x0, 520, w, h},
		{x0 + w + noteGap, 540, w, h},
		{(noteCardW - w) / 2, 520 + h + noteGap, w, h},
	}
}

func noteSeed(agent string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(agent))
	return h.Sum32()
}

// noteRotation is 3 to 6 degrees. Left/even notes lean out left, right/odd
// notes lean out right; the centered third note stays nearly upright.
func noteRotation(seed uint32, index int) float64 {
	mag := noteMinRot + float64(seed%31)/30*(noteMaxRot-noteMinRot)
	if index == 2 {
		mag = mag / 3
	}
	if index%2 == 0 {
		mag = -mag
	}
	return math.Round(mag*10) / 10
}

// NoteBounds returns the axis-aligned bounding box of a rotated note.
func NoteBounds(n NoteLayout) (minX, minY, maxX, maxY float64) {
	cx := n.X + n.W/2
	cy := n.Y + n.H/2
	rad := n.Rotate * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	minX, minY = math.Inf(1), math.Inf(1)
	maxX, maxY = math.Inf(-1), math.Inf(-1)
	for _, c := range [][2]float64{{n.X, n.Y}, {n.X + n.W, n.Y}, {n.X + n.W, n.Y + n.H}, {n.X, n.Y + n.H}} {
		dx, dy := c[0]-cx, c[1]-cy
		x := cx + dx*cos - dy*sin
		y := cy + dx*sin + dy*cos
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	return
}

// NotesOverlap reports whether two notes' rotated bounding boxes overlap.
func NotesOverlap(a, b NoteLayout) bool {
	ax0, ay0, ax1, ay1 := NoteBounds(a)
	bx0, by0, bx1, by1 := NoteBounds(b)
	return ax0 < bx1 && ax1 > bx0 && ay0 < by1 && ay1 > by0
}
