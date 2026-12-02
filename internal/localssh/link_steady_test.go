package localssh

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/connectivity"
)

// FEN-468: a stable link is probed every linkSteadyInterval, not every 2 s,
// and a network change probes it at once.
func TestStableLinkProbesRarelyAndOnNetworkChanges(t *testing.T) {
	previous, steady := linkProbeInterval, linkSteadyInterval
	linkProbeInterval, linkSteadyInterval = 10*time.Millisecond, time.Hour
	defer func() { linkProbeInterval, linkSteadyInterval = previous, steady }()
	var online atomic.Bool
	online.Store(true)
	network := connectivity.NewMonitor(online.Load, time.Hour)
	var calls atomic.Int32
	config := LinkConfig{Network: network, Health: func(context.Context, LinkHealth) error {
		calls.Add(1)
		return nil
	}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { monitorLink(ctx, config, "aabbccdd", "Mac.local", func(string, string) {}); close(done) }()
	// The intervals are restored only after the monitor has stopped.
	defer func() { cancel(); <-done }()
	time.Sleep(onlineStableWindow + 300*time.Millisecond)
	settled := calls.Load()
	if settled < 10 {
		t.Fatalf("probed %d times before the link was stable", settled)
	}
	time.Sleep(500 * time.Millisecond)
	if n := calls.Load(); n > settled+1 {
		t.Fatalf("a stable link was probed %d more times in 0.5 s", n-settled)
	}
	n := calls.Load()
	online.Store(false)
	network.Refresh()
	deadline := time.Now().Add(2 * time.Second)
	for calls.Load() == n {
		if time.Now().After(deadline) {
			t.Fatal("a network change didn't probe the link")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
