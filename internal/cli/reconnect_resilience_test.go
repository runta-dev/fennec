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

func TestOnlineRouteChangeBurstDoesNotStarveReconnect(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	oldGrace := reconnectChangeGrace
	reconnectChangeGrace = 400 * time.Millisecond
	t.Cleanup(func() { reconnectChangeGrace = oldGrace })

	network := connectivity.NewMonitor(func() bool { return true }, time.Hour)
	network.Start(ctx)

	var attempts atomic.Int32
	connectStarted := make(chan struct{}, 1)
	errDone := errors.New("reached end of connect")
	channel := &terminalChannel{
		ctx:     ctx,
		network: network,
		connect: func(op context.Context) (*ssh.Client, error) {
			attempts.Add(1)
			select {
			case connectStarted <- struct{}{}:
			default:
			}
			select {
			case <-time.After(150 * time.Millisecond):
				return nil, errDone
			case <-op.Done():
				return nil, op.Err()
			}
		},
	}

	result := make(chan error, 1)
	go func() {
		_, err := channel.get(ctx)
		result <- err
	}()
	<-connectStarted

	// Simulate macOS AF_ROUTE / RTM_IFINFO firing repeatedly while still online
	// (FEN-726). Before the fix, the first event canceled connect immediately.
	for i := 0; i < 6; i++ {
		time.Sleep(15 * time.Millisecond)
		network.NotifyPathChange()
	}

	select {
	case err := <-result:
		if !errors.Is(err, errDone) {
			t.Fatalf("expected connect to finish despite online route-change burst, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for reconnect")
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 connect attempt, got %d", got)
	}
}

func TestStuckReconnectCancelsAfterGraceOnOnlineRouteChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	oldGrace := reconnectChangeGrace
	reconnectChangeGrace = 50 * time.Millisecond
	t.Cleanup(func() { reconnectChangeGrace = oldGrace })

	network := connectivity.NewMonitor(func() bool { return true }, time.Hour)
	network.Start(ctx)

	started := make(chan struct{}, 1)
	channel := &terminalChannel{
		ctx:     ctx,
		network: network,
		connect: func(op context.Context) (*ssh.Client, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-op.Done()
			return nil, op.Err()
		},
	}

	result := make(chan error, 1)
	go func() {
		_, err := channel.get(ctx)
		result <- err
	}()
	<-started

	time.Sleep(80 * time.Millisecond)
	network.NotifyPathChange()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled after grace window on route change, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stuck reconnect was not canceled after grace window on route change")
	}
}

func TestOfflineDuringReconnectCancelsImmediately(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	oldGrace := reconnectChangeGrace
	reconnectChangeGrace = 10 * time.Second
	t.Cleanup(func() { reconnectChangeGrace = oldGrace })

	var online atomic.Bool
	online.Store(true)
	network := connectivity.NewMonitor(online.Load, time.Hour)
	network.Start(ctx)

	started := make(chan struct{}, 1)
	channel := &terminalChannel{
		ctx:     ctx,
		network: network,
		connect: func(op context.Context) (*ssh.Client, error) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-op.Done()
			return nil, op.Err()
		},
	}

	result := make(chan error, 1)
	go func() {
		_, err := channel.get(ctx)
		result <- err
	}()
	<-started

	online.Store(false)
	network.Refresh()

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled on offline transition, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("offline transition did not cancel in-flight reconnect immediately")
	}
}
