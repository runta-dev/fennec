package controlplane

import (
	"context"
	"encoding/json"
	"fennec/internal/account"
	"fennec/internal/connectivity"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReadyComputerThatCannotBeReachedIsReportedUnreachable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	epoch := manager.Snapshot().Epoch
	var down atomic.Bool
	var askedEpoch atomic.Uint64
	online := true
	c := &Controller{
		Account:      manager,
		Connectivity: connectivity.NewMonitor(func() bool { return online }, time.Hour),
		CloudConnection: func(e uint64) string {
			askedEpoch.Store(e)
			if down.Load() {
				return "unreachable"
			}
			return "ready"
		},
	}
	c.runtime = RuntimeState{Epoch: epoch, RuntimeID: "owned", Stage: "ready"}
	if stage := c.runtimeSnapshot().Stage; stage != "ready" {
		t.Fatalf("reachable computer reported %q", stage)
	}
	down.Store(true)
	state := c.runtimeSnapshot()
	if state.Stage != "unreachable" || state.RuntimeID != "owned" || askedEpoch.Load() != epoch {
		t.Fatalf("unreachable computer reported %+v (asked epoch %d)", state, askedEpoch.Load())
	}
	if c.runtime.Stage != "ready" {
		t.Fatal("reporting changed the preparation state")
	}
	down.Store(false)
	if stage := c.runtimeSnapshot().Stage; stage != "ready" {
		t.Fatalf("reconnected computer reported %q", stage)
	}

	// Only a prepared computer can be unreachable; preparation keeps its stage.
	down.Store(true)
	c.runtime.Stage = "preparing"
	if stage := c.runtimeSnapshot().Stage; stage != "preparing" {
		t.Fatalf("preparation reported %q", stage)
	}
	c.runtime.Stage = "failed"
	c.runtimeRetry = true
	state = c.runtimeSnapshot()
	if state.Stage != "failed" || !state.Retrying || state.Preparation["stage"] != "unreachable" {
		t.Fatalf("lost connection must not stop setup retries: %+v", state)
	}
	down.Store(false)
	state = c.runtimeSnapshot()
	if state.Preparation["stage"] != "setup_retrying" || state.Connection != "ready" {
		t.Fatalf("recovery retained a connection error: %+v", state)
	}
}

func TestRuntimeStatusTerminalJSON(t *testing.T) {
	manager := account.New(context.Background(), &testCredentials{}, "")
	epoch := manager.Snapshot().Epoch
	c := &Controller{Account: manager, runtime: RuntimeState{Epoch: epoch, RuntimeID: "owned", Stage: "ready"}}
	encode := func() map[string]json.RawMessage {
		t.Helper()
		data, err := json.Marshal(c.RuntimeStatus())
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if encode()["terminal"] != nil {
		t.Fatal("unknown terminal included")
	}
	want := TerminalStatus{Version: "0.5.37", SHA256: strings.Repeat("ab", 32), Source: "running"}
	c.RunningTerminal = func(e uint64, id string) *TerminalStatus {
		if e != epoch || id != "owned" {
			t.Fatal(e, id)
		}
		return &want
	}
	raw := encode()["terminal"]
	var got map[string]string
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["version"] != want.Version || got["sha256"] != want.SHA256 || got["source"] != want.Source {
		t.Fatal(string(raw))
	}
	t.Log(string(raw))
}
