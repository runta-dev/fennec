package runta

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type retryTestTransport func(*http.Request) (*http.Response, error)

func (f retryTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func retryTestResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestDiscoveryReadRetryScopeAndLimit(t *testing.T) {
	for _, tc := range []struct {
		name, method        string
		enabled, persistent bool
		calls               int
	}{
		{"read recovers", "GET", true, false, 2},
		{"read stops after retry", "GET", true, true, 2},
		{"ordinary read", "GET", false, false, 1},
		{"write", "POST", true, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := Client{Endpoint: "https://example.invalid", HTTP: &http.Client{Transport: retryTestTransport(func(*http.Request) (*http.Response, error) {
				calls++
				if calls == 1 || tc.persistent {
					return nil, io.ErrUnexpectedEOF
				}
				return retryTestResponse(`{"data":{}}`), nil
			})}}
			ctx := context.Background()
			if tc.enabled {
				ctx = WithReadRetry(ctx)
			}
			err := c.request(ctx, tc.method, "/v2/me", nil, "", nil)
			if calls != tc.calls || (err == nil) != (tc.enabled && tc.method == "GET" && !tc.persistent) {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
		})
	}
}

func TestDiscoveryRetrySharesHTTPBudget(t *testing.T) {
	calls := 0
	c := Client{Endpoint: "https://example.invalid", HTTP: &http.Client{Timeout: 20 * time.Millisecond, Transport: retryTestTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, io.ErrUnexpectedEOF
	})}}
	err := c.request(WithReadRetry(context.Background()), "GET", "/v2/me", nil, "", nil)
	if !errors.Is(err, context.DeadlineExceeded) || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestWaitReadyPreservesStateAcrossReadFailure(t *testing.T) {
	for _, recover := range []bool{false, true} {
		calls, emitted := 0, 0
		ctx, cancel := context.WithCancel(context.Background())
		c := Client{Endpoint: "https://example.invalid", PollInterval: time.Millisecond, HTTP: &http.Client{Transport: retryTestTransport(func(*http.Request) (*http.Response, error) {
			calls++
			switch calls {
			case 1:
				return retryTestResponse(`{"data":{"id":"r","status":"creating","ssh_enabled":true}}`), nil
			case 2:
				return nil, io.ErrUnexpectedEOF
			default:
				if recover {
					return retryTestResponse(`{"data":{"id":"r","status":"running","ssh_enabled":true}}`), nil
				}
				cancel()
				return nil, context.Canceled
			}
		})}}
		err := c.WaitReady(ctx, "r", func(Runtime) { emitted++ })
		cancel()
		if recover {
			if err != nil || emitted != 2 {
				t.Fatalf("emitted=%d err=%v", emitted, err)
			}
		} else {
			var waitErr *ReadyWaitError
			if !errors.As(err, &waitErr) || !errors.Is(err, context.Canceled) || waitErr.Last == nil || waitErr.Last.Status != "creating" || emitted != 1 {
				t.Fatalf("emitted=%d err=%+v", emitted, err)
			}
		}
	}
}
