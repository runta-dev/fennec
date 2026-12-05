package launcher

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSharedConnectionCoalescesInitializationAndReconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	var healthy atomic.Bool
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	manager := &SharedConnection{ctx: ctx, control: "private-socket", initialize: func(context.Context) error {
		calls.Add(1)
		entered <- struct{}{}
		<-release
		healthy.Store(true)
		return nil
	}, check: func(context.Context) error {
		if healthy.Load() {
			return nil
		}
		return errors.New("disconnected")
	}}
	var workers sync.WaitGroup
	for index := 0; index < 8; index++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			path, err := manager.Get(ctx)
			if err != nil || path != "private-socket" {
				t.Error(path, err)
			}
		}()
	}
	<-entered
	close(release)
	workers.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate initialization", calls.Load())
	}
	healthy.Store(false)
	if _, err := manager.Get(ctx); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatal("dead connection not rebuilt", calls.Load())
	}
}

func TestSharedConnectionCallerCancellationDoesNotCancelOtherWaiters(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	manager := &SharedConnection{ctx: ctx, control: "private-socket", initialize: func(ctx context.Context) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}, check: func(context.Context) error { return nil }}
	caller, stopCaller := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() { _, err := manager.Get(caller); result <- err }()
	<-entered
	stopCaller()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	close(release)
	if _, err := manager.Get(ctx); err != nil {
		t.Fatal("one canceled caller stopped shared initialization", err)
	}
}

func TestSharedConnectionShutdownWaitsForCleanup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	entered := make(chan struct{})
	cleaned := make(chan struct{})
	manager := &SharedConnection{ctx: ctx, initialize: func(ctx context.Context) error { close(entered); <-ctx.Done(); return ctx.Err() }, check: func(context.Context) error { return errors.New("not connected") }, stop: func() { close(cleaned) }}
	done := manager.Start()
	<-entered
	cancel()
	<-done
	select {
	case <-cleaned:
	default:
		t.Fatal("shutdown returned before master cleanup")
	}
}

func TestSharedConnectionExponentialBackoffAndWakeRetry(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	oldBase, oldMax, oldJitter := sharedReconnectBackoffBase, sharedReconnectBackoffMax, sharedReconnectJitter
	sharedReconnectBackoffBase = 40 * time.Millisecond
	sharedReconnectBackoffMax = 120 * time.Millisecond
	sharedReconnectJitter = func(d time.Duration) time.Duration { return d }
	t.Cleanup(func() {
		sharedReconnectBackoffBase, sharedReconnectBackoffMax, sharedReconnectJitter = oldBase, oldMax, oldJitter
	})

	if got := sharedBackoffDelay(1); got != 40*time.Millisecond {
		t.Fatalf("delay(1) = %v, want 40ms", got)
	}
	if got := sharedBackoffDelay(2); got != 80*time.Millisecond {
		t.Fatalf("delay(2) = %v, want 80ms", got)
	}
	if got := sharedBackoffDelay(4); got != 120*time.Millisecond {
		t.Fatalf("delay(4) = %v, want 120ms cap", got)
	}

	var calls atomic.Int32
	var changedMu sync.Mutex
	changed := make(chan struct{})
	failErr := errors.New("guest unreachable")
	manager := &SharedConnection{
		ctx:     ctx,
		control: "private-socket",
		Changes: func() <-chan struct{} {
			changedMu.Lock()
			defer changedMu.Unlock()
			return changed
		},
		initialize: func(context.Context) error {
			calls.Add(1)
			return failErr
		},
		check: func(context.Context) error { return errors.New("disconnected") },
		stop:  func() {},
	}

	if _, err := manager.Get(ctx); !errors.Is(err, failErr) {
		t.Fatalf("first Get: %v", err)
	}
	for i := 0; i < 4; i++ {
		if _, err := manager.Get(ctx); !errors.Is(err, failErr) {
			t.Fatalf("cooldown Get #%d: %v", i, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("backoff did not suppress retries: calls=%d, want 1", calls.Load())
	}

	// Simulate network recovery / wake event: one immediate retry is allowed.
	changedMu.Lock()
	close(changed)
	changed = make(chan struct{})
	changedMu.Unlock()

	if _, err := manager.Get(ctx); !errors.Is(err, failErr) {
		t.Fatalf("wake Get: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("wake did not allow immediate retry: calls=%d, want 2", calls.Load())
	}
}
