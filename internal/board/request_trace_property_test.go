package board

import (
	"math/rand"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Every stored request and channel message in a project carries a trace with
// its own message ID and the project's one telemetry ID.
func TestPropertyRequestTracesShareProjectTelemetryID(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		store := testStore(t)
		project, err := store.CreateProject(Project{Name: "Trace"})
		if err != nil {
			t.Fatal(err)
		}
		projectIDs := map[string]bool{}
		messageIDs := map[string]bool{}
		note := func(what, projectID, messageID string) {
			if projectID == "" || messageID == "" || messageIDs[messageID] {
				t.Fatalf("%s has trace project=%q message=%q (seen %v)", what, projectID, messageID, messageIDs)
			}
			projectIDs[projectID], messageIDs[messageID] = true, true
		}
		var numbers []int
		for range 1 + r.Intn(4) {
			text := strings.TrimSpace(proptest.Printable(r, 30))
			if text == "" {
				text = "Work"
			}
			if r.Intn(3) == 0 {
				message, err := store.PostMain(project.ID, "me", text, false)
				if err != nil {
					t.Fatal(err)
				}
				note("channel message", message.Trace.ProjectID, message.Trace.MessageID)
				continue
			}
			// A request body must not be blank (validateRequestText).
			body := proptest.Printable(r, 40)
			if strings.TrimSpace(body) == "" {
				body = "Details"
			}
			request, err := store.CreateRequest(project.ID, "me", text, body)
			if err != nil {
				t.Fatal(err)
			}
			numbers = append(numbers, request.Number)
		}
		for _, n := range numbers {
			stored, err := store.Request(project.ID, n)
			if err != nil {
				t.Fatal(err)
			}
			note("request", stored.Trace.ProjectID, stored.Trace.MessageID)
		}
		if len(projectIDs) > 1 {
			t.Fatalf("project has several telemetry IDs: %v", projectIDs)
		}
	})
}
