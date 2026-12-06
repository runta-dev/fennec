package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"fennec/internal/board"
)

func TestBoardCallPreservesClientMessageID(t *testing.T) {
	client := boardClient{s: &daemonServices{home: t.TempDir()}, local: true}
	ctx := context.Background()
	raw, err := client.call(ctx, http.MethodPost, "/v1/projects", map[string]string{"name": "Retry"})
	var project board.Project
	if err != nil || json.Unmarshal(raw, &project) != nil {
		t.Fatalf("create project: %s, %v", raw, err)
	}
	path := "/v1/projects/" + project.ID + "/main/messages"
	bodies := []any{
		json.RawMessage(`{"author":"person","body":"hello","client_message_id":"retained-key"}`),
		map[string]any{"author": "person", "body": "hello", "client_message_id": "retained-key", "telemetry_preferences": map[string]any{}},
	}
	var first board.MainMessage
	for _, body := range bodies {
		raw, err := client.call(ctx, http.MethodPost, path, body)
		var message board.MainMessage
		if err != nil || json.Unmarshal(raw, &message) != nil || message.ClientMessageID != "retained-key" {
			t.Fatalf("post: %s, %v", raw, err)
		}
		if first.ID == 0 {
			first = message
		}
		if message.ID != first.ID {
			t.Fatalf("relay retry created message %d after %d", message.ID, first.ID)
		}
	}
}
