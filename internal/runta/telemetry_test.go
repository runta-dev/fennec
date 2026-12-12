package runta

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"

	"fennec/internal/telemetry/telemetrytest"
)

func TestRequestRoutesAreSchemaValues(t *testing.T) {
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
	for stage, route := range requestRoutes {
		if !slices.Contains(schema.Enums["route"], route) {
			t.Errorf("%s: route %q is not in telemetry-schema.json", stage, route)
		}
	}
}

// A background request keeps its route, status and error kind and differs
// only in op, so monitors can count it apart from user requests (FEN-1358).
func TestBackgroundRequestsUseTheirOwnOperation(t *testing.T) {
	receiver := telemetrytest.Start(t)
	c := Client{Endpoint: "https://example.invalid", HTTP: &http.Client{Transport: retryTestTransport(func(*http.Request) (*http.Response, error) {
		return nil, context.DeadlineExceeded
	})}}
	_, _ = c.Get(context.Background(), "r")
	_, _ = c.Get(WithBackground(context.Background()), "r")
	var ops []string
	for _, event := range receiver.Take() {
		if event["event"] != "operation_finished" {
			continue
		}
		if event["route"] != "runtime" || event["outcome"] != "timeout" || event["error"] != "timeout" {
			t.Fatalf("unexpected event: %v", event)
		}
		ops = append(ops, event["op"].(string))
	}
	if !slices.Equal(ops, []string{"request", "background_request"}) {
		t.Fatalf("ops = %v", ops)
	}
}
