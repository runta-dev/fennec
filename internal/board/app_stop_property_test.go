package board

import (
	"fmt"
	"math/rand"
	"net/http/httptest"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Whatever mix of Stop and Mark done the Desktop and iOS apps send to a
// running thread, every call succeeds, the thread ends done exactly when a
// Mark done was sent (stopped otherwise), and the stopped run's late reply is
// refused.
func TestPropertyAppStopAndMarkDoneAgree(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox")}
		project, err := store.CreateProject(Project{Name: "App stop"})
		if err != nil {
			t.Fatal(err)
		}
		request, err := store.CreateRequest(project.ID, "person", "Running", "Work")
		if err != nil {
			t.Fatal(err)
		}
		actions := []struct{ method, suffix, body string }{
			{"POST", "/actions", `{"action":"done","author":"person"}`},
			{"PATCH", "", `{"status":"resolved"}`},
			{"POST", "/stop", `{"session":"calm-fox","author":"person"}`},
		}
		done := false
		for step := 0; step < 1+r.Intn(4); step++ {
			action := proptest.Pick(r, actions...)
			response := httptest.NewRecorder()
			store.Handler().ServeHTTP(response, httptest.NewRequest(action.method, fmt.Sprintf("http://board.fennec/v1/projects/%s/requests/%d%s", project.ID, request.Number, action.suffix), strings.NewReader(action.body)))
			if response.Code != 200 {
				t.Fatalf("step %d %s%s: %d %s", step, action.method, action.suffix, response.Code, response.Body.String())
			}
			done = done || action.suffix != "/stop"
		}
		got, err := store.Request(project.ID, request.Number)
		if err != nil {
			t.Fatal(err)
		}
		wantStatus, wantThen := NeedsYou, StopOnly
		if done {
			wantStatus, wantThen = Resolved, StopDone
		}
		if got.Status != wantStatus || got.Stop == nil || got.Stop.Then != wantThen || got.Runs[len(got.Runs)-1].State != "stopped" {
			t.Fatalf("done=%t: status %s, stop %+v, run %s", done, got.Status, got.Stop, got.Runs[len(got.Runs)-1].State)
		}
		if _, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Late reply", Resolved); err == nil {
			t.Fatal("accepted a late reply from the stopped run")
		}
	})
}
