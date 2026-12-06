package plan

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"sync"
	"testing"
	"testing/quick"
	"time"

	"fennec/cua/internal/actions/fakedesk"
	"fennec/cua/internal/policy"
	"fennec/cua/internal/protocol"
)

// A popup whose options show some time after its press, well within the
// option wait, still has the asked option picked by its own press.
func TestPropertyPopupOptionsShowingLateArePicked(t *testing.T) {
	names := []string{"Small", "Medium", "Large", "Huge", "Tiny", "Wide"}
	check := func(seed int64) bool {
		r := rand.New(rand.NewSource(seed))
		perm := r.Perm(len(names))
		options := make([]string, 2+r.Intn(len(names)-2))
		for i := range options {
			options[i] = names[perm[i]]
		}
		current := options[0]
		want := options[1+r.Intn(len(options)-1)]
		delay := time.Duration(r.Intn(3)) * 20 * time.Millisecond

		rg := newRig(t, policy.Config{}).notes()
		rg.d.Add("cg:1", "size", "combobox", "Size", fakedesk.Box(10, 70, 100, 20), "cg:1")
		rg.d.Node("size").Value = &current
		var mu sync.Mutex
		var pressed time.Time
		shown := false
		rg.d.AfterList = func(d *fakedesk.Desk, _ int) {
			mu.Lock()
			defer mu.Unlock()
			if shown || pressed.IsZero() || time.Since(pressed) < delay {
				return
			}
			shown = true
			d.Add("cg:1", "list", "list", "", nil, "size")
			for i, name := range options {
				d.Add("cg:1", fmt.Sprintf("o%d", i), "option", name, fakedesk.Box(10, 90+20*i, 100, 20), "list")
			}
		}
		rg.d.onPerform = func(id, _ string) {
			if id == "size" {
				mu.Lock()
				pressed = time.Now()
				mu.Unlock()
				return
			}
			for i, name := range options {
				if id == fmt.Sprintf("o%d", i) {
					v := name
					rg.d.Node("size").Value = &v
				}
			}
		}
		value, _ := json.Marshal(want)
		res := rg.run(protocol.Step{Set: sel(`combobox "Size"`), Value: raw(string(value))})
		if !res.OK || *rg.d.Node("size").Value != want {
			t.Logf("options %v after %v, want %q: %+v; steps %s", options, delay, want, res.Error, jsonOf(res.Steps))
			return false
		}
		return true
	}
	if err := quick.Check(check, &quick.Config{MaxCount: 6, Rand: rand.New(rand.NewSource(1))}); err != nil {
		t.Fatal(err)
	}
}
