package actions_test

import (
	"math/rand"
	"testing"
	"testing/quick"

	"fennec/cua/internal/protocol"
	"fennec/cua/internal/view"
)

// Foreground input for a window goes through without raising it exactly when
// that window or its own sheet is in front; any other front window, including
// another app's window claiming the same owner, refuses it with nothing sent.
func TestPropertySheetInFrontTakesOnlyItsWindowInput(t *testing.T) {
	kinds := []string{"target", "sheet", "same-app", "other-app", "other-app-claiming", "none"}
	check := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		kind := kinds[r.Intn(len(kinds))]
		d := scene()
		d.NoRaise = true
		d.Window("cg:10").Active = kind == "target"
		front := view.RawWindow{Key: "ax:100:1", Handle: "ax:100:1", App: "TextEdit", PID: 100, Role: "sheet", OwnerKey: "cg:10", Active: true, Bounds: &[4]int{100, 100, 400, 300}}
		switch kind {
		case "same-app":
			front.Role, front.OwnerKey, front.Title = "window", "", "Untitled"
		case "other-app":
			front.App, front.PID, front.OwnerKey, front.Role = "Finder", 200, "", "window"
		case "other-app-claiming":
			front.App, front.PID = "Finder", 200
		}
		if kind != "target" && kind != "none" {
			at := r.Intn(len(d.Wins) + 1)
			d.Wins = append(d.Wins[:at], append([]view.RawWindow{front}, d.Wins[at:]...)...)
		}
		res := newRig(t, d, protocol.InputForeground).step(protocol.Step{Key: "escape", Window: "Notes"})
		accepted := kind == "target" || kind == "sheet"
		if accepted {
			if res.Status == protocol.StatusRefused || len(d.Raised) != 0 || len(d.Calls) != 1 || d.Calls[0].Tool != "press_key" {
				t.Logf("%s in front: %+v %+v\n%s", kind, res, res.Error, d)
				return false
			}
			return true
		}
		if res.Error == nil || res.Error.Code != protocol.ErrFocusMismatch || len(d.Calls) != 0 {
			t.Logf("%s in front: %+v %+v\n%s", kind, res, res.Error, d)
			return false
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 120, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}
