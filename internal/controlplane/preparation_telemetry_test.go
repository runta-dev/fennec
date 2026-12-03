package controlplane

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"fennec/internal/setup"
	"fennec/internal/telemetry/telemetrytest"
)

func TestPreparationTelemetry(t *testing.T) {
	r := telemetrytest.Start(t)
	c := &Controller{}

	c.beginPreparationLocked(1)
	c.preparation.failed(&setup.StepError{Step: "install_agents", Err: fmt.Errorf("exit status 1: /Users/alice")}, nil, true)
	c.beginPreparationLocked(1)
	c.preparation.ready()
	events := r.Take()
	if len(events) != 2 {
		t.Fatalf("events: %v", events)
	}
	if e := events[0]; e["event"] != "preparation_failed" || e["step"] != "install_agents" || e["retrying"] != true || e["attempts"].(float64) != 1 {
		t.Fatalf("failed pass: %v", e)
	}
	if e := events[1]; e["op"] != "preparation" || e["outcome"] != "ok" || e["attempts"].(float64) != 2 {
		t.Fatalf("ready: %v", e)
	}

	c.preparation.offline()
	time.Sleep(10 * time.Millisecond)
	c.beginPreparationLocked(1)
	c.preparation.ready()
	if events := r.Take(); len(events) != 1 || events[0]["op"] != "reconnect" || events[0]["duration_ms"].(float64) < 10 {
		t.Fatalf("reconnect: %v", events)
	}

	c.beginPreparationLocked(2)
	c.preparation.failed(errors.New("Runta HTTP 403"), nil, false)
	events = r.Take()
	if len(events) != 2 || events[1]["op"] != "preparation" || events[1]["outcome"] != "failed" || events[0]["step"] != "unknown" {
		t.Fatalf("given up: %v", events)
	}

	slowPreparation = 20 * time.Millisecond
	defer func() { slowPreparation = 3 * time.Minute }()
	c.mu.Lock()
	c.runtime.Events = map[string]map[string]string{"runtime_progress": {"stage": "installing_magpie"}}
	c.beginPreparationLocked(3)
	c.mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	if events := r.Take(); len(events) != 1 || events[0]["event"] != "preparation_slow" || events[0]["step"] != "installing_magpie" {
		t.Fatalf("slow: %v", events)
	}
}
