package runta

import (
	"context"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"fennec/internal/proptest"
)

// A request that dies on its connection makes the next request dial afresh
// even while another warm connection is pooled, while answered requests,
// HTTP errors and cancelled requests keep the warm connections.
func TestPropertyDeadConnectionsReplaceTheSharedTransport(t *testing.T) {
	const (
		ok = iota
		dead
		status
		cancelled
		pair
	)
	var mode, dials atomic.Int32
	var paired sync.WaitGroup
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case dead:
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_, _ = conn.Write([]byte("garbage\r\n\r\n"))
				conn.Close()
			}
			return
		case status:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		case pair:
			paired.Done()
			paired.Wait()
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"user_id":"u1"}}`))
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			dials.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	client := &Client{Endpoint: server.URL, Token: "tok"}
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		ResetHTTPConnections()
		for range 1 + r.Intn(8) {
			mode.Store(pair)
			paired.Add(2)
			var warm sync.WaitGroup
			for range 2 {
				warm.Go(func() { _, _ = client.CurrentUser(context.Background()) })
			}
			warm.Wait()
			outcome := proptest.Pick(r, ok, ok, dead, status, cancelled)
			mode.Store(int32(outcome))
			ctx, cancel := context.WithCancel(context.Background())
			if outcome == cancelled {
				cancel()
			}
			_, err := client.CurrentUser(ctx)
			cancel()
			if (err == nil) != (outcome == ok) {
				t.Fatalf("outcome %d: error %v", outcome, err)
			}
			mode.Store(ok)
			before := dials.Load()
			if _, err := client.CurrentUser(context.Background()); err != nil {
				t.Fatalf("request after outcome %d: %v", outcome, err)
			}
			if dialed := dials.Load() > before; dialed != (outcome == dead) {
				t.Fatalf("outcome %d (error %v): next request dialed a new connection=%v", outcome, err, dialed)
			}
		}
	})
}
