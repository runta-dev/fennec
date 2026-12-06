package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"fennec/internal/proptest"
)

type propertySaveCredentials struct {
	memoryCredentials
	writes    int
	failures  int
	deadlines []time.Duration
	cancel    context.CancelFunc
}

func (s *propertySaveCredentials) Write(ctx context.Context, token string) error {
	s.writes++
	deadline, ok := ctx.Deadline()
	if !ok {
		s.deadlines = append(s.deadlines, -1)
	} else {
		s.deadlines = append(s.deadlines, time.Until(deadline))
	}
	if s.cancel != nil {
		s.cancel()
	}
	if s.writes <= s.failures {
		return errors.New("keychain temporarily unavailable")
	}
	return s.memoryCredentials.Write(ctx, token)
}

// An approved sign-in saves its credential in at most two Keychain writes, each
// bounded by its own deadline and never retried after cancellation, and ends
// authorized exactly when a write succeeds.
func TestPropertyLoginCredentialSaveAttemptsAreBounded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		ioJSON(w, `{"access_token":"device-token"}`)
	}))
	defer server.Close()
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		store := &propertySaveCredentials{failures: r.Intn(5)}
		canceled := r.Intn(4) == 0
		if canceled {
			store.cancel = cancel
		}
		m := New(ctx, store, server.URL)
		m.Redeem("device")
		s := waitNative(t, m, func(s Snapshot) bool { return s.Status != "authorizing" })
		wantWrites := min(store.failures+1, 2)
		if canceled {
			wantWrites = 1
		}
		if store.writes != wantWrites {
			t.Fatalf("failures=%d canceled=%t: %d writes, want %d", store.failures, canceled, store.writes, wantWrites)
		}
		for _, remaining := range store.deadlines {
			if remaining <= 0 || remaining > 10*time.Second {
				t.Fatalf("attempt deadline %v is not bounded", remaining)
			}
		}
		saved := store.writes > store.failures
		if saved != (s.Status == "authorized") || saved != (store.token == "device-token") || !saved && s.Error != "credential_save_failed" {
			t.Fatalf("failures=%d canceled=%t: got %+v", store.failures, canceled, s)
		}
	})
}

// However many transient token-poll failures (dropped connections, 5xx, 429,
// 408, pending) precede approval, the device sign-in keeps its code and ends
// authorized.
func TestPropertyTokenPollSurvivesTransientFailures(t *testing.T) {
	defer func(old time.Duration) { minPollInterval = old }(minPollInterval)
	minPollInterval = time.Millisecond
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		kinds := []string{"drop", "500", "502", "503", "429", "408", "pending"}
		script := make([]string, r.Intn(6))
		for i := range script {
			script[i] = proptest.Pick(r, kinds...)
		}
		token := proptest.Word(r, 20)
		var polls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := int(polls.Add(1)) - 1
			if n >= len(script) {
				json.NewEncoder(w).Encode(map[string]any{"access_token": token})
				return
			}
			switch script[n] {
			case "drop":
				conn, _, _ := w.(http.Hijacker).Hijack()
				conn.Close()
			case "pending":
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": "authorization_pending"})
			default:
				var status int
				fmt.Sscan(script[n], &status)
				w.WriteHeader(status)
				fmt.Fprint(w, "<html>unavailable</html>")
			}
		}))
		defer server.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		store := &memoryCredentials{}
		m := New(ctx, store, server.URL)
		m.Redeem("device")
		if s := waitNative(t, m, func(s Snapshot) bool { return s.Status != "authorizing" }); s.Status != "authorized" || store.token != token {
			t.Fatalf("script %v: got %+v after %d polls", script, s, polls.Load())
		}
		if int(polls.Load()) != len(script)+1 {
			t.Fatalf("script %v: %d polls", script, polls.Load())
		}
	})
}

// The device key step of a native sign-in agrees with a reference model: an
// older Runta that refuses identity:self:read still issues a key, a 403 for a
// waiting or blocked account reports that admission state, everything else
// fails as credential_creation_failed, and only success stores a credential.
func TestPropertyNativeDeviceKeyOutcomeMatchesModel(t *testing.T) {
	iteration := 0
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		iteration++
		rejectsIdentityScope := r.Intn(2) == 0
		keyStatus := proptest.Pick(r, http.StatusCreated, http.StatusCreated, http.StatusForbidden, http.StatusForbidden, http.StatusBadRequest, http.StatusInternalServerError)
		profileStatus := proptest.Pick(r, http.StatusOK, http.StatusOK, http.StatusOK, http.StatusServiceUnavailable)
		accessState := proptest.Pick(r, "waiting", "blocked", "approved", "", proptest.Word(r, 8))
		if iteration%3 == 0 {
			keyStatus, profileStatus, accessState = http.StatusForbidden, http.StatusOK, proptest.Pick(r, "waiting", "blocked")
		}
		email := proptest.Word(r, 10) + "@example.com"

		want := "credential_creation_failed"
		switch {
		case keyStatus == http.StatusCreated:
			want = ""
		case keyStatus == http.StatusForbidden && profileStatus == http.StatusOK && accessState == "waiting":
			want = "access_approval_required"
		case keyStatus == http.StatusForbidden && profileStatus == http.StatusOK && accessState == "blocked":
			want = "account_access_blocked"
		}

		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch {
			case req.URL.Path == "/v1/auth/oauth/start":
				ioJSON(w, `{"data":{"attempt_id":"attempt"}}`)
			case req.URL.Path == "/auth/v1/token":
				ioJSON(w, `{"access_token":"supabase-secret"}`)
			case req.URL.Path == "/v1/auth/session":
				ioJSON(w, `{}`)
			case req.URL.Path == "/v1/organizations":
				ioJSON(w, `{"data":[{"id":"org"}]}`)
			case req.URL.Path == "/v1/organizations/org/api-keys" && req.Method == http.MethodGet:
				ioJSON(w, `{"data":[]}`)
			case req.URL.Path == "/v1/organizations/org/api-keys":
				var body struct {
					Scopes []string `json:"scopes"`
				}
				_ = json.NewDecoder(req.Body).Decode(&body)
				status := keyStatus
				if rejectsIdentityScope && strings.Contains(strings.Join(body.Scopes, " "), "identity:self:read") {
					status = http.StatusBadRequest
				}
				if status == http.StatusCreated {
					ioJSON(w, `{"data":{"plaintext_key":"device-key","api_key":{"id":"key-id"}}}`)
					return
				}
				w.WriteHeader(status)
				ioJSON(w, `{"error":{"code":"permission_denied","message":"denied"}}`)
			case req.URL.Path == "/v1/organizations/org/api-keys/key-id":
				w.WriteHeader(http.StatusNoContent)
			case req.URL.Path == "/v1/me":
				w.WriteHeader(profileStatus)
				ioJSON(w, fmt.Sprintf(`{"data":{"access_state":%q,"email":%q}}`, accessState, email))
			default:
				http.NotFound(w, req)
			}
		}))
		defer server.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		store := &memoryCredentials{}
		m := New(ctx, store, server.URL)
		m.http = server.Client()
		cfg := NativeOAuthConfig{AuthURL: server.URL, BackendURL: server.URL, DashboardURL: server.URL, PublishableKey: "sb_publishable_test"}
		if _, err := m.LoginNative("github", cfg); err != nil {
			t.Fatal(err)
		}
		state := waitNative(t, m, func(s Snapshot) bool { return s.URL != "" })
		if !m.CompleteNative(NativeCallbackURL+"?code=c", state.Epoch) {
			t.Fatal("callback refused")
		}
		state = waitNative(t, m, func(s Snapshot) bool { return s.Status != "authorizing" })
		scenario := fmt.Sprintf("oldRunta=%t key=%d profile=%d state=%q", rejectsIdentityScope, keyStatus, profileStatus, accessState)
		if want == "" {
			if state.Status != "authorized" || store.token != "device-key" {
				t.Fatalf("%s: got %+v", scenario, state)
			}
			return
		}
		if state.Status != "signed_out" || state.Error != want || store.token != "" {
			t.Fatalf("%s: got %+v, want %s", scenario, state, want)
		}
		if strings.Contains(state.Detail, email) || strings.Contains(state.Detail, "supabase-secret") {
			t.Fatalf("%s: unsafe detail %q", scenario, state.Detail)
		}
	})
}

// Whichever error envelope a rejected sign-in request uses (Runta's nested
// error, GoTrue's flat error_code/msg, or OAuth's error_description), its code
// and message reach the failed sign-in's diagnostic, which reports only an
// allowlisted reason.
func TestPropertyLoginRejectionReadsEveryErrorEnvelope(t *testing.T) {
	var mu sync.Mutex
	var status int
	var body string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/v1/auth/oauth/start" {
			ioJSON(w, `{"data":{"attempt_id":"attempt"}}`)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, server.URL)
	m.http = server.Client()
	cfg := NativeOAuthConfig{AuthURL: server.URL, BackendURL: server.URL, PublishableKey: "sb_publishable_test"}
	allowlisted := []string{"validation_failed", "bad_jwt", "provider_disabled", "invalid_credentials", "over_request_rate_limit", "user_banned", "unexpected_failure", "identity_already_exists", "signup_disabled", "access_approval_required", "account_access_blocked"}
	phrases := map[string]string{"Email is invalid": "email_required", "Unacceptable audience in id_token: [x]": "audience_mismatch", "Nonces mismatch": "nonce_mismatch", "Passed nonce and nonce in id_token should either both exist or not.": "nonce_missing", "Bad ID token": "invalid_id_token"}
	phraseList := make([]string, 0, len(phrases))
	for phrase := range phrases {
		phraseList = append(phraseList, phrase)
	}
	sort.Strings(phraseList)
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		code := proptest.Pick(r, proptest.Pick(r, allowlisted...), "secret-"+proptest.Word(r, 12))
		message := proptest.Pick(r, proptest.Pick(r, phraseList...), "secret-"+proptest.Word(r, 12))
		shape := proptest.Pick(r, "nested", "flat", "flat-description", "oauth")
		pad := func(s string) string { return proptest.Pick(r, "", " ", "\n") + s + proptest.Pick(r, "", " ", "\t") }
		var envelope map[string]any
		wantCode := code
		switch shape {
		case "nested":
			envelope = map[string]any{"error": map[string]string{"code": pad(code), "message": pad(message)}}
		case "flat":
			envelope = map[string]any{"error_code": pad(code), "msg": pad(message)}
		case "flat-description":
			envelope = map[string]any{"error_code": pad(code), "error_description": pad(message)}
		case "oauth":
			envelope = map[string]any{"error": "invalid request", "error_description": pad(message)}
			wantCode = ""
		}
		data, _ := json.Marshal(envelope)
		mu.Lock()
		status, body = proptest.Pick(r, 400, 401, 403, 409, 422, 500), string(data)
		wantStatus := status
		mu.Unlock()
		wantReason := "request_rejected"
		if wantCode != "" && !strings.HasPrefix(wantCode, "secret-") {
			wantReason = wantCode
		}
		if reason, ok := phrases[message]; ok {
			wantReason = reason
		}
		wantError := "authorization_failed"
		if wantCode == "access_approval_required" || wantCode == "account_access_blocked" {
			wantError = wantCode
		}
		state, err := m.LoginNative("apple", cfg)
		if err != nil || !m.CompleteApple(appleEmailToken, state.Epoch) {
			t.Fatalf("apple sign-in did not start: %v", err)
		}
		state = waitNative(t, m, func(s Snapshot) bool { return s.Status != "authorizing" })
		if state.Error != wantError || !strings.Contains(state.Detail, fmt.Sprintf("http=%d code=%s ", wantStatus, wantReason)) || strings.Contains(state.Detail, "secret-") {
			t.Fatalf("envelope %s: got %+v, want %s with reason %s", data, state, wantError, wantReason)
		}
	})
}

// Signing in revokes exactly this device's active keys: those whose trimmed
// name matches its key name or the legacy name, case-insensitively.
func TestPropertyNativeKeyRevocationMatchesDeviceNames(t *testing.T) {
	var mu sync.Mutex
	var listing string
	var deleted []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case req.URL.Path == "/v1/auth/oauth/start":
			ioJSON(w, `{"data":{"attempt_id":"attempt"}}`)
		case req.URL.Path == "/auth/v1/token":
			ioJSON(w, `{"access_token":"supabase-secret","user":{"email":"person@example.com"}}`)
		case req.URL.Path == "/v1/organizations":
			ioJSON(w, `{"data":[{"id":"org"}]}`)
		case req.Method == http.MethodGet:
			ioJSON(w, listing)
		case req.Method == http.MethodDelete:
			deleted = append(deleted, strings.TrimPrefix(req.URL.Path, "/v1/organizations/org/api-keys/"))
			w.WriteHeader(http.StatusNoContent)
		case req.URL.Path == "/v1/organizations/org/api-keys":
			ioJSON(w, `{"data":{"plaintext_key":"device-key","api_key":{"id":"new-key"}}}`)
		default:
			ioJSON(w, `{}`)
		}
	}))
	defer server.Close()
	recase := func(r *rand.Rand, s string) string {
		b := []rune(s)
		for i := range b {
			switch r.Intn(3) {
			case 0:
				b[i] = unicode.ToUpper(b[i])
			case 1:
				b[i] = unicode.ToLower(b[i])
			}
		}
		return string(b)
	}
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		keyName := "Fennec iPhone (" + proptest.Word(r, 4) + ")"
		type key struct {
			ID        string  `json:"id"`
			Name      string  `json:"name"`
			RevokedAt *string `json:"revoked_at"`
		}
		var keys []key
		var want []string
		revokedAt := "2026-11-01T00:00:00Z"
		for i := range r.Intn(8) {
			base := proptest.Pick(r, keyName, legacyNativeKeyName, "Fennec iPhone ("+proptest.Word(r, 4)+")", "Fennec iPad", proptest.Word(r, 10))
			k := key{ID: fmt.Sprintf("k%d", i), Name: proptest.Pick(r, "", " ", "\t") + recase(r, base) + proptest.Pick(r, "", " ", "\n")}
			if r.Intn(6) == 0 {
				k.ID = ""
			}
			if r.Intn(4) == 0 {
				k.RevokedAt = &revokedAt
			}
			keys = append(keys, k)
			name := strings.TrimSpace(k.Name)
			if k.ID != "" && k.RevokedAt == nil && (strings.EqualFold(name, keyName) || strings.EqualFold(name, legacyNativeKeyName)) {
				want = append(want, k.ID)
			}
		}
		data, _ := json.Marshal(map[string]any{"data": keys})
		mu.Lock()
		listing, deleted = string(data), nil
		mu.Unlock()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		m := New(ctx, &memoryCredentials{}, server.URL)
		m.http = server.Client()
		state, err := m.LoginNative("apple", NativeOAuthConfig{AuthURL: server.URL, BackendURL: server.URL, PublishableKey: "sb_publishable_test", KeyName: keyName})
		if err != nil || !m.CompleteApple(appleEmailToken, state.Epoch) {
			t.Fatalf("apple sign-in did not start: %v", err)
		}
		waitNative(t, m, func(s Snapshot) bool { return s.Status == "authorized" })
		mu.Lock()
		got := append([]string(nil), deleted...)
		mu.Unlock()
		sort.Strings(got)
		sort.Strings(want)
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("key %q, listing %s: revoked %v, want %v", keyName, data, got, want)
		}
	})
}

type propertyGatedCredentials struct {
	memoryCredentials
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *propertyGatedCredentials) Write(ctx context.Context, token string) error {
	s.once.Do(func() { close(s.entered) })
	select {
	case <-s.release:
		return s.memoryCredentials.Write(ctx, token)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Any number of reauthentication requests made while the approved login's
// Keychain write is pending return at once with that login's state and start
// no further device authorization.
func TestPropertyConcurrentReauthenticationCoalesces(t *testing.T) {
	defer func(old time.Duration) { minPollInterval = old }(minPollInterval)
	minPollInterval = time.Millisecond
	proptest.Run(t, 10, func(t *testing.T, r *rand.Rand) {
		var authorizations atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if strings.HasSuffix(req.URL.Path, "/authorization") {
				authorizations.Add(1)
				json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"device_code": "fixture", "user_code": "CODE", "verification_uri_complete": "https://dashboard.runta.com/authorize", "interval": 0}})
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"access_token": "replacement"})
		}))
		defer server.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		store := &propertyGatedCredentials{memoryCredentials: memoryCredentials{token: "previous"}, entered: make(chan struct{}), release: make(chan struct{})}
		var release sync.Once
		defer release.Do(func() { close(store.release) })
		m := New(ctx, store, server.URL)
		_ = m.Restore(ctx)
		first := m.Reauthenticate()
		select {
		case <-store.entered:
		case <-ctx.Done():
			t.Fatal("credential write did not start")
		}
		duplicates := 1 + r.Intn(6)
		replies := make(chan Snapshot, duplicates)
		for range duplicates {
			go func() { replies <- m.Reauthenticate(ctx) }()
		}
		timeout := time.After(500 * time.Millisecond)
		for range duplicates {
			select {
			case state := <-replies:
				if state.Status != "authorizing" || state.Epoch != first.Epoch {
					t.Fatalf("duplicate replaced the pending login: %+v", state)
				}
			case <-timeout:
				t.Fatalf("%d duplicate requests waited on the Keychain write", duplicates)
			}
		}
		release.Do(func() { close(store.release) })
		waitNative(t, m, func(s Snapshot) bool { return s.Status == "authorized" })
		if authorizations.Load() != 1 {
			t.Fatalf("%d device authorizations", authorizations.Load())
		}
	})
}
