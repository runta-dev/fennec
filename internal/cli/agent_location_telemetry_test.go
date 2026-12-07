package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/telemetry/telemetrytest"
)

// TestAgentLocationTelemetry: a run-location switch is agent_location with
// its direction, never the agent's name (FEN-1115).
func TestAgentLocationTelemetry(t *testing.T) {
	r := telemetrytest.Start(t)
	recordAgentLocation(json.RawMessage(`{"agent":"claude","enabled":true}`), time.Now(), nil)
	recordAgentLocation(json.RawMessage(`{"agent":"codex","enabled":false}`), time.Now(), &control.Fault{Code: "not_ready", Message: "Prepare the shared runtime first"})
	recordAgentLocation(json.RawMessage(`{"agent":"claude"}`), time.Now(), errors.New("invalid"))
	events := r.Take()
	if len(events) != 2 {
		t.Fatalf("events = %v", events)
	}
	if e := events[0]; e["op"] != "agent_location" || e["step"] != "cloud" || e["outcome"] != "ok" {
		t.Fatalf("to cloud = %v", e)
	}
	if e := events[1]; e["step"] != "local" || e["outcome"] == "ok" {
		t.Fatalf("failed switch = %v", e)
	}
	for _, e := range events {
		if raw, _ := json.Marshal(e); strings.Contains(string(raw), "claude") || strings.Contains(string(raw), "codex") {
			t.Fatalf("agent name sent: %s", raw)
		}
	}
}
