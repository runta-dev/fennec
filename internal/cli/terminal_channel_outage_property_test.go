package cli

import (
	"context"
	"errors"
	"math/rand"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/connectivity"
	"fennec/internal/proptest"

	"golang.org/x/crypto/ssh"
)

// Going offline as a reconnect starts, after any number of online route
// changes, cancels that reconnect at once instead of leaving it to time out.
func TestPropertyReconnectOfflineCancelsAtAnyPoint(t *testing.T) {
	oldGrace := reconnectChangeGrace
	reconnectChangeGrace = 10 * time.Second
	t.Cleanup(func() { reconnectChangeGrace = oldGrace })
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var online atomic.Bool
		online.Store(true)
		network := connectivity.NewMonitor(online.Load, time.Hour)
		network.Start(ctx)
		routeChanges := r.Intn(4)
		channel := &terminalChannel{
			ctx:     ctx,
			network: network,
			connect: func(op context.Context) (*ssh.Client, error) {
				for range routeChanges {
					network.NotifyPathChange()
				}
				online.Store(false)
				network.Refresh()
				<-op.Done()
				return nil, op.Err()
			},
		}
		result := make(chan error, 1)
		go func() {
			_, err := channel.get(ctx)
			result <- err
		}()
		select {
		case err := <-result:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("after %d route changes: %v, want context.Canceled", routeChanges, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("after %d route changes the offline transition left the reconnect running", routeChanges)
		}
	})
}

// The channel reports its computer unreachable only after it has gone
// unreachableAfter without a usable connection while the Mac is online.
func TestPropertyConnectionStatusUnreachableOnlyAfterPersistentOutage(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		now := time.Now()
		want := proptest.Pick(r, "offline", "connecting", "unreachable", "session_unavailable")
		channel := &terminalChannel{
			connectionFailed: r.Intn(2) == 0,
			downSince:        now.Add(-unreachableAfter - time.Duration(r.Int63n(int64(3*unreachableAfter)))),
			err:              errors.New(proptest.Word(r, 10)),
		}
		online := want != "offline"
		if !online || r.Intn(2) == 0 {
			channel.network = connectivity.NewMonitor(func() bool { return online }, time.Hour)
			channel.network.Refresh()
		}
		switch want {
		case "connecting":
			switch r.Intn(3) {
			case 0:
				channel.downSince = time.Time{}
			case 1:
				channel.downSince = now.Add(-time.Duration(r.Int63n(int64(unreachableAfter))))
			default:
				channel.err = nil
			}
		case "unreachable":
			channel.connectionFailed = true
		case "session_unavailable":
			channel.connectionFailed = false
		}
		if got := channel.connectionStatus(now); got != want {
			t.Fatalf("down since %v, err %v, connection failed %v: %s, want %s", now.Sub(channel.downSince), channel.err, channel.connectionFailed, got, want)
		}
	})
}
