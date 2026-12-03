package runta

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestResetHTTPConnectionsSwapsTransport(t *testing.T) {
	before := currentAPITransport()
	if before == nil {
		t.Fatal("expected non-nil default API transport")
	}
	if before.HTTP2 == nil || before.HTTP2.SendPingTimeout <= 0 || before.HTTP2.PingTimeout <= 0 {
		t.Fatalf("expected HTTP/2 health ping timeouts configured, got %+v", before.HTTP2)
	}
	if before.ResponseHeaderTimeout <= 0 {
		t.Fatalf("expected ResponseHeaderTimeout > 0, got %v", before.ResponseHeaderTimeout)
	}
	ResetHTTPConnections()
	after := currentAPITransport()
	if after == nil || after == before {
		t.Fatal("ResetHTTPConnections did not swap shared transport")
	}
}

func TestClientResetsTransportOnHeaderTimeout(t *testing.T) {
	ResetHTTPConnections()
	// Shorten ResponseHeaderTimeout on the current shared transport so a
	// stalled response triggers the automatic transport swap quickly.
	tr := currentAPITransport()
	tr.ResponseHeaderTimeout = 80 * time.Millisecond

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
			// Hold headers past ResponseHeaderTimeout to simulate a dead socket.
			select {
			case <-time.After(500 * time.Millisecond):
			case <-r.Context().Done():
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"user_id":"u1"}}`))
	}))
	defer server.Close()

	client := &Client{Endpoint: server.URL, Token: "tok"}
	if _, err := client.CurrentUser(context.Background()); err == nil {
		t.Fatal("expected first call to fail on ResponseHeaderTimeout")
	}
	if currentAPITransport() == tr {
		t.Fatal("expected shared transport to be swapped after transport timeout")
	}

	user, err := client.CurrentUser(context.Background())
	if err != nil {
		t.Fatalf("expected second call on fresh transport to succeed, got %v", err)
	}
	if user != "u1" {
		t.Fatalf("unexpected user %q", user)
	}
}
