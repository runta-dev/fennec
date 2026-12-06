package board

import (
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// The channel hides a thread event exactly when a newer event for the same
// thread follows it with only other thread events in between; every other
// row stays, in order.
func TestPropertyThreadEventRunsShowEachThreadOnce(t *testing.T) {
	store := testStore(t)
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		var channel MainChannel
		for id := 1; id <= r.Intn(16); id++ {
			message := MainMessage{ID: id, Author: "person", Body: proptest.Word(r, 8)}
			if r.Intn(4) != 0 {
				n := 1 + r.Intn(3)
				message = MainMessage{ID: id, Author: MainEventAuthor, System: true, Event: &MainEvent{Ref: fmt.Sprintf("FEN-%d", n), Number: n, Status: proptest.Pick(r, Failed, Working, Review, Resolved, NeedsYou)}}
			}
			channel.Messages = append(channel.Messages, message)
		}
		var want []int
		for i, m := range channel.Messages {
			superseded := false
			for j := i + 1; m.Event != nil && j < len(channel.Messages) && channel.Messages[j].Event != nil; j++ {
				superseded = superseded || channel.Messages[j].Event.Number == m.Event.Number
			}
			if !superseded {
				want = append(want, m.ID)
			}
		}
		for name, view := range map[string]MainChannel{
			"full": store.VisibleMain("p1", channel),
			"page": store.VisibleMainPage("p1", channel, 0, MainPageMax),
		} {
			var got []int
			for _, m := range view.Messages {
				got = append(got, m.ID)
			}
			if !slices.Equal(got, want) {
				t.Fatalf("%s view shows %v, want %v", name, got, want)
			}
		}
	})
}
