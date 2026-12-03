package wrapped

import (
	"math"
	"strings"
)

// Greeting-card note style: tints, tabs, geometry, and fit live here so the
// card is restyled in one place. CSS under .cn in render/assets/style.css
// mirrors the visual tokens; layout numbers are applied as inline styles
// from LayoutSignedNotes. A measured-fit step in the page then trims the
// handwriting to the real glyph box so nothing is clipped.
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
	NoteTabH3      = 10
	NoteTabW3      = 72
	NoteOverlapMax = 16.0
	NoteSigInset   = 40.0
	NoteMargin     = 48.0 // canvas breathing room after rotation
	NoteSigGap     = 12.0 // icon-to-name gap
	NoteSigRow     = 56.0 // reserved signature row height inside the card
	NoteLineHeight = 1.2
	// Handwritten glyph width ≈ this fraction of the font size (bundled Caveat).
	NoteGlyphFactor = 0.58

	// Caps are larger than the old system-font stack: Caveat reads small per CSS px.
	NoteFontMax1 = 64
	NoteFontMin1 = 30
	NoteFontMax2 = 48
	NoteFontMin2 = 24
	NoteFontMax3 = 38
	NoteFontMin3 = 20

	// Padding mirrors style.css (.nN .npatch). Top must clear tab + 12px.
	NotePadTop1, NotePadX1, NotePadBot1 = 36.0, 48.0, 24.0
	NotePadTop2, NotePadX2, NotePadBot2 = 32.0, 44.0, 20.0
	NotePadTop3, NotePadX3, NotePadBot3 = 28.0, 36.0, 18.0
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
	FontPx int     `json:"font_px"` // fitted handwriting size for this card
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

// NoteFontRange is the start (max) and floor (min) handwriting size for a
// greeting card with n notes.
func NoteFontRange(n int) (max, min int) {
	switch {
	case n <= 1:
		return NoteFontMax1, NoteFontMin1
	case n == 2:
		return NoteFontMax2, NoteFontMin2
	default:
		return NoteFontMax3, NoteFontMin3
	}
}

func notePadding(n int) (top, x, bot float64) {
	switch {
	case n <= 1:
		return NotePadTop1, NotePadX1, NotePadBot1
	case n == 2:
		return NotePadTop2, NotePadX2, NotePadBot2
	default:
		return NotePadTop3, NotePadX3, NotePadBot3
	}
}

// FitNoteFontPx picks a handwriting size so runes of text fit the note's
// text area at the given card count. Line count comes from inner width /
// glyph width; the size never drops below the per-count minimum.
func FitNoteFontPx(noteCount int, cardW, cardH float64, runes int) int {
	max, min := NoteFontRange(noteCount)
	if runes <= 0 {
		runes = MaxAgentQuoteRunes
	}
	top, padX, bot := notePadding(noteCount)
	innerW := cardW - 2*padX
	if innerW < 40 {
		innerW = 40
	}
	textH := cardH - top - bot - NoteSigRow
	if textH < float64(min)*NoteLineHeight {
		textH = float64(min) * NoteLineHeight
	}
	for fs := max; fs >= min; fs-- {
		gw := float64(fs) * NoteGlyphFactor
		cpl := math.Floor(innerW / gw)
		if cpl < 1 {
			cpl = 1
		}
		lines := math.Ceil(float64(runes) / cpl)
		if lines*float64(fs)*NoteLineHeight <= textH+0.5 {
			return fs
		}
	}
	return min
}

// LayoutSignedNotes places 1 to 3 notes from the approved mock geometry.
// Tint and tab follow the note's agent; tilt, z-index, and fitted font size
// are fixed per slot / count.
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
		runes := len([]rune(strings.TrimSpace(q.Line)))
		if runes == 0 {
			runes = MaxAgentQuoteRunes
		}
		out = append(out, NoteLayout{
			Agent: q.Agent, Line: q.Line,
			X: s.x, Y: s.y, W: s.w, H: s.h,
			Rotate: s.rotate, Color: NoteTint(q.Agent), Z: s.z,
			FontPx: FitNoteFontPx(len(quotes), s.w, s.h, runes),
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
		// Centered, no tilt.
		return []noteSlot{{220, 520, 640, 820, 0, 2}}
	case 2:
		// Breathing room (>= NoteMargin) from each canvas edge after rotation.
		// Right card (often Codex) sits inward; a small gap keeps signatures
		// clear of the neighboring rotated AABB.
		const h, rot, gap = 600.0, 4.0, 28.0
		rotPad := noteRotPad(440, h, rot)
		left := NoteMargin + rotPad
		maxRight := NoteCardW - NoteMargin - rotPad
		w := math.Floor((maxRight - left - gap) / 2)
		if w > 440 {
			w = 440
		}
		right := left + w + gap
		return []noteSlot{
			{left, 560, w, h, -rot, 2},
			{right, 600, w, h, rot, 3},
		}
	}
	// Two up, one below; tall enough for a fitted 120-char note.
	const w, h = 380.0, 520.0
	return []noteSlot{
		{140, 520, w, h, -5, 2},
		{560, 540, w, h, 3, 3},
		{350, 1060, w, h, -2, 4},
	}
}

// noteRotPad is how far a rotated note's AABB grows past its unrotated box
// on each side (enough slack for NoteMargin checks).
func noteRotPad(w, h, deg float64) float64 {
	rad := deg * math.Pi / 180
	return 0.5*(w*math.Abs(math.Sin(rad))+h*(1-math.Abs(math.Cos(rad)))) + 8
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
