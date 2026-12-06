package predict

import (
	"math/rand"
	"slices"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// CJK text wraps between characters like OpenCode, Grok and Codex draw it:
// Grok rows fill up before a CJK character moves to the next row, and Codex
// never starts a row with closing or ends one with opening punctuation.
func TestPropertyCJKWrapsBetweenCharactersButKeepsPunctuation(t *testing.T) {
	han := []string{"中", "文", "检", "字", "日", "本", "語"}
	closing := []string{"，", "。", "、", "：", "；", "！", "？", "）", "」", "』", "】", "》"}
	opening := []string{"（", "「", "『", "【", "《"}
	text := func(elems []Elem) string { return State{Elems: elems}.Text() }
	draft := func(r *rand.Rand, punctuation bool) []Elem {
		var b strings.Builder
		for i := 1 + r.Intn(30); i > 0; i-- {
			switch r.Intn(5) {
			case 0:
				b.WriteString(proptest.Word(r, 7))
			case 1:
				b.WriteString(" ")
			default:
				if punctuation && r.Intn(4) == 0 {
					b.WriteString(proptest.Pick(r, opening...))
				}
				b.WriteString(proptest.Pick(r, han...))
				if punctuation && r.Intn(3) == 0 {
					b.WriteString(proptest.Pick(r, closing...))
				}
			}
		}
		return TextElems(b.String())
	}
	// Rows partition the draft and fit the width, except for trailing spaces,
	// which may hang past it.
	checkRows := func(name string, elems []Elem, rows []VisualRow, w int) {
		at := 0
		for _, row := range rows {
			drawn := row.Width
			for i := row.End - 1; i >= row.Start && elems[i].S == " "; i-- {
				drawn--
			}
			if row.Start != at || row.End < row.Start || drawn > w {
				t.Fatalf("%s(%q, %d) rows %+v are not a partition within the width", name, text(elems), w, rows)
			}
			at = row.End
		}
		if at != len(elems) {
			t.Fatalf("%s(%q, %d) rows %+v end at %d of %d", name, text(elems), w, rows, at, len(elems))
		}
	}
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		w := 6 + r.Intn(25)
		elems := draft(r, false)
		rows := grokWrap(elems, w)
		checkRows("grokWrap", elems, rows, w)
		for i := 1; i < len(rows); i++ {
			prev, next := rows[i-1], rows[i]
			if next.Hidden == 0 && next.Start < len(elems) && slices.Contains(han, elems[next.Start].S) && prev.Width+2 <= w {
				t.Fatalf("grokWrap(%q, %d): row %d (width %d) ends early before %q", text(elems), w, i-1, prev.Width, elems[next.Start].S)
			}
		}
		elems = draft(r, true)
		rows = WrapCodex(elems, w)
		checkRows("WrapCodex", elems, rows, w)
		for i := 1; i < len(rows); i++ {
			prev, next := rows[i-1], rows[i]
			if prev.End == 0 || next.Start >= len(elems) || elems[prev.End-1].S == "\n" {
				continue
			}
			if slices.Contains(closing, elems[next.Start].S) || slices.Contains(opening, elems[prev.End-1].S) {
				t.Fatalf("WrapCodex(%q, %d) breaks %q | %q", text(elems), w, text(elems[prev.Start:prev.End]), text(elems[next.Start:next.End]))
			}
		}
	})
}
