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
