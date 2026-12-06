package control

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestControlLongPollsDoNotStarveShortRPCs(t *testing.T) {
	oldShort, oldLong := shortRPCSlots, longRPCSlots
	shortRPCSlots, longRPCSlots = 4, 4
	defer func() { shortRPCSlots, longRPCSlots = oldShort, oldLong }()

	entered := make(chan struct{}, 16)
	release := make(chan struct{})
	defer close(release)

	hold := func(ctx context.Context, _ json.RawMessage) (any, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return "done", nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	socket := testServer(t, map[string]Handler{
		"board.wait":    hold,
		"sessions.wait": hold,
		"board.local.call": func(ctx context.Context, raw json.RawMessage) (any, error) {
			if isLongControlRPC("board.local.call", raw) {
				return hold(ctx, raw)
			}
			return "fast-board", nil
		},
		"daemon.ping": func(context.Context, json.RawMessage) (any, error) {
			return "pong", nil
		},
	})

	// Saturate all 4 long-poll slots with mixed long-poll RPCs.
	longCalls := []struct {
		method string
		params any
	}{
		{"board.wait", map[string]any{"since": "a", "wait_ms": 20000}},
		{"sessions.wait", map[string]any{"wait_ms": 20000}},
		{"board.local.call", map[string]any{"method": "GET", "path": "/v1/main/heads?since=&wait_ms=20000"}},
		{"board.local.call", map[string]any{"method": "GET", "path": "/v1/projects/p/main/bare/wait/1-0/after/0"}},
	}
	var wg sync.WaitGroup
	for _, tc := range longCalls {
		wg.Add(1)
		go func(method string, params any) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = (Client{Socket: socket}).Call(ctx, method, params, nil)
		}(tc.method, tc.params)
	}
	for range longCalls {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("long-poll handlers did not saturate long pool")
		}
	}

	// A 5th long-poll must return a structured retryable CodeServerBusy fault
	// rather than silently closing the connection.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	err := (Client{Socket: socket}).Call(ctx, "board.wait", map[string]any{"since": "a", "wait_ms": 20000}, nil)
	cancel()
	var fault *Fault
	if !errors.As(err, &fault) || fault.Code != CodeServerBusy || !fault.Retryable {
		t.Fatalf("expected retryable %s fault when long pool is full, got %v", CodeServerBusy, err)
	}

	// Short RPCs must still succeed immediately with zero starvation.
	for i := 0; i < 8; i++ {
		callCtx, callCancel := context.WithTimeout(context.Background(), 2*time.Second)
		var pong string
		err := (Client{Socket: socket}).Call(callCtx, "daemon.ping", nil, &pong)
		callCancel()
		if err != nil || pong != "pong" {
			t.Fatalf("short ping %d failed while long pool saturated: %q %v", i, pong, err)
		}

		callCtx, callCancel = context.WithTimeout(context.Background(), 2*time.Second)
		var fast string
		err = (Client{Socket: socket}).Call(callCtx, "board.local.call", map[string]any{"method": "GET", "path": "/v1/projects"}, &fast)
		callCancel()
		if err != nil || fast != "fast-board" {
			t.Fatalf("short board.local.call %d failed while long pool saturated: %q %v", i, fast, err)
		}
	}
}

func TestControlShortPoolSaturationReturnsRetryableBusyFault(t *testing.T) {
	oldShort, oldLong := shortRPCSlots, longRPCSlots
	shortRPCSlots, longRPCSlots = 2, 4
	defer func() { shortRPCSlots, longRPCSlots = oldShort, oldLong }()

	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	defer close(release)
	socket := testServer(t, map[string]Handler{
		"short.op": func(ctx context.Context, _ json.RawMessage) (any, error) {
			entered <- struct{}{}
			select {
			case <-release:
				return "ok", nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})

	for i := 0; i < 2; i++ {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = (Client{Socket: socket}).Call(ctx, "short.op", nil, nil)
		}()
	}
	for i := 0; i < 2; i++ {
		<-entered
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := (Client{Socket: socket}).Call(ctx, "short.op", nil, nil)
	var fault *Fault
	if !errors.As(err, &fault) || fault.Code != CodeServerBusy || !fault.Retryable {
		t.Fatalf("expected retryable %s fault when short pool is full, got %v", CodeServerBusy, err)
	}
}

func BenchmarkControlShortRPCUnder32LongPolls(b *testing.B) {
	const activeLongPolls = 32
	entered := make(chan struct{}, activeLongPolls)
	release := make(chan struct{})

	sockDir, err := os.MkdirTemp("/tmp", "fen-ctrl-bench-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "c.sock")
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, sockPath, map[string]Handler{
			"board.wait": func(hctx context.Context, _ json.RawMessage) (any, error) {
				entered <- struct{}{}
				select {
				case <-release:
					return map[string]string{"stamp": "1"}, nil
				case <-hctx.Done():
					return nil, hctx.Err()
				}
			},
			"daemon.ping": func(context.Context, json.RawMessage) (any, error) {
				return "pong", nil
			},
		}, func() { close(ready) })
	}()
	<-ready
	defer func() {
		close(release)
		cancel()
		<-done
	}()

	var lpWG sync.WaitGroup
	for i := 0; i < activeLongPolls; i++ {
		lpWG.Add(1)
		go func() {
			defer lpWG.Done()
			_ = (Client{Socket: sockPath}).Call(ctx, "board.wait", map[string]any{"since": "x", "wait_ms": 20000}, nil)
		}()
	}
	for i := 0; i < activeLongPolls; i++ {
		<-entered
	}

	var failures atomic.Int64
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var pong string
		if err := (Client{Socket: sockPath}).Call(ctx, "daemon.ping", nil, &pong); err != nil {
			failures.Add(1)
		}
	}
	b.StopTimer()
	b.ReportMetric(float64(failures.Load()), "failures")
}
