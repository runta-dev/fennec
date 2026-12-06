package actions_test

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"testing/quick"

	"fennec/cua/internal/actions"
	"fennec/cua/internal/actions/fakedesk"
	"fennec/cua/internal/protocol"
)

// A press refused because another process's window covers the element names
// that window and sends no click; any other outcome is never reported as covered.
func TestPropertyCoveredPressNamesTheCoveringWindow(t *testing.T) {
	check := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		name := func() string {
			b := make([]byte, 6+r.Intn(6))
			for i := range b {
				b[i] = byte('a' + r.Intn(26))
			}
			return string(b)
		}
		d := scene()
		cover := r.Intn(3) // 0: none, 1: another process, 2: the element's own process
		app, title := name(), ""
		if r.Intn(2) == 0 {
			title = name() + " " + name()
		}
		switch cover {
		case 1:
			d.Win("cg:30", app, title, 300+r.Intn(100), [4]int{150, 150, 300, 150}, false)
		case 2:
			app = "TextEdit"
			d.Win("cg:30", app, title, 100, [4]int{150, 150, 300, 150}, false)
		}
		if cover != 0 {
			d.Hits[[2]int{200, 210}] = fakedesk.Hit{Node: "name", Win: "cg:10", Covered: "cg:30"}
		}
		code := []int{0, actions.AXActionUnsupported, actions.AXCannotComplete, -25200 - r.Intn(4)}[r.Intn(4)]
		if code != 0 {
			d.PerformErr["name:AXPress"] = &actions.AXError{Code: code, Op: "AXPress"}
		}
		res := newRig(t, d, "").step(protocol.Step{Press: tgt(`textbox "Name"`)})
		covered := res.Error != nil && res.Error.Code == protocol.ErrCovered
		want := cover == 1 && code != 0 && code != actions.AXCannotComplete
		scenario := fmt.Sprintf("cover %d by %q %q, press error %d", cover, app, title, code)
		if covered != want {
			t.Logf("%s: result %+v error %+v", scenario, res, res.Error)
			return false
		}
		if covered && (res.Status != protocol.StatusRefused || !strings.Contains(res.Error.Message, app) || !strings.Contains(res.Error.Message, title) || len(calls(d, "click")) != 0) {
			t.Logf("%s: %+v %+v\n%s", scenario, res, res.Error, d)
			return false
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 200, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}
