package account

import (
	"testing"

	"fennec/internal/telemetry/telemetrytest"
)

func TestLoginTelemetry(t *testing.T) {
	r := telemetrytest.Start(t)
	m := &Manager{}
	m.beginLoginLocked(1, "apple")
	m.endLoginLocked(1, "")
	m.beginLoginLocked(2, "")
	m.endLoginLocked(1, "authorization_failed") // an older sign-in: ignored
	m.endLoginLocked(2, "authorization_expired")
	m.endLoginLocked(2, "") // already ended
	events := r.Take()
	if len(events) != 2 {
		t.Fatalf("events: %v", events)
	}
	if e := events[0]; e["op"] != "login" || e["method"] != "apple" || e["outcome"] != "ok" {
		t.Fatalf("ok: %v", e)
	}
	if e := events[1]; e["method"] != "browser" || e["outcome"] != "timeout" || e["error"] != "timeout" {
		t.Fatalf("expired: %v", e)
	}
}
