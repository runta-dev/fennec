package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"fennec/internal/board"
	"fennec/internal/setup"
)

func TestPickSessionRunLocation(t *testing.T) {
	if got, err := pickSessionRunLocation("cloud", false, false); err != nil || got != "cloud" {
		t.Fatalf("override cloud: %q %v", got, err)
	}
	if got, err := pickSessionRunLocation("local", false, true); err != nil || got != "local" {
		t.Fatalf("override local: %q %v", got, err)
	}
	if got, err := pickSessionRunLocation("", false, true); err != nil || got != "cloud" {
		t.Fatalf("auto cloud when local unavailable: %q %v", got, err)
	}
	if got, err := pickSessionRunLocation("", true, true); err != nil || got != "" {
		t.Fatalf("local ready keeps board routing: %q %v", got, err)
	}
	if _, err := pickSessionRunLocation("", false, false); err == nil || !strings.Contains(err.Error(), "not available here") {
		t.Fatalf("expected unavailable error, got %v", err)
	}
	if _, err := pickSessionRunLocation("both", false, false); err == nil {
		t.Fatal("accepted invalid override")
	}
}

func TestSessionCreateCloudAndLocalFlags(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "local"}
	if err := store.SetRouting(board.Routing{Locations: map[string]string{"codex": "local"}}); err != nil {
		t.Fatal(err)
	}
	project, err := store.CreateProject(board.Project{Name: "Flags"})
	if err != nil {
		t.Fatal(err)
	}
	var bodies []map[string]any
	call := func(ctx context.Context, method string, params map[string]any, into any) error {
		if method != "board.call" {
			return errors.New("unsupported")
		}
		body, _ := params["body"].(map[string]any)
		bodies = append(bodies, body)
		raw, err := json.Marshal(board.Request{Number: len(bodies), Title: "ok", Agent: "codex", RunLocation: bodyString(body, "run_location")})
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, into)
	}
	var out bytes.Buffer
	if err := runSessionCommand([]string{"create", "--project", project.ID, "--title", "Cloud", "--body", "hi", "--agent", "codex", "--cloud"}, nil, &out, call); err != nil {
		t.Fatal(err)
	}
	if bodies[0]["run_location"] != "cloud" {
		t.Fatalf("cloud flag body: %#v", bodies[0])
	}
	out.Reset()
	if err := runSessionCommand([]string{"create", "--project", project.ID, "--title", "Local", "--body", "hi", "--agent", "codex", "--local"}, nil, &out, call); err != nil {
		t.Fatal(err)
	}
	if bodies[1]["run_location"] != "local" {
		t.Fatalf("local flag body: %#v", bodies[1])
	}
	err = runSessionCommand([]string{"create", "--project", project.ID, "--title", "Both", "--body", "hi", "--cloud", "--local"}, nil, &out, call)
	if err == nil || !strings.Contains(err.Error(), "either --cloud or --local") {
		t.Fatalf("expected mutual exclusion, got %v", err)
	}
	if store.Routing().Locations["codex"] != "local" {
		t.Fatal("flags rewrote shared routing")
	}
}

func TestSessionCreateRoutesToCloudWhenLocalUnavailable(t *testing.T) {
	var body map[string]any
	call := func(ctx context.Context, method string, params map[string]any, into any) error {
		switch method {
		case "agent.account.get":
			location, _ := params["location"].(string)
			view := setup.NativeAccountView{Agent: "cursor", Location: location, Status: "signed_out"}
			if location == "cloud" {
				view.Status = "signed_in"
			}
			raw, _ := json.Marshal(view)
			return json.Unmarshal(raw, into)
		case "agents.list":
			raw, _ := json.Marshal([]map[string]any{{"id": "cursor", "installed": false}})
			return json.Unmarshal(raw, into)
		case "board.call":
			body, _ = params["body"].(map[string]any)
			raw, _ := json.Marshal(board.Request{Number: 1, Title: "ok", Agent: "cursor", RunLocation: "cloud"})
			return json.Unmarshal(raw, into)
		default:
			return errors.New("unsupported")
		}
	}
	var out bytes.Buffer
	if err := runSessionCommand([]string{"create", "--project", "starter", "--title", "Ping", "--body", "hi", "--agent", "cursor"}, nil, &out, call); err != nil {
		t.Fatal(err)
	}
	if body["run_location"] != "cloud" {
		t.Fatalf("expected cloud route, got %#v", body)
	}
}

func bodyString(body map[string]any, key string) string {
	if body == nil {
		return ""
	}
	value, _ := body[key].(string)
	return value
}
