package cli

import (
	"context"
	"testing"

	"fennec/internal/account"
	"fennec/internal/byoc/byoctest"
	"fennec/internal/runta"
)

func TestCloudPresenceStatus(t *testing.T) {
	for _, status := range []string{"paused", "suspended", "failed", "error", "crashed", "deleting", "running", "unknown"} {
		t.Run(status, func(t *testing.T) {
			state, id := cloudPresenceStatus([]runta.Runtime{{ID: "existing", Owner: "owner", Status: status, Environment: map[string]string{"FENNEC_PURPOSE": "shared-v1"}}}, "owner")
			if state != "unavailable" || id != "existing" {
				t.Fatalf("existing machine lost: %s %s", state, id)
			}
		})
	}
	state, _ := cloudPresenceStatus(nil, "owner")
	if state != "not_created" {
		t.Fatal(state)
	}
	state, _ = cloudPresenceStatus([]runta.Runtime{{ID: "deleted", Owner: "owner", Status: "deleted", Environment: map[string]string{"FENNEC_PURPOSE": "shared-v1"}}}, "owner")
	if state != "not_created" {
		t.Fatal(state)
	}
}

// FEN-705: a paired self-hosted computer has no Runta listing to settle
// "unknown", so Computers said "Checking…" for good while it wasn't connected.
func TestRuntimeMetricsSelfHostedNotConnectedIsSettled(t *testing.T) {
	ctx := context.Background()
	manager := account.New(ctx, &tokenCredentials{}, "http://127.0.0.1:1")
	if _, err := manager.Pair(byoctest.Machine); err != nil {
		t.Fatal(err)
	}
	value, err := newDaemonServices(t.TempDir(), manager).runtimeMetrics(ctx, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	payload := value.(map[string]any)
	if payload["ready"] != false || payload["status"] != "unavailable" {
		t.Fatalf("self-hosted computer not connected: %v, want ready=false status=unavailable", payload)
	}
}
