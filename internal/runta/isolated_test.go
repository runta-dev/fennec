package runta

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCreateIsolatedDoesNotCollideWithShared(t *testing.T) {
	var keys []string
	var createdBodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/me":
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v2/runtimes":
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			createdBodies = append(createdBodies, body)
			id := fmt.Sprintf("iso-%d", len(keys))
			fmt.Fprintf(w, `{"data":{"id":%q,"display_name":%q,"owner_user_id":"mine","status":"provisioning","environment_variables":{"FENNEC_PURPOSE":"isolated-v1"}}}`, id, body["name"])
		case r.Method == http.MethodGet && r.URL.Path == "/v2/runtimes":
			fmt.Fprint(w, `{"data":[
				{"id":"shared-1","display_name":"Fennec","owner_user_id":"mine","status":"running","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}},
				{"id":"iso-1","display_name":"Fresh test","owner_user_id":"mine","status":"running","environment_variables":{"FENNEC_PURPOSE":"isolated-v1"}},
				{"id":"gone","display_name":"Old","owner_user_id":"mine","status":"deleted","environment_variables":{"FENNEC_PURPOSE":"isolated-v1"}},
				{"id":"other","display_name":"Other","owner_user_id":"someone-else","status":"running","environment_variables":{"FENNEC_PURPOSE":"isolated-v1"}}
			],"pagination":{"has_more":false}}`)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	c := &Client{Endpoint: server.URL, Token: "tok", HTTP: server.Client()}
	rt1, err := c.CreateIsolated(context.Background(), "Fresh test")
	if err != nil {
		t.Fatalf("CreateIsolated 1: %v", err)
	}
	rt2, err := c.CreateIsolated(context.Background(), "Second test")
	if err != nil {
		t.Fatalf("CreateIsolated 2: %v", err)
	}
	if rt1.ID != "iso-1" || rt2.ID != "iso-2" {
		t.Fatalf("unexpected ids: %q, %q", rt1.ID, rt2.ID)
	}
	if len(keys) != 2 || keys[0] == "" || keys[0] == keys[1] {
		t.Fatalf("expected distinct idempotency keys, got %v", keys)
	}
	envMap, _ := createdBodies[0]["environment_variables"].(map[string]any)
	if envMap["FENNEC_PURPOSE"] != PurposeIsolated {
		t.Fatalf("expected PurposeIsolated, got %v", envMap)
	}

	// EnsureShared must still resolve only shared-1 and ignore isolated runtimes.
	shared, err := c.EnsureShared(context.Background())
	if err != nil {
		t.Fatalf("EnsureShared failed with isolated runtime present: %v", err)
	}
	if shared.ID != "shared-1" {
		t.Fatalf("EnsureShared returned %q, want shared-1", shared.ID)
	}

	// ListFennec returns shared first, then isolated, excluding deleted and other owners.
	owner, listed, err := c.ListFennec(context.Background())
	if err != nil {
		t.Fatalf("ListFennec: %v", err)
	}
	if owner != "mine" || len(listed) != 2 || listed[0].ID != "shared-1" || listed[1].ID != "iso-1" {
		t.Fatalf("unexpected ListFennec result: owner=%q listed=%+v", owner, listed)
	}
}

func TestDeleteOwnedAllowsIsolatedWhileDeleteOwnedSharedRejectsIt(t *testing.T) {
	status := "running"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v2/me":
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v2/runtimes/iso-1":
			fmt.Fprintf(w, `{"data":{"id":"iso-1","owner_user_id":"mine","revision":3,"status":%q,"environment_variables":{"FENNEC_PURPOSE":"isolated-v1"}}}`, status)
		case r.Method == http.MethodDelete && r.URL.Path == "/v2/runtimes/iso-1":
			status = "deleted"
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	c := &Client{Endpoint: server.URL, Token: "tok", HTTP: server.Client(), PollInterval: time.Millisecond}
	if err := c.DeleteOwnedShared(context.Background(), "iso-1", "mine", 3); err == nil {
		t.Fatalf("DeleteOwnedShared should reject isolated-v1 runtime")
	}
	if err := c.DeleteOwned(context.Background(), "iso-1", "mine", 3); err != nil {
		t.Fatalf("DeleteOwned should delete isolated-v1 runtime: %v", err)
	}
}

func TestSelectedRuntimePersistence(t *testing.T) {
	home := t.TempDir()
	if got := LoadSelectedRuntime(home, "owner-1"); got != "" {
		t.Fatalf("expected empty initial selection, got %q", got)
	}
	if err := SaveSelectedRuntime(home, "owner-1", "iso-42"); err != nil {
		t.Fatalf("SaveSelectedRuntime: %v", err)
	}
	if got := LoadSelectedRuntime(home, "owner-1"); got != "iso-42" {
		t.Fatalf("expected iso-42, got %q", got)
	}
	if got := LoadSelectedRuntime(home, "other-owner"); got != "" {
		t.Fatalf("selection leaked to another owner: %q", got)
	}
	if err := SaveSelectedRuntime(home, "owner-1", ""); err != nil {
		t.Fatalf("clear SaveSelectedRuntime: %v", err)
	}
	if got := LoadSelectedRuntime(home, "owner-1"); got != "" {
		t.Fatalf("expected cleared selection, got %q", got)
	}
}
