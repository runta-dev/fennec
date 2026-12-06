package desktopactivity

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A session shows as working exactly when its root status is working, or its
// turn ended (done or idle) while one of its background records still works.
func TestPropertyBackgroundRecordKeepsSessionWorking(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		var terminals []Terminal
		want := map[string]bool{}
		for i := range 1 + r.Intn(4) {
			addr := fmt.Sprintf("t%d", i)
			root := proptest.Pick(r, "done", "idle", "working", "blocked")
			records := map[string]map[string]string{}
			background := false
			for j := range r.Intn(3) {
				state := proptest.Pick(r, "working", "done", "idle")
				records[fmt.Sprintf("r%d", j)] = map[string]string{"app": "claude-code", "state": state, "title": "Wait"}
				background = background || state == "working"
			}
			raw, _ := json.Marshal(records)
			term := Terminal{Address: addr, State: "live", Labels: map[string]string{"fennec.session": addr}, Records: raw}
			term.Status.App, term.Status.State = "claude-code", root
			terminals = append(terminals, term)
			want[addr] = root == "working" || (root == "done" || root == "idle") && background
		}
		out := Update(Input{Terminals: terminals})
		for _, term := range terminals {
			got, ok := out.Terminals[term.Address]
			if !ok || (got.State == "working") != want[term.Address] {
				t.Fatalf("root %q records %s: state %q, want working=%v", term.Status.State, term.Records, got.State, want[term.Address])
			}
		}
	})
}
