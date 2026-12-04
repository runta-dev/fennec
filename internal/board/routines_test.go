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

func TestRoutineSummaryKeepsScriptsInDetailAndLegacyList(t *testing.T) {
	store, project := watcherProject(t)
	declaration := ciFix()
	if _, err := store.ProposeWatcher(project.ID, ProposeCreate, declaration, "Monitor CI", 0); err != nil {
		t.Fatal(err)
	}
	if err := store.SetIngestionStatus(project.ID, ingestion.Status{
		Name: declaration.Name, Title: declaration.Title, Project: project.ID, Health: ingestion.OK, Since: time.Now().UTC(),
		Logs: []string{"detail log"}, Output: "detail output",
	}); err != nil {
		t.Fatal(err)
	}
	read := func(path string, target any) []byte {
		t.Helper()
		response := httptest.NewRecorder()
		store.Handler().ServeHTTP(response, httptest.NewRequest("GET", "http://board.fennec/v1/projects/"+project.ID+path, nil))
		if response.Code != 200 {
			t.Fatalf("%s: %d %s", path, response.Code, response.Body)
		}
		if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
			t.Fatal(err)
		}
		return response.Body.Bytes()
	}
	var legacy, summary IngestionList
	read("/ingestions?include_retired=1", &legacy)
	raw := read("/ingestions?include_retired=1&view=summary", &summary)
	if strings.Contains(string(raw), `"script"`) || strings.Contains(string(raw), "detail log") || strings.Contains(string(raw), "detail output") {
		t.Fatalf("detail payload leaked into summary: %s", raw)
	}
	if legacy.Faces[declaration.Name].Script != declaration.Watch.Run {
		t.Fatal("legacy clients lost the script")
	}
	face := summary.Faces[declaration.Name]
	if face.What != declaration.What {
		t.Fatalf("summary lost row metadata: %+v", summary)
	}
	var detail IngestionDetail
	read("/ingestions/"+declaration.Name, &detail)
	if detail.Face == nil || detail.Face.Script != declaration.Watch.Run || detail.Status.Output != "detail output" || len(detail.Status.Logs) != 1 {
		t.Fatalf("detail lost implementation: %+v", detail)
	}
	if err := store.StopWatcher(project.ID, declaration.Name, "person"); err != nil {
		t.Fatal(err)
	}
	read("/ingestions?include_retired=1&view=summary", &summary)
	read("/ingestions/"+declaration.Name, &detail)
	if summary.Faces[declaration.Name].State != WatcherRetired || detail.Face == nil || detail.Face.Script != declaration.Watch.Run {
		t.Fatal("retired monitor lost its summary or implementation")
	}
}
