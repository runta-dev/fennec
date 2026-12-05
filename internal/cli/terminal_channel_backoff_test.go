package cli

import (
	"context"
	"errors"
	"fennec/internal/connectivity"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestTerminalChannelBackoffSuppressesStormAndRetriesOnWake(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	oldBase, oldMax, oldJitter := channelReconnectBackoffBase, channelReconnectBackoffMax, channelReconnectJitter
	channelReconnectBackoffBase = 40 * time.Millisecond
	channelReconnectBackoffMax = 120 * time.Millisecond
	channelReconnectJitter = func(d time.Duration) time.Duration { return d }
	t.Cleanup(func() {
		channelReconnectBackoffBase, channelReconnectBackoffMax, channelReconnectJitter = oldBase, oldMax, oldJitter
	})

	// Verify exponential growth and cap.
	if got := channelBackoffDelay(1); got != 40*time.Millisecond {
		t.Fatalf("delay(1) = %v, want 40ms", got)
	}
	if got := channelBackoffDelay(2); got != 80*time.Millisecond {
		t.Fatalf("delay(2) = %v, want 80ms", got)
	}
	if got := channelBackoffDelay(3); got != 120*time.Millisecond {
		t.Fatalf("delay(3) = %v, want 120ms cap", got)
	}
	if got := channelBackoffDelay(10); got != 120*time.Millisecond {
		t.Fatalf("delay(10) = %v, want 120ms cap", got)
	}

	var online atomic.Bool
	online.Store(true)
	network := connectivity.NewMonitor(online.Load, time.Hour)
	network.Start(ctx)

	var attempts atomic.Int32
	guestErr := errors.New("dial tcp: connection refused")
	channel := &terminalChannel{
		ctx:     ctx,
		network: network,
		connect: func(context.Context) (*ssh.Client, error) {
			attempts.Add(1)
			return nil, guestErr
		},
	}

	// First failed attempt enters backoff.
	if _, err := channel.get(ctx); !errors.Is(err, guestErr) {
		t.Fatalf("first get: %v", err)
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts=%d, want 1", attempts.Load())
	}

	// Rapid callers (such as board_replication) during backoff must not trigger new dials.
	for i := 0; i < 5; i++ {
		if _, err := channel.get(ctx); !errors.Is(err, guestErr) {
			t.Fatalf("cooldown get #%d: %v", i, err)
		}
	}
	if attempts.Load() != 1 {
		t.Fatalf("backoff did not suppress storm: attempts=%d, want 1", attempts.Load())
	}

	// Simulate Runta running but guest unreachable past unreachableAfter: status reports unreachable.
	channel.mu.Lock()
	channel.downSince = time.Now().Add(-unreachableAfter - time.Second)
	channel.mu.Unlock()
	if status := channel.connectionStatus(time.Now()); status != "unreachable" {
		t.Fatalf("connectionStatus = %q, want unreachable", status)
	}

	// Network recovery / wake event allows one immediate retry.
	network.NotifyPathChange()
	if _, err := channel.get(ctx); !errors.Is(err, guestErr) {
		t.Fatalf("wake get: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("wake did not trigger immediate retry: attempts=%d, want 2", attempts.Load())
	}

	// Immediately after the wake retry fails, backoff suppresses further rapid calls.
	if _, err := channel.get(ctx); !errors.Is(err, guestErr) {
		t.Fatalf("post-wake cooldown get: %v", err)
	}
	if attempts.Load() != 2 {
		t.Fatalf("post-wake cooldown bypassed: attempts=%d, want 2", attempts.Load())
	}
}
