package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestProgressKeepsVerificationWaitRunningAndResumable(t *testing.T) {
	store, project, request := runningRequest(t)
	args := []string{"progress", project.ID, strconv.Itoa(request.Number), "claude", "calm-fox"}
	body := "Code is pushed. Waiting for a macOS build slot; the native build completion will resume verification."
	var out bytes.Buffer
	if err := AgentCommand(store.Home, args, strings.NewReader(body), &out); err != nil {
		t.Fatal(err)
	}
	var got Request
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	lastRun := got.Runs[len(got.Runs)-1]
	if got.Status != Working || got.Failure != "" || lastRun.State != "running" || lastRun.Finished != nil {
		t.Fatalf("progress ended the run: %+v", got)
	}
	latest := got.Messages[len(got.Messages)-1]
	if latest.Body != body || latest.RunID != "calm-fox" || latest.Agent != "claude" {
		t.Fatalf("progress message: %+v", latest)
	}
	list, err := store.Requests(project.ID)
	if err != nil || len(list) != 1 || list[0].Latest == nil || list[0].Latest.Body != body || list[0].Status != Working {
		t.Fatalf("list lost the running progress: %+v, %v", list, err)
	}

	out.Reset()
	if err := AgentCommand(store.Home, args, strings.NewReader(body), &out); err != nil {
		t.Fatal(err)
	}
	got, _ = store.Request(project.ID, request.Number)
	if len(got.Messages) != 2 {
		t.Fatalf("retried progress duplicated its message: %+v", got.Messages)
	}
	got, err = store.Complete(project.ID, request.Number, "calm-fox", "claude", "Verification passed.", Resolved)
	if err != nil || got.Status != Review {
		t.Fatalf("progress prevented completion: %+v, %v", got, err)
	}
}

func TestProgressFencesStaleAndFinishedRuns(t *testing.T) {
	store, project, request := runningRequest(t)
	if _, err := store.Progress(project.ID, request.Number, "other-run", "claude", "Waiting"); !errors.Is(err, ErrConflict) {
		t.Fatal("a stale run reported progress", err)
	}
	if _, err := store.Complete(project.ID, request.Number, "calm-fox", "claude", "A decision is required", NeedsYou); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Progress(project.ID, request.Number, "calm-fox", "claude", "Waiting"); !errors.Is(err, ErrConflict) {
		t.Fatal("a finished run reported progress", err)
	}
}

func TestProgressHTTPKeepsWorkingAndFailureStillFails(t *testing.T) {
	store, project, request := runningRequest(t)
	path := fmt.Sprintf("http://board.fennec/v1/projects/%s/requests/%d", project.ID, request.Number)
	for range 2 {
		response := httptest.NewRecorder()
		body := `{"session":"calm-fox","agent":"claude","body":"Waiting for CI capacity; a scheduled wakeup will retry."}`
		store.Handler().ServeHTTP(response, httptest.NewRequest("POST", path+"/progress", strings.NewReader(body)))
		if response.Code != 200 {
			t.Fatalf("%d: %s", response.Code, response.Body.String())
		}
	}
	got, _ := store.Request(project.ID, request.Number)
	if got.Status != Working || len(got.Messages) != 2 || got.Runs[len(got.Runs)-1].Finished != nil {
		t.Fatalf("HTTP progress changed the run: %+v", got)
	}
	response := httptest.NewRecorder()
	body := `{"session":"calm-fox","agent":"claude","body":"The requested change is impossible after recovery.","outcome":"failed"}`
	store.Handler().ServeHTTP(response, httptest.NewRequest("POST", path+"/complete", strings.NewReader(body)))
	if response.Code != 200 {
		t.Fatalf("%d: %s", response.Code, response.Body.String())
	}
	got, _ = store.Request(project.ID, request.Number)
	if got.Status != Failed || got.Runs[len(got.Runs)-1].Finished == nil {
		t.Fatalf("a real failure no longer fails: %+v", got)
	}
}
