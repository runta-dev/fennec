package traffic

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"
	"time"
)

type capacityTransport func(*http.Request) (*http.Response, error)

func (f capacityTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type capacityResponseBody struct{ read chan struct{} }

func (b capacityResponseBody) Read([]byte) (int, error) { close(b.read); return 0, io.EOF }
func (b capacityResponseBody) Close() error             { return nil }

func TestCapacityWaitsForDelayedWriteCompletion(t *testing.T) {
	for _, writeErr := range []error{nil, io.ErrClosedPipe} {
		t.Run(fmtError(writeErr), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			read := make(chan struct{})
			trace := make(chan *httptrace.ClientTrace, 1)
			client := &http.Client{Transport: capacityTransport(func(r *http.Request) (*http.Response, error) {
				trace <- httptrace.ContextClientTrace(r.Context())
				return &http.Response{StatusCode: 204, Header: make(http.Header), Body: capacityResponseBody{read}}, nil
			})}
			done := make(chan error, 1)
			go func() { _, err := uploadCapacity(ctx, client, DefaultCapacityConfig()); done <- err }()
			<-read
			select {
			case err := <-done:
				t.Fatalf("finished before write completion: %v", err)
			case <-time.After(10 * time.Millisecond):
			}
			(<-trace).WroteRequest(httptrace.WroteRequestInfo{Err: writeErr})
			if err := <-done; !errors.Is(err, writeErr) {
				t.Fatalf("got %v, want %v", err, writeErr)
			}
		})
	}
}

func fmtError(err error) string {
	if err == nil {
		return "success"
	}
	return "write_failure"
}

func TestCapacityMissingWriteCompletionHonorsDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	client := &http.Client{Transport: capacityTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 204, Header: make(http.Header), Body: http.NoBody}, nil
	})}
	if _, err := uploadCapacity(ctx, client, DefaultCapacityConfig()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func TestCapacityProxyMeasurementPreservesPreviousBudget(t *testing.T) {
	for _, issuer := range []string{"Runta Egress CA", "runta-egress-gateway-intermediate:worker"} {
		t.Run(issuer, func(t *testing.T) {
			monitor := NewCapacityMonitor()
			monitor.bps = 100000
			monitor.budget = 90000
			applied := false
			monitor.SetTarget(func(Config) error { applied = true; return nil })
			monitor.client = &http.Client{Transport: capacityTransport(func(request *http.Request) (*http.Response, error) {
				httptrace.ContextClientTrace(request.Context()).WroteRequest(httptrace.WroteRequestInfo{})
				return &http.Response{StatusCode: 204, Header: make(http.Header), Body: http.NoBody,
					TLS: &tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Issuer: pkix.Name{CommonName: issuer}}}}}, nil
			})}
			if _, err := monitor.Detect(context.Background(), DefaultCapacityConfig()); err == nil || !strings.Contains(err.Error(), "HTTPS egress proxy") {
				t.Fatalf("intercepted measurement accepted: %v", err)
			}
			if applied || monitor.Detected() != 100000 || monitor.budget != 90000 {
				t.Fatal("unrelated path changed the SSH budget")
			}
		})
	}
}
