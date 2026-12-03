package cli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fennec/internal/control"
)

func TestBoardDeadlineIncludesRecoveryAndUnavailableExit(t *testing.T) {
	home := t.TempDir()
	socket := filepath.Join(home, "ipc", "c.sock")
	handlers := map[string]control.Handler{
		"board.call": func(context.Context, json.RawMessage) (any, error) {
			return nil, &control.Fault{Code: "not_ready", Message: "Connecting", Retryable: true}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- control.Serve(ctx, socket, handlers, func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("server did not start")
	}
	defer func() { cancel(); <-done }()
	client := control.Client{Socket: socket}
	deadline, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	var result any
	err := callBoardWithWait(deadline, client, "board.call", nil, &result)
	if ExitCode(err) != 5 || !strings.Contains(err.Error(), "FEN_SSH_TRANSPORT=https") || !strings.Contains(err.Error(), "fen status") {
		t.Fatalf("missing recovery: %v (exit %d)", err, ExitCode(err))
	}
}

func serveBoardForTest(t *testing.T, handlers map[string]control.Handler) control.Client {
	t.Helper()
	home := t.TempDir()
	socket := filepath.Join(home, "ipc", "c.sock")
	ctx, cancel := context.WithCancel(context.Background())
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() { done <- control.Serve(ctx, socket, handlers, func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("server did not start")
	}
	t.Cleanup(func() { cancel(); <-done })
	return control.Client{Socket: socket}
}

// A caller deadline longer than the old 20s wait is passed on to the daemon
// (timeout_ms) and is the handler budget there, not cut to 20s.
func TestBoardWaitHonorsALongCallerDeadline(t *testing.T) {
	type seen struct {
		timeoutMS int64
		budget    time.Duration
	}
	got := make(chan seen, 1)
	client := serveBoardForTest(t, map[string]control.Handler{
		"board.call": func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params struct {
				TimeoutMS int64 `json:"timeout_ms"`
			}
			json.Unmarshal(raw, &params)
			deadline, _ := ctx.Deadline()
			got <- seen{params.TimeoutMS, time.Until(deadline)}
			return "ok", nil
		},
	})
	for _, test := range []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{{"120s caller", 120 * time.Second, 120 * time.Second}, {"no deadline", 0, control.BoardDefaultTimeout}} {
		ctx := context.Background()
		if test.timeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, test.timeout)
			defer cancel()
		}
		var result string
		if err := callBoardWaiting(ctx, client, "board.call", map[string]any{"method": "GET", "path": "/v1/projects/p/requests/1"}, &result); err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		seen := <-got
		if low, high := test.want-5*time.Second, test.want; seen.budget < low || seen.budget > high ||
			time.Duration(seen.timeoutMS)*time.Millisecond < low || time.Duration(seen.timeoutMS)*time.Millisecond > high {
			t.Errorf("%s: handler budget %s, timeout_ms %d; want about %s", test.name, seen.budget, seen.timeoutMS, test.want)
		}
	}
}

// A read still in flight at the deadline is a timeout fault, not the retryable
// cloud-connection one, and fen projects keeps its connection message.
func TestBoardReadDeadlineInFlightIsATimeout(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	client := serveBoardForTest(t, map[string]control.Handler{
		"board.call": func(context.Context, json.RawMessage) (any, error) {
			select {
			case <-release:
			case <-time.After(10 * time.Second):
			}
			return "late", nil
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	var result string
	err := callBoardWaiting(ctx, client, "board.call", map[string]any{"method": "GET", "path": "/v1/projects/p"}, &result)
	var fault *control.Fault
	if !errors.As(err, &fault) || fault.Code != "timeout" || fault.Retryable {
		t.Fatalf("want a non-retryable timeout fault, got %v", err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err = callBoardWithWait(ctx, client, "board.call", map[string]any{"method": "GET", "path": "/v1/projects/p"}, &result)
	if !errors.As(err, &fault) || fault.Code != "unavailable" || !strings.Contains(err.Error(), "fen status") {
		t.Fatalf("fen projects lost its connection message: %v", err)
	}
}

func TestBoardRequestContextKeepsTheCallerDeadline(t *testing.T) {
	for _, test := range []struct {
		name    string
		timeout time.Duration
		want    time.Duration
	}{{"beyond 30s", 5 * time.Minute, 5 * time.Minute}, {"short", 2 * time.Second, 2 * time.Second}, {"none", 0, control.BoardDefaultTimeout}} {
		parent := context.Background()
		if test.timeout > 0 {
			var cancel context.CancelFunc
			parent, cancel = context.WithTimeout(parent, test.timeout)
			defer cancel()
		}
		ctx, cancel := boardRequestContext(parent)
		deadline, ok := ctx.Deadline()
		cancel()
		if left := time.Until(deadline); !ok || left > test.want || left < test.want-time.Second {
			t.Errorf("%s: %s left, want about %s", test.name, left, test.want)
		}
	}
}
