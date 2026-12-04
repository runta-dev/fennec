package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientWaitsThroughDaemonRestartWithoutDuplicateExecution(t *testing.T) {
	prevWait, prevPoll := RestartWaitLimit, RestartPollDelay
	RestartWaitLimit, RestartPollDelay = 10*time.Second, 20*time.Millisecond
	t.Cleanup(func() { RestartWaitLimit, RestartPollDelay = prevWait, prevPoll })

	dir, err := os.MkdirTemp("/tmp", "fen-control-restart-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "control.sock")

	var oldCalls, newCalls atomic.Int64
	oldCtx, stopOld := context.WithCancel(context.Background())
	oldDraining := make(chan struct{})
	oldReady, oldDone := make(chan struct{}), make(chan error, 1)
	go func() {
		oldDone <- ServeWithDrain(oldCtx, oldDraining, socket, map[string]Handler{
			"mutate": func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"daemon": "old", "count": oldCalls.Add(1)}, nil
			},
		}, func() { close(oldReady) })
	}()
	select {
	case <-oldReady:
	case err := <-oldDone:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("old daemon did not start")
	}

	// Warm call hits the old daemon once.
	var warm map[string]any
	if err := (Client{Socket: socket}).Call(context.Background(), "mutate", nil, &warm); err != nil {
		stopOld()
		t.Fatal(err)
	}
	if oldCalls.Load() != 1 {
		stopOld()
		t.Fatalf("warm call count = %d, want 1", oldCalls.Load())
	}

	// Begin planned upgrade restart: mark restarting and enter drain mode so
	// new RPCs are rejected before execution.
	if err := MarkRestarting(socket); err != nil {
		stopOld()
		t.Fatal(err)
	}
	close(oldDraining)

	type callResult struct {
		reply map[string]any
		err   error
	}
	resultCh := make(chan callResult, 1)
	go func() {
		var reply map[string]any
		err := (Client{Socket: socket}).Call(context.Background(), "mutate", nil, &reply)
		resultCh <- callResult{reply: reply, err: err}
	}()

	// Let the client hit the draining old daemon, then stop old daemon and
	// keep the socket absent for a simulated restart gap before starting the
	// replacement daemon.
	time.Sleep(60 * time.Millisecond)
	stopOld()
	select {
	case err := <-oldDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("old daemon did not stop")
	}
	_ = os.Remove(socket)
	time.Sleep(150 * time.Millisecond)

	newCtx, stopNew := context.WithCancel(context.Background())
	newReady, newDone := make(chan struct{}), make(chan error, 1)
	t.Cleanup(func() {
		stopNew()
		<-newDone
	})
	go func() {
		newDone <- Serve(newCtx, socket, map[string]Handler{
			"mutate": func(context.Context, json.RawMessage) (any, error) {
				return map[string]any{"daemon": "new", "count": newCalls.Add(1)}, nil
			},
		}, func() { close(newReady) })
	}()
	select {
	case <-newReady:
	case err := <-newDone:
		t.Fatal(err)
	case <-time.After(5 * time.Second):
		t.Fatal("new daemon did not start")
	}

	select {
	case got := <-resultCh:
		if got.err != nil {
			t.Fatalf("client call during restart failed: %v", got.err)
		}
		if got.reply["daemon"] != "new" {
			t.Fatalf("expected reply from new daemon, got %+v", got.reply)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client did not recover after replacement daemon started")
	}

	if oldCalls.Load() != 1 || newCalls.Load() != 1 {
		t.Fatalf("duplicate or missed execution: old=%d new=%d", oldCalls.Load(), newCalls.Load())
	}
	if IsRestarting(socket) {
		t.Fatal("replacement daemon did not clear restart marker")
	}
}

func TestClientFailsFastWhenDaemonNotRestarting(t *testing.T) {
	prevWait, prevPoll := RestartWaitLimit, RestartPollDelay
	RestartWaitLimit, RestartPollDelay = 30*time.Second, 20*time.Millisecond
	t.Cleanup(func() { RestartWaitLimit, RestartPollDelay = prevWait, prevPoll })

	socket := filepath.Join(t.TempDir(), "missing.sock")
	start := time.Now()
	err := (Client{Socket: socket}).Call(context.Background(), "state.get", nil, nil)
	if err == nil {
		t.Fatal("expected daemon_unavailable error")
	}
	var fault *Fault
	if !errors.As(err, &fault) || fault.Code != "daemon_unavailable" {
		t.Fatalf("expected daemon_unavailable fault, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("waited %s without a restart marker", elapsed)
	}
}
