package terminalstream

import (
	"fmt"
	"math/rand"
	"reflect"
	"testing"

	"fennec/internal/proptest"
	cloudruntime "fennec/internal/runtime"
)

// The display a new agent launch gets is always the colors the user's
// terminal reported last, whether as a viewer's display facts or as OSC
// 10/11/12 replies typed into a session; anything invalid changes nothing.
func TestPropertyLastDisplayFollowsReportedColors(t *testing.T) {
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		var fg, bg, cursor string
		color := func() string { return fmt.Sprintf("#%06x", r.Intn(1<<24)) }
		for step := range 1 + r.Intn(8) {
			if r.Intn(2) == 0 {
				facts := DisplayFacts{Foreground: color(), Background: color(), CellWidth: r.Intn(40), CellHeight: r.Intn(40)}
				if r.Intn(2) == 0 {
					facts.Cursor = color()
				}
				valid := r.Intn(4) > 0
				if !valid {
					facts.Background = proptest.Pick(r, "", "white", "#fff", "#gggggg")
				}
				RememberDisplay(home, &facts)
				if valid {
					fg, bg, cursor = facts.Foreground, facts.Background, facts.Cursor
				}
			} else {
				var input []byte
				next := [3]string{fg, bg, cursor}
				for range r.Intn(4) {
					if r.Intn(3) == 0 {
						input = append(input, proptest.Printable(r, 10)...)
						continue
					}
					slot, c := r.Intn(3), color()
					terminator := proptest.Pick(r, "\x07", "\x1b\\")
					input = fmt.Appendf(input, "\x1b]%d;rgb:%s/%s/%s%s", 10+slot, c[1:3], c[3:5], c[5:7], terminator)
					next[slot] = c
				}
				RememberReplies(home, input)
				if next[0] != "" && next[1] != "" {
					fg, bg, cursor = next[0], next[1], next[2]
				}
			}
			var want map[string]any
			if bg != "" {
				want = map[string]any{"fg": fg, "bg": bg}
				if cursor != "" {
					want["cursor"] = cursor
				}
			}
			if got := cloudruntime.LastDisplay(home); !reflect.DeepEqual(got, want) {
				t.Fatalf("step %d: launch display %v, want %v", step, got, want)
			}
		}
	})
}
