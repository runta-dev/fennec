package account

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppleCancellationExpiryAndProviderFailure(t *testing.T) {
	for _, scenario := range []string{"cancel", "expired", "provider-rejected", "deletion-pending"} {
		t.Run(scenario, func(t *testing.T) {
			var registered atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/auth/oauth/start":
					ioJSON(w, `{"data":{"attempt_id":"apple-attempt"}}`)
				case "/auth/v1/token":
					if scenario == "provider-rejected" {
						http.Error(w, "private-provider-error", http.StatusBadRequest)
						return
					}
					ioJSON(w, `{"access_token":"verified-session"}`)
				case "/v1/auth/session":
					registered.Add(1)
					w.WriteHeader(http.StatusForbidden)
					ioJSON(w, `{"error":{"code":"account_deletion_pending"}}`)
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := New(ctx, &memoryCredentials{}, server.URL)
			manager.http = server.Client()
			config := NativeOAuthConfig{AuthURL: server.URL, BackendURL: server.URL, PublishableKey: "sb_publishable_test"}
			state, err := manager.LoginNative("apple", config)
			if err != nil {
				t.Fatal(err)
			}
			oldNonce := manager.AppleNonce(state.Epoch)
			switch scenario {
			case "cancel":
				if err := manager.CancelAuthorization(ctx); err != nil {
					t.Fatal(err)
				}
			case "expired":
				manager.mu.Lock()
				manager.native.expires = time.Now().Add(-time.Second)
				manager.mu.Unlock()
			}
			accepted := manager.CompleteApple("apple-token", state.Epoch)
			if scenario == "cancel" || scenario == "expired" {
				if accepted || manager.AppleNonce(state.Epoch) != "" {
					t.Fatal("stale Apple authorization accepted")
				}
				if scenario == "cancel" {
					next, err := manager.LoginNative("apple", config)
					if err != nil || next.Epoch == state.Epoch || manager.AppleNonce(next.Epoch) == oldNonce {
						t.Fatal("retry reused Apple challenge")
					}
				}
				return
			}
			if !accepted {
				t.Fatal("current Apple callback rejected")
			}
			state = waitNative(t, manager, func(state Snapshot) bool { return state.Error != "" })
			if scenario == "provider-rejected" && (state.Error != "authorization_failed" || registered.Load() != 0 || state.Detail != "") {
				t.Fatal("unverified session registered or provider secret exposed")
			}
			if scenario == "deletion-pending" && state.Error != "account_deletion_pending" {
				t.Fatal("pending deletion bypassed")
			}
		})
	}
}
