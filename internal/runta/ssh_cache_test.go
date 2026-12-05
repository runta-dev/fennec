package runta

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestPrepareOwnedSSHCachesIdentityAndKeys(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey)))

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch {
		case r.Method == "GET" && r.URL.Path == "/v2/me":
			fmt.Fprint(w, `{"data":{"user_id":"mine"}}`)
		case r.Method == "GET" && r.URL.Path == "/v2/runtimes/r1":
			fmt.Fprint(w, `{"data":{"id":"r1","owner_user_id":"mine","revision":3,"status":"running","environment_variables":{"FENNEC_PURPOSE":"shared-v1"}}}`)
		case r.Method == "GET" && r.URL.Path == "/v2/ssh-host-key":
			fmt.Fprintf(w, `{"data":{"public_key":%q}}`, host)
		case r.Method == "POST" && r.URL.Path == "/v2/ssh-keys":
			fmt.Fprint(w, `{"data":{"id":"k1"}}`)
		case r.Method == "PUT":
			fmt.Fprint(w, `{}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	client := Client{Endpoint: server.URL, Token: "tok-cache-test"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if _, err := client.PrepareOwnedSSH(ctx, "r1", dir); err != nil {
		t.Fatalf("first PrepareOwnedSSH failed: %v", err)
	}
	firstCount := requests.Load()
	if firstCount == 0 {
		t.Fatal("expected initial PrepareOwnedSSH to query Runta API")
	}

	// Subsequent calls must reuse cached keys, host key, and identity without API calls.
	for i := 0; i < 3; i++ {
		if _, err := client.PrepareOwnedSSH(ctx, "r1", dir); err != nil {
			t.Fatalf("cached PrepareOwnedSSH #%d failed: %v", i, err)
		}
	}
	if got := requests.Load(); got != firstCount {
		t.Fatalf("expected 0 extra API requests on cache hit, got %d (initial %d)", got-firstCount, firstCount)
	}

	// Explicit invalidation forces a fresh fetch on the next call.
	client.InvalidateSSHCache("r1", dir)
	if _, err := client.PrepareOwnedSSH(ctx, "r1", dir); err != nil {
		t.Fatalf("PrepareOwnedSSH after invalidate failed: %v", err)
	}
	if got := requests.Load(); got <= firstCount {
		t.Fatalf("expected fresh API requests after invalidation, got total=%d initial=%d", got, firstCount)
	}
}

func TestConnectCachedSSHOnlyRefreshesOnAuthError(t *testing.T) {
	verified := testSSHConfig(t)
	fresh := testSSHConfig(t)

	t.Run("non-auth error keeps cache and skips refresh", func(t *testing.T) {
		var refreshes, dials atomic.Int32
		networkErr := errors.New("dial tcp 198.51.100.1:22: i/o timeout")
		got, err := connectCachedSSH(context.Background(), verified, func(context.Context) (*SSHConnectionConfig, error) {
			refreshes.Add(1)
			return fresh, nil
		}, func(context.Context, *SSHConnectionConfig) (*ssh.Client, error) {
			dials.Add(1)
			return nil, networkErr
		})
		if got != nil || !errors.Is(err, networkErr) {
			t.Fatalf("got=(%v, %v), want network error", got, err)
		}
		if refreshes.Load() != 0 || dials.Load() != 1 {
			t.Fatalf("refreshes=%d dials=%d, want 0 and 1", refreshes.Load(), dials.Load())
		}
	})

	for _, msg := range []string{
		"ssh: handshake failed: ssh: unable to authenticate, attempted methods [none publickey], no supported methods remain",
		"ssh: handshake failed: ssh: host key mismatch",
		"Permission denied (publickey)",
	} {
		t.Run(msg, func(t *testing.T) {
			var refreshes, dials atomic.Int32
			expectedClient := &ssh.Client{Conn: &trackedSSHConn{}}
			got, err := connectCachedSSH(context.Background(), verified, func(context.Context) (*SSHConnectionConfig, error) {
				refreshes.Add(1)
				return fresh, nil
			}, func(_ context.Context, cfg *SSHConnectionConfig) (*ssh.Client, error) {
				if dials.Add(1) == 1 {
					return nil, errors.New(msg)
				}
				if cfg != fresh {
					t.Error("expected refreshed SSH config on retry")
				}
				return expectedClient, nil
			})
			if err != nil || got != expectedClient {
				t.Fatalf("got=(%v, %v), want refreshed client", got, err)
			}
			if refreshes.Load() != 1 || dials.Load() != 2 {
				t.Fatalf("refreshes=%d dials=%d, want 1 and 2", refreshes.Load(), dials.Load())
			}
		})
	}
}

func TestConnectResolvedReusesCacheAndRefreshesOnlyOnAuthError(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	host := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(hostKey)))

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch {
		case r.Method == "GET" && r.URL.Path == "/v2/ssh-host-key":
			fmt.Fprintf(w, `{"data":{"public_key":%q}}`, host)
		case r.Method == "POST" && r.URL.Path == "/v2/ssh-keys":
			fmt.Fprint(w, `{"data":{"id":"k1"}}`)
		case r.Method == "GET" && r.URL.Path == "/v2/runtimes/r1":
			fmt.Fprint(w, `{"data":{"id":"r1","revision":1}}`)
		case r.Method == "PUT":
			fmt.Fprint(w, `{}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	defer server.Close()

	dir := t.TempDir()
	client := Client{Endpoint: server.URL, Token: "tok-resolved-cache-test"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	resolve := func(context.Context) (string, error) { return "r1", nil }
	okDial := func(context.Context, *SSHConnectionConfig) (*ssh.Client, error) {
		return &ssh.Client{Conn: &trackedSSHConn{}}, nil
	}

	// First ConnectResolved populates verifiedSSHCache via Runta API.
	if _, err := client.connectResolvedWithDialer(ctx, "r1", dir, resolve, okDial); err != nil {
		t.Fatalf("first ConnectResolved failed: %v", err)
	}
	firstCount := requests.Load()
	if firstCount == 0 {
		t.Fatal("expected initial ConnectResolved to query Runta API")
	}

	// Second ConnectResolved must reuse verifiedSSHCache with 0 Runta SSH API requests.
	if _, err := client.connectResolvedWithDialer(ctx, "r1", dir, resolve, okDial); err != nil {
		t.Fatalf("cached ConnectResolved failed: %v", err)
	}
	if got := requests.Load(); got != firstCount {
		t.Fatalf("expected 0 extra API requests on ConnectResolved cache hit, got %d", got-firstCount)
	}

	// Non-auth dial failure must NOT invalidate cache or re-query Runta.
	netErr := errors.New("dial tcp 198.51.100.1:22: i/o timeout")
	if _, err := client.connectResolvedWithDialer(ctx, "r1", dir, resolve, func(context.Context, *SSHConnectionConfig) (*ssh.Client, error) {
		return nil, netErr
	}); !errors.Is(err, netErr) {
		t.Fatalf("expected network error, got %v", err)
	}
	if got := requests.Load(); got != firstCount {
		t.Fatalf("expected 0 API requests on non-auth dial failure, got %d", got-firstCount)
	}

	// Auth failure must invalidate cache, re-fetch from Runta, and retry dial.
	var dialAttempts atomic.Int32
	if _, err := client.connectResolvedWithDialer(ctx, "r1", dir, resolve, func(context.Context, *SSHConnectionConfig) (*ssh.Client, error) {
		if dialAttempts.Add(1) <= 2 {
			return nil, errors.New("ssh: handshake failed: ssh: unable to authenticate")
		}
		return &ssh.Client{Conn: &trackedSSHConn{}}, nil
	}); err != nil {
		t.Fatalf("ConnectResolved auth refresh failed: %v", err)
	}
	if got := requests.Load(); got <= firstCount {
		t.Fatalf("expected Runta API refresh after SSH auth failure, got total=%d initial=%d", got, firstCount)
	}
}
