package board

import (
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// People never see a thread event for a routine-opened thread, whether or not
// the stored event names its routine, while every person message stays.
func TestPropertyRoutineThreadEventsStayHidden(t *testing.T) {
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		project, err := store.CreateProject(Project{Name: "Fennec"})
		if err != nil {
			t.Fatal(err)
		}
		count := 1 + r.Intn(4)
		routine := map[int]bool{}
		for n := 1; n <= count; n++ {
			if _, err := store.CreateRequest(project.ID, "person", proptest.Word(r, 8), ""); err != nil {
				t.Fatal(err)
			}
			if r.Intn(2) == 0 {
				routine[n] = true
				if err := store.SetRequestTrigger(project.ID, n, "nightly-"+proptest.Word(r, 4)); err != nil {
					t.Fatal(err)
				}
			}
		}
		var channel MainChannel
		people := map[int]bool{}
		for id := 1; id <= 1+r.Intn(16); id++ {
			if r.Intn(3) == 0 {
				channel.Messages = append(channel.Messages, MainMessage{ID: id, Author: "person", Body: proptest.Word(r, 10)})
				people[id] = true
				continue
			}
			n := 1 + r.Intn(count)
			event := MainEvent{Ref: fmt.Sprintf("%s-%d", project.Key, n), Number: n, Status: proptest.Pick(r, Working, NeedsYou, Resolved, Failed)}
			if routine[n] && r.Intn(2) == 0 {
				event.Trigger = "nightly"
			}
			channel.Messages = append(channel.Messages, MainMessage{ID: id, Author: MainEventAuthor, System: true, Event: &event})
		}
		views := map[string]MainChannel{
			"full": store.VisibleMain(project.ID, channel),
			"page": store.VisibleMainPage(project.ID, channel, 0, MainPageMax),
		}
		for name, view := range views {
			shown := map[int]bool{}
			for _, message := range view.Messages {
				shown[message.ID] = true
				if message.Event != nil && routine[message.Event.Number] {
					t.Fatalf("%s view shows routine thread event %d for request %d", name, message.ID, message.Event.Number)
				}
			}
			for id := range people {
				if !shown[id] {
					t.Fatalf("%s view lost person message %d", name, id)
				}
			}
		}
	})
}
