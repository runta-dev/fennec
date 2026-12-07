package cli

import (
	"testing"
	"time"

	"fennec/internal/telemetry/telemetrytest"
)

func TestPreparationUsableOncePerPassAndEpoch(t *testing.T) {
	receiver := telemetrytest.Start(t)
	services := &daemonServices{preparationUsableStarted: time.Now().Add(-time.Second), preparationUsableEpoch: 2}
	services.recordPreparationUsableLocked(1)
	if events := receiver.Take(); len(events) != 0 {
		t.Fatalf("stale epoch emitted usability: %v", events)
	}
	services.recordPreparationUsableLocked(2)
	services.recordPreparationUsableLocked(2)
	events := receiver.Take()
	if len(events) != 1 || events[0]["event"] != "preparation_usable" || events[0]["duration_ms"].(float64) < 1000 {
		t.Fatalf("usability milestone: %v", events)
	}
	for _, field := range []string{"install_id", "session_id", "user_id", "runtime_id"} {
		if _, exists := events[0][field]; exists {
			t.Errorf("usability contains %s", field)
		}
	}
	services.preparationUsableStarted = time.Now()
	services.recordPreparationUsableLocked(2)
	if events := receiver.Take(); len(events) != 1 {
		t.Fatalf("new pass missing usability: %v", events)
	}
}
