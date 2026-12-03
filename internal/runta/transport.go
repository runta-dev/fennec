package runta

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"
)

var (
	sharedTransportMu sync.RWMutex
	sharedTransport   = newAPITransport()
)

func newAPITransport() *http.Transport {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.DialContext = (&net.Dialer{
		Timeout:   8 * time.Second,
		KeepAlive: 15 * time.Second,
	}).DialContext
	base.TLSHandshakeTimeout = 8 * time.Second
	base.ResponseHeaderTimeout = 10 * time.Second
	base.IdleConnTimeout = 60 * time.Second
	base.ForceAttemptHTTP2 = true
	base.HTTP2 = &http.HTTP2Config{
		SendPingTimeout:  10 * time.Second,
		PingTimeout:      5 * time.Second,
		WriteByteTimeout: 5 * time.Second,
	}
	return base
}

func currentAPITransport() *http.Transport {
	sharedTransportMu.RLock()
	tr := sharedTransport
	sharedTransportMu.RUnlock()
	return tr
}

// ResetHTTPConnections replaces the shared Runta API transport so subsequent
// requests open fresh TCP/TLS/HTTP2 connections instead of reusing sockets
// stranded by a network switch, Wi-Fi roam, or sleep/wake cycle (FEN-726).
func ResetHTTPConnections() {
	sharedTransportMu.Lock()
	old := sharedTransport
	sharedTransport = newAPITransport()
	sharedTransportMu.Unlock()
	if old != nil {
		old.CloseIdleConnections()
	}
}

func resetAPITransportIfSame(tr *http.Transport) {
	if tr == nil {
		return
	}
	sharedTransportMu.Lock()
	if sharedTransport != tr {
		sharedTransportMu.Unlock()
		return
	}
	sharedTransport = newAPITransport()
	sharedTransportMu.Unlock()
	tr.CloseIdleConnections()
}

func isTransportFailure(ctx context.Context, err error) bool {
	if err == nil || ctx.Err() != nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded)
}
