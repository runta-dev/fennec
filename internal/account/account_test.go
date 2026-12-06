package account

import (
	"context"
	"encoding/json"
	"errors"

	"fmt"
	"io"
	"sync/atomic"

	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryCredentials struct {
	mu    sync.Mutex
	token string
}

func (c *memoryCredentials) Read(context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == "" {
		return "", ErrNotFound
	}
	return c.token, nil
}
func (c *memoryCredentials) Write(_ context.Context, s string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = s
	return nil
}
func (c *memoryCredentials) Delete(context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = ""
	return nil
}
func TestRestoreNeverPublishesToken(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	credentials := &memoryCredentials{token: "secret-token"}
	m := New(ctx, credentials, "")
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(m.Snapshot())
	if strings.Contains(string(data), "secret-token") {
		t.Fatal("token leaked")
	}
	if m.Snapshot().Status != "authorized" {
		t.Fatal(m.Snapshot())
	}
	old := m.Snapshot().Epoch
	if err := m.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if token, _ := m.Token(); token != "" {
		t.Fatal("logout retained token")
	}
	if m.Snapshot().Epoch <= old {
		t.Fatal("epoch not advanced")
	}
}
func TestExpiryDoesNotWaitForPollInterval(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			t.Error("expired flow polled token")
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"device_code": "private", "user_code": "public", "verification_uri_complete": "https://dashboard.runta.com/authorize", "expires_at": time.Now().Add(100 * time.Millisecond), "interval": 600}})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, server.URL)
	m.Login()
	deadline := time.After(2 * time.Second)
	for {
		changed := m.Changes()
		s := m.Snapshot()
		if s.Error == "authorization_expired" {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatal("expiry waited for poll", s)
		}
	}
}

// FEN-633: a code that expired while its token request was in flight said
// "Couldn't sign in, try again" instead of that the code expired.
func TestExpiryDuringTokenRequestIsExpiry(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, server.URL)
	m.mu.Lock()
	session, epoch := m.resetLocked("authorizing")
	m.mu.Unlock()
	code, stop := context.WithTimeout(session, 100*time.Millisecond)
	defer stop()
	m.pollTokenFrom(code, epoch, "private", 0, 5*time.Second)
	if s := m.Snapshot(); s.Status != "signed_out" || s.Error != "authorization_expired" {
		t.Fatalf("got %+v, want signed_out with authorization_expired", s)
	}
}

func TestLogoutIgnoresLateAuthorization(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"device_code": "private", "user_code": "public", "verification_uri_complete": "https://dashboard.runta.com/authorize"}})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, server.URL)
	m.Login()
	<-entered
	if err := m.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	close(release)
	if s := m.Snapshot(); s.Status != "signed_out" || s.URL != "" {
		t.Fatal(s)
	}
}

type waitingCredentials struct{ entered, release chan struct{} }

func (c waitingCredentials) Read(ctx context.Context) (string, error) {
	close(c.entered)
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-c.release:
		return "restored", nil
	}
}
func (waitingCredentials) Write(context.Context, string) error { return nil }
func (waitingCredentials) Delete(context.Context) error        { return nil }
func TestCredentialRestoreDoesNotBlockPublicState(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	credentials := waitingCredentials{make(chan struct{}), make(chan struct{})}
	m := New(ctx, credentials, "")
	done := make(chan error, 1)
	go func() { done <- m.Restore(ctx) }()
	<-credentials.entered
	state := make(chan Snapshot, 1)
	go func() { state <- m.Snapshot() }()
	select {
	case snapshot := <-state:
		if snapshot.Status != "restoring" {
			t.Fatal(snapshot)
		}
	case <-time.After(time.Second):
		t.Fatal("public state blocked on Keychain")
	}
	close(credentials.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestReauthenticationReplacesCachedTokenOnlyAfterSuccess(t *testing.T) {
	entered := make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/authorization") {
			if requests.Add(1) == 1 {
				close(entered)
			}
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"device_code": "fixture-code", "user_code": "VISIBLE", "verification_uri_complete": "https://dashboard.runta.com/authorize", "expires_at": time.Now().Add(time.Minute), "interval": 5}})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "new-fixture-token"})
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store := &memoryCredentials{token: "old-fixture-token"}
	m := New(ctx, store, server.URL)
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	oldCtx, _, epoch, _ := m.Session()
	if got := m.Reauthenticate(); got.Status != "authorizing" || got.Epoch <= epoch {
		t.Fatal("cached authorized state prevented reauthentication")
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("device flow did not start")
	}
	if oldCtx.Err() == nil {
		t.Fatal("old account lifecycle still active")
	}
	if token, _ := store.Read(ctx); token != "old-fixture-token" {
		t.Fatal("old credential erased before replacement")
	}
	for i := 0; i < 5; i++ {
		m.Reauthenticate()
	}
	for {
		changed := m.Changes()
		if m.Snapshot().Status == "authorized" {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("replacement login did not finish")
		}
	}
	if requests.Load() != 1 {
		t.Fatal("duplicate device authorizations")
	}
	if token, _ := store.Read(ctx); token != "new-fixture-token" {
		t.Fatal("replacement credential not saved")
	}
	public, _ := json.Marshal(m.Snapshot())
	if strings.Contains(string(public), "fixture-token") {
		t.Fatal("token exposed in public state")
	}
}
func TestRejectedReauthenticationPreservesStoredCredential(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403); fmt.Fprint(w, `{}`) }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	store := &memoryCredentials{token: "recovery-fixture"}
	m := New(ctx, store, server.URL)
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	m.Reauthenticate()
	for {
		changed := m.Changes()
		if m.Snapshot().Status == "signed_out" {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("rejected login did not settle")
		}
	}
	if token, _ := store.Read(ctx); token != "recovery-fixture" {
		t.Fatal("recovery credential deleted")
	}
}

func TestUninstallCancelsPendingAuthorizationWithoutDeletingStoredToken(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			t.Error("cancelled authorization still requested a token")
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"device_code": "fixture", "user_code": "VISIBLE", "verification_uri_complete": "https://dashboard.runta.com/authorize", "interval": 5}})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &memoryCredentials{token: "recovery"}
	m := New(ctx, store, server.URL)
	_ = m.Restore(ctx)
	m.Reauthenticate()
	old, _, _, _ := m.Session()
	if err := m.CancelAuthorization(ctx); err != nil {
		t.Fatal(err)
	}
	if old.Err() == nil || m.Snapshot().Status != "signed_out" {
		t.Fatal("authorization survived uninstall barrier")
	}
	if token, _ := store.Read(ctx); token != "recovery" {
		t.Fatal("uninstall barrier erased the credential")
	}
}
func TestCredentialWriteDrainHonorsUninstallDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{token: "fixture"}, "")
	_ = m.Restore(ctx)
	m.credentialsMu.Lock()
	defer m.credentialsMu.Unlock()
	deadline, stop := context.WithTimeout(ctx, 25*time.Millisecond)
	defer stop()
	if err := m.CancelAuthorization(deadline); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("credential write drain ignored deadline", err)
	}
	if m.Snapshot().Status != "authorized" {
		t.Fatal("failed quiesce changed account state")
	}
}

type gatedCredentialWrite struct {
	*memoryCredentials
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *gatedCredentialWrite) Write(ctx context.Context, token string) error {
	s.once.Do(func() { close(s.entered) })
	select {
	case <-s.release:
		return s.memoryCredentials.Write(ctx, token)
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestDuplicateReauthenticationDoesNotWaitForKeychainWrite(t *testing.T) {
	var authorizations atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/authorization") {
			authorizations.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"device_code": "fixture", "user_code": "CODE", "verification_uri_complete": "https://dashboard.runta.com/authorize", "interval": 5}})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "replacement"})
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	store := &gatedCredentialWrite{memoryCredentials: &memoryCredentials{token: "previous"}, entered: make(chan struct{}), release: make(chan struct{})}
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
	reply := make(chan Snapshot, 1)
	go func() { reply <- m.Reauthenticate(ctx) }()
	select {
	case state := <-reply:
		if state.Status != "authorizing" || state.Epoch != first.Epoch {
			t.Fatal("duplicate request replaced the in-flight login")
		}
	case <-time.After(time.Second):
		t.Fatal("duplicate login waited on the user's Keychain authorization")
	}
	release.Do(func() { close(store.release) })
	for {
		changed := m.Changes()
		if m.Snapshot().Status == "authorized" {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("login did not settle")
		}
	}
	if authorizations.Load() != 1 {
		t.Fatal("duplicate device authorization")
	}
}

// FEN-662: a token poll that fails on the network (Wi-Fi blip, waking from
// sleep) or gets a 5xx keeps the code; the next poll can still sign in.
func TestTokenPollSurvivesDroppedConnection(t *testing.T) {
	defer func(old time.Duration) { minPollInterval = old }(minPollInterval)
	minPollInterval = time.Millisecond
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch polls.Add(1) {
		case 1:
			// Drop the connection without a response.
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
		case 2:
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `<html>bad gateway</html>`)
		default:
			json.NewEncoder(w).Encode(map[string]any{"access_token": "token"})
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, server.URL)
	m.mu.Lock()
	session, epoch := m.resetLocked("authorizing")
	m.mu.Unlock()
	code, stop := context.WithTimeout(session, 5*time.Second)
	defer stop()
	m.pollTokenFrom(code, epoch, "private", 0, time.Millisecond)
	if s := m.Snapshot(); s.Status != "authorized" {
		t.Fatalf("got %+v after %d polls, want authorized", s, polls.Load())
	}
}

// FEN-662: starting sign-in with no internet said "Could not sign in"; it
// now says Runta can't be reached.
func TestStartingSignInOfflineSaysNetwork(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := server.URL
	server.Close() // nothing listens there any more
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, endpoint)
	m.mu.Lock()
	session, epoch := m.resetLocked("authorizing")
	m.mu.Unlock()
	m.authorize(session, epoch)
	if s := m.Snapshot(); s.Status != "signed_out" || s.Error != "network_unavailable" {
		t.Fatalf("got %+v, want signed_out with network_unavailable", s)
	}
}

// FEN-1085: when the system has no network route, starting sign-in reports
// network_unavailable immediately without waiting for an HTTP timeout.
func TestStartingSignInFailsFastWhenSystemOffline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, "https://api.runta.com")
	m.SetOnlineCheck(func() bool { return false })
	start := time.Now()
	m.mu.Lock()
	session, epoch := m.resetLocked("authorizing")
	m.mu.Unlock()
	m.authorize(session, epoch)
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("offline pre-check took %v, want < 500ms", elapsed)
	}
	if s := m.Snapshot(); s.Status != "signed_out" || s.Error != "network_unavailable" {
		t.Fatalf("got %+v, want signed_out with network_unavailable", s)
	}
}

// FEN-1085: a blackholed/stalled initial authorization request fails with
// network_unavailable at authorizationTimeout instead of waiting 20 s.
func TestStartingSignInTimesOutFastOnStalledNetwork(t *testing.T) {
	defer func(old time.Duration) { authorizationTimeout = old }(authorizationTimeout)
	authorizationTimeout = 80 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, server.URL)
	start := time.Now()
	m.mu.Lock()
	session, epoch := m.resetLocked("authorizing")
	m.mu.Unlock()
	m.authorize(session, epoch)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("stalled authorization took %v, want ~%v", elapsed, authorizationTimeout)
	}
	if s := m.Snapshot(); s.Status != "signed_out" || s.Error != "network_unavailable" {
		t.Fatalf("got %+v, want signed_out with network_unavailable", s)
	}
}

// FEN-1085: canceling while waiting for a device code aborts the in-flight
// request and returns cleanly to signed_out with no error.
func TestCancelAuthorizationAbortsPendingDeviceCodeRequest(t *testing.T) {
	started := make(chan struct{})
	aborted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
		close(aborted)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{}, server.URL)
	m.Login()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("authorization request never started")
	}
	if err := m.CancelAuthorization(ctx); err != nil {
		t.Fatalf("CancelAuthorization: %v", err)
	}
	select {
	case <-aborted:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight authorization request was not aborted")
	}
	if s := m.Snapshot(); s.Status != "signed_out" || s.Error != "" || s.UserCode != "" {
		t.Fatalf("got %+v after cancel, want clean signed_out", s)
	}
}
