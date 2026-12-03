package cli

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

func TestBoardOperationNamesAreSchemaValues(t *testing.T) {
	raw, err := os.ReadFile("../../website/deploy/telemetry-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Enums map[string][]string `json:"enums"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, want string }{
		{"POST", "/v1/projects", "project_create"},
		{"GET", "/v1/projects", "projects_load"},
		{"GET", "/v1/projects/p1/requests", "threads_load"},
		{"GET", "/v1/projects/p1/requests/index", "threads_load"},
		{"GET", "/v1/projects/p1/main/last/50", "messages_load"},
		{"GET", "/v1/projects/p1/main/bare", "messages_load"},
		{"GET", "/v1/projects/p1/requests/12", "messages_load"},
		{"POST", "/v1/projects/p1/main/messages", "message_send"},
		{"POST", "/v1/projects/p1/requests", "message_send"},
		{"POST", "/v1/projects/p1/requests/12/messages", "message_send"},
		{"GET", "/v1/projects/p1/main/wait/5", ""},
		{"GET", "/v1/projects/p1/requests/index/0/3", ""},
		{"POST", "/v1/projects/order", ""},
		{"GET", "/v1/projects?archived=1", "projects_load"},
	} {
		got := boardOperation(c.method, c.path)
		if got != c.want {
			t.Errorf("boardOperation(%s %s) = %q, want %q", c.method, c.path, got, c.want)
		}
		if got != "" && !slices.Contains(schema.Enums["op"], got) {
			t.Errorf("%q is not a schema op", got)
		}
	}
}
