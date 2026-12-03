package wrapped

import (
	"math"
	"strings"
)

// Greeting-card note style: tints, tabs, and geometry live here so the card
// is restyled in one place. CSS under .cn in render/assets/style.css mirrors
// the visual tokens (radius, shadow, padding, tab size); layout numbers are
// applied as inline left/top/width/height/rotate/z-index from LayoutSignedNotes.
const (
	NoteTintCodex  = "#E6EAF7"
	NoteTintClaude = "#F5E6E0"
	NoteTintCursor = "#F0F1F3" // brighter than the mock's dull #E8E8EA
	NoteEmptyTint  = NoteTintCursor

	NoteTabCodex  = "#7A9DFF"
	NoteTabClaude = "#D97757"
	NoteTabCursor = "#2F2F2F"
	NoteEmptyTab  = NoteTabCursor

	NoteCardW      = 1080.0
	NoteCardH      = 1920.0
	NoteRadiusPx   = 22
	NoteTabH1      = 16
	NoteTabW1      = 104
	NoteTabH2      = 14
	NoteTabW2      = 92
	NoteTabH3      = 12
	NoteTabW3      = 80
	NoteOverlapMax = 16.0 // two-up horizontal overlap stays this narrow
	NoteSigInset   = 40.0 // signature stays this far from the right / overlap edge
)

// NotePalette lists every allowed note fill. Render falls back to the first
// entry when a stored color is unknown.
var NotePalette = []string{NoteTintCodex, NoteTintClaude, NoteTintCursor}

// NoteLayout is one note on the greeting card, in card pixels (1080x1920).
type NoteLayout struct {
	Agent  string  `json:"agent"`
	Line   string  `json:"line"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Rotate float64 `json:"rotate"` // degrees
	Color  string  `json:"color"`
	Z      int     `json:"z"`
}

// NoteTint returns the approved fill for an agent note (or the empty card).
func NoteTint(agent string) string {
	switch normalizeNoteAgent(agent) {
	case "codex":
		return NoteTintCodex
	case "claude":
		return NoteTintClaude
	case "cursor":
		return NoteTintCursor
	default:
		return NoteEmptyTint
	}
}

// NoteTab returns the accent-tab color for an agent note (or the empty card).
func NoteTab(agent string) string {
	switch normalizeNoteAgent(agent) {
	case "codex":
		return NoteTabCodex
	case "claude":
		return NoteTabClaude
	case "cursor":
		return NoteTabCursor
	default:
		return NoteEmptyTab
	}
}

func normalizeNoteAgent(agent string) string {
	return strings.ToLower(strings.TrimSpace(agent))
}

// LayoutSignedNotes places 1 to 3 notes from the approved mock geometry.
// Tint and tab follow the note's agent; tilt and z-index are fixed per slot.
func LayoutSignedNotes(quotes []AgentQuote) []NoteLayout {
	if len(quotes) == 0 {
		return nil
	}
	if len(quotes) > MaxAskAgents {
		quotes = quotes[:MaxAskAgents]
	}
	slots := noteSlots(len(quotes))
	out := make([]NoteLayout, 0, len(quotes))
	for i, q := range quotes {
		s := slots[i]
		out = append(out, NoteLayout{
			Agent: q.Agent, Line: q.Line,
			X: s.x, Y: s.y, W: s.w, H: s.h,
			Rotate: s.rotate, Color: NoteTint(q.Agent), Z: s.z,
		})
	}
	return out
}

type noteSlot struct {
	x, y, w, h, rotate float64
	z                  int
}

func noteSlots(n int) []noteSlot {
	switch n {
	case 1:
		// Centered Codex-sized card, no tilt.
		return []noteSlot{{220, 540, 640, 768, 0, 2}}
	case 2:
		// Slight offset + narrow overlap. Left card is inset (~104) so its
		// bottom-right signature stays clear of the overlapping card even
		// after the outward tilts expand both AABBs toward the middle.
		const w, h = 470.0, 564.0
		left := 104.0
		overlap := 8.0 // well under NoteOverlapMax; keeps sig clear of right AABB
		right := left + w - overlap
		return []noteSlot{
			{left, 590, w, h, -4, 2},
			{right, 635, w, h, 4, 3},
		}
	}
	// Two up, one below; slight overlap only; headline stays uncovered.
	// Top pair kept just under NoteOverlapMax so rotated AABBs leave each
	// signature clear of the neighboring card.
	return []noteSlot{
		{145, 540, 390, 468, -5, 2},
		{528, 558, 390, 468, 3, 3},
		// Below the top row so top-right signatures clear this card's AABB.
		{345, 1040, 390, 468, -2, 4},
	}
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

// NoteOverlapWidth is the horizontal overlap of two notes' unrotated boxes
// (0 when they do not overlap in x). Used to keep the two-up overlap narrow.
func NoteOverlapWidth(a, b NoteLayout) float64 {
	left := math.Max(a.X, b.X)
	right := math.Min(a.X+a.W, b.X+b.W)
	if right <= left {
		return 0
	}
	return right - left
}
