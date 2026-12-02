package account

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const appleEmailToken = "header.eyJlbWFpbCI6InRlc3RAZXhhbXBsZS5jb20ifQ.signature"

func TestAppleMissingTokenEmailNeverStartsExchange(t *testing.T) {
	for _, payload := range []string{`{}`, `{"email":null}`, `{"email":""}`, `{"email":"  "}`, `{"email":true}`, `invalid-json`} {
		t.Run(payload, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				requests.Add(1)
				response.WriteHeader(http.StatusInternalServerError)
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := New(ctx, &memoryCredentials{}, server.URL)
			manager.http = server.Client()
			state, err := manager.LoginNative("apple", NativeOAuthConfig{AuthURL: server.URL, BackendURL: server.URL, PublishableKey: "sb_publishable_test"})
			if err != nil {
				t.Fatal(err)
			}
			token := "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
			if !manager.CompleteApple(token, state.Epoch) {
				t.Fatal("callback refused")
			}
			state = waitNative(t, manager, func(snapshot Snapshot) bool { return snapshot.Status != "authorizing" })
			if state.Error != "apple_email_required" || requests.Load() != 0 || state.URL != "" {
				t.Fatalf("unsafe missing-email handling: %+v, requests=%d", state, requests.Load())
			}
			if strings.Contains(state.Detail, token) || !strings.Contains(state.Detail, "code=email_required") {
				t.Fatal("unsafe diagnostic")
			}
		})
	}
}

func TestAppleEmailGateAcceptsReturningAndRelayClaims(t *testing.T) {
	for _, payload := range []string{`{"email":"returning@example.com"}`, `{"email":"relay@privaterelay.appleid.com","is_private_email":true}`} {
		token := "header." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".signature"
		if !appleTokenHasEmail(token) {
			t.Fatal("email claim rejected without credential profile data")
		}
	}
	for _, token := range []string{"malformed", "header.!invalid.signature", strings.Repeat("x", 16385)} {
		if appleTokenHasEmail(token) {
			t.Fatal("malformed token accepted")
		}
	}
}

func TestAppleWithoutEmailUsesFreshBrowserPKCE(t *testing.T) {
	var challenge string
	var registered, revoked atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/v1/auth/oauth/start":
			ioJSON(response, `{"data":{"attempt_id":"attempt"}}`)
		case "/auth/v1/token":
			if request.URL.Query().Get("grant_type") == "id_token" {
				ioJSON(response, `{"access_token":"incomplete-session","user":{"email":""}}`)
				return
			}
			var body map[string]string
			json.NewDecoder(request.Body).Decode(&body)
			digest := sha256.Sum256([]byte(body["code_verifier"]))
			if request.URL.Query().Get("grant_type") != "pkce" || body["auth_code"] != "web-code" || base64.RawURLEncoding.EncodeToString(digest[:]) != challenge {
				t.Error("browser fallback is not bound to its own verifier")
			}
			ioJSON(response, `{"access_token":"web-session"}`)
		case "/auth/v1/logout":
			if request.URL.Query().Get("scope") != "local" || request.Header.Get("Authorization") != "Bearer incomplete-session" {
				t.Error("wrong session cleanup")
			}
			revoked.Add(1)
			response.WriteHeader(http.StatusNoContent)
		case "/v1/auth/session":
			if request.Header.Get("Authorization") != "Bearer web-session" {
				t.Error("email-less native session reached Runta")
			}
			registered.Add(1)
			ioJSON(response, `{}`)
		case "/v1/organizations":
			ioJSON(response, `{"data":[{"id":"org"}]}`)
		case "/v1/organizations/org/api-keys":
			if request.Method == "GET" {
				ioJSON(response, `{"data":[]}`)
			} else {
				ioJSON(response, `{"data":{"plaintext_key":"device-key","api_key":{"id":"key-id"}}}`)
			}
		default:
			t.Errorf("unexpected path %s", request.URL.Path)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := New(ctx, &memoryCredentials{}, server.URL)
	manager.http = server.Client()
	state, err := manager.LoginNative("apple", NativeOAuthConfig{AuthURL: server.URL, BackendURL: server.URL, PublishableKey: "sb_publishable_test"})
	if err != nil {
		t.Fatal(err)
	}
	if !manager.CompleteApple(appleEmailToken, state.Epoch) {
		t.Fatal("native callback refused")
	}
	state = waitNative(t, manager, func(snapshot Snapshot) bool { return snapshot.URL != "" })
	authorize, err := url.Parse(state.URL)
	if err != nil {
		t.Fatal(err)
	}
	challenge = authorize.Query().Get("code_challenge")
	if authorize.Query().Get("provider") != "apple" || authorize.Query().Get("redirect_to") != NativeCallbackURL || len(challenge) != 43 || manager.AppleNonce(state.Epoch) != "" || manager.CompleteApple("stale-native-token", state.Epoch) || registered.Load() != 0 || revoked.Load() != 1 {
		t.Fatal("unsafe browser handoff")
	}
	if !manager.CompleteNative(NativeCallbackURL+"?code=web-code", state.Epoch) {
		t.Fatal("browser callback refused")
	}
	state = waitNative(t, manager, func(snapshot Snapshot) bool { return snapshot.Status != "authorizing" })
	if state.Status != "authorized" || registered.Load() != 1 {
		t.Fatalf("fallback failed: %+v", state)
	}
}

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
					ioJSON(w, `{"access_token":"verified-session","user":{"email":"person@example.com"}}`)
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
			accepted := manager.CompleteApple(appleEmailToken, state.Epoch)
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
			if scenario == "provider-rejected" && (state.Error != "authorization_failed" || registered.Load() != 0 || !strings.Contains(state.Detail, "stage=id_token http=400") || strings.Contains(state.Detail, "private-provider-error")) {
				t.Fatal("unverified session registered or provider secret exposed")
			}
			if scenario == "deletion-pending" && state.Error != "account_deletion_pending" {
				t.Fatal("pending deletion bypassed")
			}
		})
	}
}
