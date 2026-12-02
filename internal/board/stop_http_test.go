package board

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAppStopsRunningThreads(t *testing.T) {
	for _, action := range []struct{ method, suffix, body, status, note, then string }{
		{"POST", "/actions", `{"action":"done","author":"person"}`, Resolved, "", StopDone},
		{"PATCH", "", `{"status":"resolved"}`, Resolved, "", StopDone},
		{"POST", "/stop", `{"session":"calm-fox","author":"person"}`, NeedsYou, StoppedNote, StopOnly},
	} {
		t.Run(action.method+action.suffix, func(t *testing.T) {
			store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox")}
			project, err := store.CreateProject(Project{Name: "App stop"})
			if err != nil {
				t.Fatal(err)
			}
			request, err := store.CreateRequest(project.ID, "person", "Running", "Work")
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				response := httptest.NewRecorder()
				store.Handler().ServeHTTP(response, httptest.NewRequest(action.method, fmt.Sprintf("http://board.fennec/v1/projects/%s/requests/%d%s", project.ID, request.Number, action.suffix), strings.NewReader(action.body)))
				if response.Code != 200 {
					t.Fatalf("%d: %s", response.Code, response.Body.String())
				}
				got, err := store.Request(project.ID, request.Number)
				if err != nil || got.Status != action.status || got.Failure != action.note || got.Stop == nil || got.Stop.Then != action.then || got.Runs[len(got.Runs)-1].State != "stopped" {
					t.Fatalf("request %+v: %v", got, err)
				}
			}
			if _, err := store.Complete(project.ID, request.Number, request.Session, request.Agent, "Late reply", Resolved); err == nil {
				t.Fatal("accepted late reply")
			}
		})
	}
}

func TestStopSessionFencesOtherRuns(t *testing.T) {
	store := Store{Home: t.TempDir(), RunID: RunIDs("calm-fox")}
	project, _ := store.CreateProject(Project{Name: "Stop"})
	request, _ := store.CreateRequest(project.ID, "person", "Running", "Work")
	if err := store.BindSession(project.ID, request.Number, request.Session, "actual-session"); err != nil {
		t.Fatal(err)
	}
	if scheduled, err := store.StopSession(project.ID, request.Number, request.Session, "person"); err != nil || scheduled {
		t.Fatal(scheduled, err)
	}
	if scheduled, err := store.StopSession(project.ID, request.Number, "actual-session", "person"); err != nil || !scheduled {
		t.Fatal(scheduled, err)
	}
	if _, err := store.Stop(project.ID, request.Number, "person", StopDone); err != nil {
		t.Fatal(err)
	}
	if scheduled, err := store.StopSession(project.ID, request.Number, "actual-session", "person"); err != nil || !scheduled {
		t.Fatal(scheduled, err)
	}
	got, _ := store.Request(project.ID, request.Number)
	if got.Status != Resolved || got.Failure != "" {
		t.Fatal(got)
	}
}
