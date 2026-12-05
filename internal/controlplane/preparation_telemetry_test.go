package controlplane

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"fennec/internal/runta"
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
	c.runtime.Running = true
	c.runtime.Events = map[string]map[string]string{"runtime_progress": {"stage": "installing_magpie"}}
	c.beginPreparationLocked(3)
	c.mu.Unlock()
	time.Sleep(60 * time.Millisecond)
	if events := r.Take(); len(events) != 1 || events[0]["event"] != "preparation_slow" || events[0]["step"] != "installing_magpie" {
		t.Fatalf("slow: %v", events)
	}
}

func TestPreparationSlowStep(t *testing.T) {
	progress := func(fields map[string]string) map[string]map[string]string {
		return map[string]map[string]string{"runtime_progress": fields}
	}
	for _, c := range []struct {
		state RuntimeState
		want  string
	}{
		{RuntimeState{Running: true, Events: map[string]map[string]string{}}, "prepare"},
		{RuntimeState{Running: true, Events: progress(map[string]string{"stage": "allocating"})}, "allocating"},
		{RuntimeState{Running: true, Events: progress(map[string]string{"stage": "starting", "status": "provisioning"})}, "starting"},
		{RuntimeState{Running: true, Events: progress(map[string]string{"stage": "connecting"})}, "resolve"},
		{RuntimeState{Running: true, Events: progress(map[string]string{"stage": "configuring_routes"})}, "configuring_routes"},
		{RuntimeState{Events: progress(map[string]string{"stage": "failed", "failure_step": "install_agents"})}, "install_agents"},
		{RuntimeState{Events: map[string]map[string]string{}}, "retry_wait"},
		{RuntimeState{Running: true, Events: progress(map[string]string{"stage": "something_new"})}, "unknown"},
	} {
		if got := slowStep(c.state); got != c.want {
			t.Errorf("slowStep(%v) = %q, want %q", c.state.Events, got, c.want)
		}
	}
}

// FEN-1031: a resolve failure names its phase, how long that phase ran and
// the last runtime state, without any runtime identifier.
func TestPreparationTelemetryResolvePhase(t *testing.T) {
	r := telemetrytest.Start(t)
	c := &Controller{}
	c.beginPreparationLocked(1)
	wait := &runta.ResolveError{
		Phase: runta.ResolveWaitReady, Elapsed: 10 * time.Minute,
		Last: &runta.RuntimeState{Status: "running", Degraded: true},
		Err:  &runta.ReadyWaitError{Waited: 10 * time.Minute, Err: context.DeadlineExceeded},
	}
	c.preparation.failed(&setup.StepError{Step: "resolve", Err: wait}, nil, true)
	c.preparation.failed(&setup.StepError{Step: "resolve", Err: &runta.ResolveError{Phase: runta.ResolveSSH, Err: errors.New("dial")}}, nil, true)
	c.preparation.failed(&setup.StepError{Step: "resolve", Err: errors.New("byoc")}, nil, true)
	events := r.Take()
	if len(events) != 3 {
		t.Fatalf("events: %v", events)
	}
	if e := events[0]; e["step"] != "resolve_wait_ready" || e["error"] != "timeout" || e["duration_ms"].(float64) != 600000 || e["runtime_state"].(float64) != 110 {
		t.Fatalf("wait_ready: %v", e)
	}
	if e := events[1]; e["step"] != "resolve_ssh" || e["runtime_state"].(float64) != -1 {
		t.Fatalf("ssh: %v", e)
	}
	if e := events[2]; e["step"] != "resolve" || e["runtime_state"] != nil {
		t.Fatalf("unsplit resolve: %v", e)
	}
	if got := runtimeStateCode(&runta.RuntimeState{Status: "relocating", SSHEnabled: true}); got != 9901 {
		t.Fatalf("unknown status code: %d", got)
	}
}
