package board

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A running request's clock starts at its latest input (run start or
// follow-up) and moves with neither activity heartbeats nor agent output.
func TestPropertyRunningSinceIgnoresActivityAndOutput(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		store, project, request := runningRequest(t)
		want := request.Runs[0].Started
		at := want
		store.Now = func() time.Time { return at }
		for step := 0; step < 1+r.Intn(8); step++ {
			at = at.Add(time.Duration(1+r.Intn(600)) * time.Second)
			var err error
			switch r.Intn(3) {
			case 0:
				_, err = store.Touch(project.ID, request.Number, request.Session)
			case 1:
				_, err = store.Progress(project.ID, request.Number, request.Session, request.Agent, proptest.Word(r, 12))
			default:
				_, err = store.FollowUp(project.ID, request.Number, "me", proptest.Word(r, 12), nil)
				want = at
			}
			if err != nil {
				t.Fatal(err)
			}
			page, err := store.RequestIndex(project.ID, 0, "", 0)
			if err != nil {
				t.Fatal(err)
			}
			if got := page.Items[0].RunningSince; got == nil || !got.Equal(want) {
				t.Fatalf("step %d: running since %v, want latest input %v", step, got, want)
			}
		}
	})
}
