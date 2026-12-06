package board

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A progress update adds a message exactly when its idempotency key is new
// to the run (an empty key is always new), however often its words repeat.
func TestPropertyProgressDedupesByKeyNotText(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store, project, request := runningRequest(t)
		bodies := []string{"Waiting on CI", "Still waiting on CI", proptest.Word(r, 10) + " " + proptest.Multibyte(r)}
		keys := []string{"", "k1", "k2", "k3", proptest.Word(r, 12)}
		seen := map[string]bool{}
		start, err := store.Request(project.ID, request.Number)
		if err != nil {
			t.Fatal(err)
		}
		want := len(start.Messages)
		for i := 0; i < 2+r.Intn(10); i++ {
			body, key := proptest.Pick(r, bodies...), proptest.Pick(r, keys...)
			got, err := store.ProgressWithKey(project.ID, request.Number, "calm-fox", "claude", body, key)
			if err != nil {
				t.Fatal(err)
			}
			if key == "" || !seen[key] {
				want++
			}
			seen[key] = key != ""
			if len(got.Messages) != want {
				t.Fatalf("step %d (body %q, key %q): %d messages, want %d", i, body, key, len(got.Messages), want)
			}
		}
	})
}
