package telemetry

import (
	"context"
	"testing"
)

func TestPreparationTimingsOmitIdentity(t *testing.T) {
	receiver, _ := setup(t)
	for _, event := range []string{"preparation_usable", "preparation_step"} {
		Record(event, Fields{
			"duration_ms": 123, "step": "install_agents",
			"user_id": "3f1c2b9e-8a4d-4c1e-9f2a-6b7c8d9e0f1a",
			"run_id":  "3f1c2b9e-8a4d-4c1e-9f2a-6b7c8d9e0f1a",
		})
	}
	Record("app_started", nil)
	Flush(context.Background())
	events := receiver.take()
	if len(events) != 3 {
		t.Fatalf("events: %v", events)
	}
	for _, event := range events[:2] {
		for _, field := range []string{"install_id", "session_id", "user_id", "project_id", "message_id", "run_id"} {
			if _, exists := event[field]; exists {
				t.Errorf("%s contains %s", event["event"], field)
			}
		}
	}
	if events[2]["install_id"] == nil {
		t.Fatal("unrelated event lost installation identity")
	}
}
