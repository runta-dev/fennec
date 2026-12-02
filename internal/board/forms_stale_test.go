package board

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStaleFormReadInvalidatesStampAndIncrementalPage(t *testing.T) {
	store, project, request, message := waitingFormQuestion(t)
	before, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	question := *request.Question
	question.ID = "replacement"
	if _, err := store.SetQuestion(project.ID, request.Number, request.Session, question); err != nil {
		t.Fatal(err)
	}
	after, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if before.Stamp() == after.Stamp() {
		t.Fatal("closing a form did not wake channel pollers")
	}
	page := after.After(message.ID)
	if len(page.Messages) != 1 || page.Messages[0].ID != message.ID || page.Messages[0].Form.State != "closed" {
		t.Fatalf("incremental page lost stale form: %+v", page.Messages)
	}
	again, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.Stamp() != after.Stamp() {
		t.Fatal("repeated reads changed a settled channel")
	}
}

func TestStaleFormHTTPReturnsClosedWithoutAnsweringReplacement(t *testing.T) {
	store, project, request, message := waitingFormQuestion(t)
	question := *request.Question
	question.ID = "replacement"
	if _, err := store.SetQuestion(project.ID, request.Number, request.Session, question); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	store.registerFormRoutes(mux)
	for range 2 {
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, httptest.NewRequest("POST", fmt.Sprintf("/v1/projects/%s/main/forms/%d", project.ID, message.ID), strings.NewReader(`{"author":"person","values":{"region":{"picks":["sg"]}}}`)))
		if response.Code != http.StatusOK {
			t.Fatalf("status %d: %s", response.Code, response.Body)
		}
		var result MainMessage
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Form == nil || result.Form.State != "closed" || result.Form.Response != nil {
			t.Fatalf("unexpected response: %+v", result.Form)
		}
	}
	after, err := store.Request(project.ID, request.Number)
	if err != nil {
		t.Fatal(err)
	}
	if after.Answer != nil || after.Question.ID != "replacement" || len(after.Messages) != len(request.Messages) {
		t.Fatal("stale form changed the replacement question")
	}
}
