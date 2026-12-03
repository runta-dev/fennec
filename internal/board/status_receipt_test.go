package board

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"fennec/internal/boardwire"
)

func TestStatusMutationReceipt(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Finished")
	request, err := store.Reply(project.ID, request.Number, "person", "", strings.Repeat("Long conversation. ", 1000))
	if err != nil {
		t.Fatal(err)
	}
	base := "/v1/projects/" + project.ID + "/requests/1"
	for _, step := range []struct{ method, path, body, status string }{
		{"POST", base + "/actions?receipt=1", `{"action":"done","author":"person"}`, Resolved},
		{"PATCH", base + "?receipt=1", `{"status":"you"}`, NeedsYou},
	} {
		response := httptest.NewRecorder()
		input := httptest.NewRequest(step.method, step.path, strings.NewReader(step.body))
		input.Host = "board.fennec"
		store.Handler().ServeHTTP(response, input)
		if response.Code != 200 {
			t.Fatalf("%s: %d %s", step.path, response.Code, response.Body.String())
		}
		var receipt Request
		if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil {
			t.Fatal(err)
		}
		if receipt.Number != request.Number || receipt.Status != step.status || len(receipt.Messages) != 0 || response.Body.Len() > 2048 {
			t.Fatalf("unexpected receipt: %s", response.Body.String())
		}
		stored, err := store.Request(project.ID, request.Number)
		if err != nil || len(stored.Messages) != len(request.Messages) || stored.Status != receipt.Status || !stored.Updated.Equal(receipt.Updated) {
			t.Fatalf("receipt did not reflect persisted mutation: %v", err)
		}
	}
}

func TestBoardCallNegotiatesCompressedReadWithoutChangingJSONClients(t *testing.T) {
	store := testStore(t)
	project, _ := needsYouRequest(t, store, strings.Repeat("Preserve the whole conversation. ", 100))
	path := "/v1/projects/" + project.ID + "/requests/1?view=mobile"
	var plain, encoded bytes.Buffer
	if err := Call(store.Home, "GET", path, nil, &plain); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FENNEC_BOARD_WIRE", "br1")
	if err := Call(store.Home, "GET", path, nil, &encoded); err != nil {
		t.Fatal(err)
	}
	decoded, err := boardwire.Decode(encoded.Bytes())
	if err != nil || !bytes.Equal(decoded, plain.Bytes()) || encoded.Len() >= plain.Len() {
		t.Fatal("wire encoding changed the JSON payload", err)
	}
	encoded.Reset()
	if err := Call(store.Home, "POST", "/v1/projects/"+project.ID+"/requests/1/actions?receipt=1", strings.NewReader(`{"action":"done","author":"person"}`), &encoded); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(encoded.Bytes()) {
		t.Fatal("a mutation receipt was unexpectedly encoded")
	}
}

func TestMobileReadsPreserveHistoryWithoutDispatchInputs(t *testing.T) {
	store := testStore(t)
	project, request := needsYouRequest(t, store, "Read the conversation")
	request.Runs = []Run{{ID: "run", Session: "session", Agent: "codex", State: "done", InputAfter: 3, InputUIDs: []string{"private-dispatch-input"}}}
	if err := store.commit(store.requestPath(project.ID, request.Number), request); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "/1"} {
		for _, query := range []string{"?view=mobile", ""} {
			input := httptest.NewRequest("GET", "/v1/projects/"+project.ID+"/requests"+suffix+query, nil)
			input.Host = "board.fennec"
			response := httptest.NewRecorder()
			store.Handler().ServeHTTP(response, input)
			if response.Code != 200 {
				t.Fatal(response.Code, response.Body.String())
			}
			if strings.Contains(response.Body.String(), "input_uids") != (query == "") {
				t.Fatalf("incorrect projection: %s", response.Body.String())
			}
			if suffix != "" {
				var detail Request
				if err := json.Unmarshal(response.Body.Bytes(), &detail); err != nil {
					t.Fatal(err)
				}
				if len(detail.Messages) != len(request.Messages) || detail.Messages[0].Body != request.Messages[0].Body || detail.Runs[len(detail.Runs)-1].Session != "session" {
					t.Fatalf("mobile projection lost displayed content: messages=%d/%d body=%q/%q runs=%+v", len(detail.Messages), len(request.Messages), detail.Messages[0].Body, request.Messages[0].Body, detail.Runs)
				}
			}
		}
	}
	stored, err := store.Request(project.ID, request.Number)
	if err != nil || len(stored.Runs[len(stored.Runs)-1].InputUIDs) != 1 {
		t.Fatal("mobile read changed dispatch state", err)
	}
}

// FEN-757: the phone's thread header reads the model the same way as
// Desktop, so the mobile view must keep the asked and the started model.
func TestMobileRequestKeepsItsModels(t *testing.T) {
	mobile := requestForMobile(Request{Agent: "kimi", Model: "magpie/zai/glm-5.3", Runs: []Run{
		{ID: "a", Model: "magpie/zai/glm-5.3", InputUIDs: []string{"u"}},
		{ID: "b", Model: "magpie/kimi-code/k3.1-pro"},
	}})
	if mobile.Model != "magpie/zai/glm-5.3" || len(mobile.Runs) != 2 || mobile.Runs[1].Model != "magpie/kimi-code/k3.1-pro" || mobile.Runs[0].InputUIDs != nil {
		t.Fatalf("mobile request = %+v", mobile)
	}
}
