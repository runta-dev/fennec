package controlplane

import "testing"

func TestPreparationSeparatesSetupAndConnectionFailures(t *testing.T) {
	state := RuntimeState{Stage: "failed", Retrying: true, RuntimeID: "owned", Connection: "ready"}
	for _, test := range []struct{ connection, stage, status string }{
		{"ready", "setup_retrying", "runtime_preparation_failed"},
		{"session_unavailable", "session_unavailable", "session_unavailable"},
		{"unreachable", "unreachable", "cloud_unreachable"},
		{"ready", "setup_retrying", "runtime_preparation_failed"},
	} {
		state.Connection = test.connection
		got := runtimePreparation(state)
		if got["stage"] != test.stage || got["status"] != test.status || got["runtime_id"] != "owned" {
			t.Fatalf("connection %q: %v", test.connection, got)
		}
	}
	state.Stage = "ready"
	state.Events = map[string]map[string]string{"runtime_progress": {"stage": "failed", "status": "old_error"}}
	got := runtimePreparation(state)
	if got["stage"] != "agents_installed" || got["status"] != "" {
		t.Fatalf("successful preparation retained stale failure: %v", got)
	}
	if state.Events["runtime_progress"]["status"] != "old_error" {
		t.Fatal("presentation mutated the recorded event")
	}
	for _, stage := range []string{"offline", "disabled"} {
		state.Stage, state.Connection = stage, "unreachable"
		if got := runtimePreparation(state); got["stage"] != stage || got["status"] != "" {
			t.Fatalf("%s overridden by stale connection: %v", stage, got)
		}
	}
}

func TestPreparationPreservesActionableFailure(t *testing.T) {
	state := RuntimeState{Stage: "failed", Events: map[string]map[string]string{"runtime_progress": {"status": "billing_restricted"}}}
	if got := runtimePreparation(state); got["stage"] != "failed" || got["status"] != "billing_restricted" {
		t.Fatal(got)
	}
}
