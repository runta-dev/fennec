package telemetry_test

import (
	"testing"

	"fennec/internal/telemetry"
	"fennec/internal/telemetry/telemetrytest"
)

// TestRecordWhenSignedInWaitsForTheAccount: a sign-in's own event carries
// the account ID read after it (FEN-1115), and one recorded while the ID is
// already known goes out at once.
func TestRecordWhenSignedInWaitsForTheAccount(t *testing.T) {
	r := telemetrytest.Start(t)
	telemetry.SetUser("")
	telemetry.RecordWhenSignedIn("operation_finished", telemetry.Fields{"op": "login", "outcome": "ok"})
	if events := r.Take(); len(events) != 0 {
		t.Fatalf("sent before the account was known: %v", events)
	}
	const account = "11111111-2222-4333-8444-555555555555"
	telemetry.SetUser(account)
	events := r.Take()
	if len(events) != 1 || events[0]["user_id"] != account || events[0]["op"] != "login" {
		t.Fatalf("held sign-in = %v", events)
	}
	telemetry.RecordWhenSignedIn("operation_finished", telemetry.Fields{"op": "login", "outcome": "ok"})
	if events := r.Take(); len(events) != 1 || events[0]["user_id"] != account {
		t.Fatalf("known account sign-in = %v", events)
	}
	telemetry.SetUser("")
}
