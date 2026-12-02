package owner

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOwnerFormToolHTTPResponseWakesAsStructuredReply(t *testing.T) {
	store, project := setup(t)
	tools := Tools{Store: store, Author: "person", Project: project.ID}
	_, err := tools.Call("form", json.RawMessage(`{"question":"Which region?","form":{"kind":"form","fields":[{"id":"region","label":"Region","kind":"single","required":true,"options":[{"id":"sg","label":"Singapore"},{"id":"jp","label":"Tokyo"}]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/v1/projects/"+project.ID+"/main/forms/1", strings.NewReader(`{"author":"person","values":{"region":{"picks":["jp"]}}}`))
	request.Host = "board.fennec"
	response := httptest.NewRecorder()
	store.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("submit status %d: %s", response.Code, response.Body.String())
	}
	channel, err := store.Main(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	pending := channel.MainPending()
	if len(pending) != 1 || pending[0].Wake == nil || pending[0].Wake.Kind != "form-response" || !strings.Contains(pending[0].Body, `"region":{"picks":["jp"]}`) {
		t.Fatalf("pending response: %+v", pending)
	}
	if channel.Messages[0].Form.State != "submitted" {
		t.Fatal("controls did not settle")
	}
	if len(channel.Visible().Messages) != 1 {
		t.Fatal("internal response appeared in channel history")
	}
}
