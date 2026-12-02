package board

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"fennec/internal/ingestion"
)

func TestRoutineStopKeepsHistoryAccessible(t *testing.T) {
	store, project := watcherProject(t)
	declaration := ciFix()
	if _, err := store.ProposeWatcher(project.ID, ProposeCreate, declaration, "Keep CI healthy", 0); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := store.SetIngestionStatus(project.ID, ingestion.Status{Name: declaration.Name, Title: declaration.Title, Project: project.ID, Since: now, Health: ingestion.OK, Last: &ingestion.Heartbeat{At: now, OK: true}}); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		store.Handler().ServeHTTP(response, httptest.NewRequest(method, "http://board.fennec/v1/projects/"+project.ID+path, strings.NewReader(body)))
		if response.Code != 200 {
			t.Fatalf("%s %s: %d %s", method, path, response.Code, response.Body)
		}
		return response
	}
	request("POST", "/ingestions/"+declaration.Name+"/stop", `{"author":"person"}`)
	var list IngestionList
	if err := json.Unmarshal(request("GET", "/ingestions?include_retired=1", "").Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Ingestions) != 1 || list.Faces[declaration.Name].State != WatcherRetired {
		t.Fatalf("stopped routine missing: %+v", list)
	}
	if list.Faces[declaration.Name].What != declaration.What {
		t.Fatal("purpose changed")
	}
	var detail IngestionDetail
	if err := json.Unmarshal(request("GET", "/ingestions/"+declaration.Name, "").Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Status.Last == nil || !detail.Status.Last.At.Equal(now) {
		t.Fatalf("lost run history: %+v", detail.Status)
	}
	var legacy IngestionList
	if err := json.Unmarshal(request("GET", "/ingestions", "").Body.Bytes(), &legacy); err != nil {
		t.Fatal(err)
	}
	if len(legacy.Ingestions) != 0 {
		t.Fatal("legacy active list changed")
	}
}

func TestRoutineConnectionStatusExposedInFaces(t *testing.T) {
	store, project := watcherProject(t)
	declaration := ciFix()
	declaration.Name = "discord-server-monitor"
	declaration.Title = "Discord"
	declaration.What = "Server channels and DMs"
	declaration.Connection = "reauth"
	declaration.ConnectionNote = "Awaiting QR login"
	if _, err := store.ProposeWatcher(project.ID, ProposeCreate, declaration, "Monitor Discord", 0); err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()
	store.Handler().ServeHTTP(res, httptest.NewRequest("GET", "http://board.fennec/v1/projects/"+project.ID+"/ingestions?include_retired=1", nil))
	if res.Code != 200 {
		t.Fatalf("GET /ingestions: %d %s", res.Code, res.Body)
	}
	var list IngestionList
	if err := json.Unmarshal(res.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	face := list.Faces[declaration.Name]
	if face.Connection != "reauth" || face.ConnectionNote != "Awaiting QR login" {
		t.Fatalf("expected connection status in face, got %+v", face)
	}
}
