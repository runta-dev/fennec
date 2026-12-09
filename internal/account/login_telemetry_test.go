package account

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/telemetry"
	"fennec/internal/telemetry/telemetrytest"
)

func TestLoginTelemetry(t *testing.T) {
	r := telemetrytest.Start(t)
	m := &Manager{}
	m.beginLoginLocked(1, "apple")
	m.endLoginLocked(1, "")
	m.beginLoginLocked(2, "")
	m.endLoginLocked(1, "authorization_failed") // an older sign-in: ignored
	m.endLoginLocked(2, "authorization_expired")
	m.endLoginLocked(2, "") // already ended
	// FEN-1115: the successful sign-in waits for the account ID.
	events := r.Take()
	if len(events) != 1 {
		t.Fatalf("events: %v", events)
	}
	if e := events[0]; e["method"] != "browser" || e["outcome"] != "timeout" || e["error"] != "timeout" || e["step"] != loginTimeoutOther {
		t.Fatalf("expired: %v", e)
	}
	const account = "11111111-2222-4333-8444-555555555555"
	telemetry.SetUser(account)
	defer telemetry.SetUser("")
	// FEN-1259: the sign-in step's onboarding actions wait for the account
	// ID too, and arrive with the login result.
	var actions []string
	events = slices.DeleteFunc(r.Take(), func(e map[string]any) bool {
		if e["event"] != "onboarding_action" {
			return false
		}
		if e["step"] != "sign_in" {
			t.Fatalf("onboarding action outside sign-in: %v", e)
		}
		actions = append(actions, e["action"].(string))
		return true
	})
	if want := []string{"start", "success", "start", "failed"}; !slices.Equal(actions, want) {
		t.Fatalf("sign-in actions %v, want %v", actions, want)
	}
	if len(events) != 1 {
		t.Fatalf("events: %v", events)
	}
	if e := events[0]; e["op"] != "login" || e["method"] != "apple" || e["outcome"] != "ok" || e["user_id"] != account {
		t.Fatalf("ok: %v", e)
	}
	if _, hasStep := events[0]["step"]; hasStep {
		t.Fatalf("ok should not set step: %v", events[0])
	}
}

func TestLoginTimeoutStepInSchema(t *testing.T) {
	raw, err := os.ReadFile("../../website/deploy/telemetry-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Enums map[string][]string `json:"enums"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, step := range []string{loginTimeoutCodeExpired, loginTimeoutPollNetwork, loginTimeoutOther, loginCanceledApp, loginCanceledDenied, loginCanceledUninstall} {
		if !slices.Contains(schema.Enums["step"], step) {
			t.Errorf("step %q is not in telemetry-schema.json", step)
		}
	}
}

func TestLoginTimeoutClassification(t *testing.T) {
	prev := minPollInterval
	minPollInterval = 15 * time.Millisecond
	t.Cleanup(func() { minPollInterval = prev })

	t.Run("code_expired_after_pending", func(t *testing.T) {
		r := telemetrytest.Start(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
		}))
		defer server.Close()

		m := New(context.Background(), &memoryCredentials{}, server.URL)
		m.mu.Lock()
		session, epoch := m.resetLocked("authorizing")
		m.beginLoginLocked(epoch, "browser")
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(session, 60*time.Millisecond)
		defer cancel()
		m.pollTokenFrom(ctx, epoch, "code", 0, minPollInterval)

		events := r.Take()
		if len(events) != 1 || events[0]["outcome"] != "timeout" || events[0]["error"] != "timeout" || events[0]["step"] != loginTimeoutCodeExpired {
			t.Fatalf("got %v", events)
		}
	})

	t.Run("poll_network_retries_until_expiry", func(t *testing.T) {
		r := telemetrytest.Start(t)
		var polls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			polls.Add(1)
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer server.Close()

		m := New(context.Background(), &memoryCredentials{}, server.URL)
		m.mu.Lock()
		session, epoch := m.resetLocked("authorizing")
		m.beginLoginLocked(epoch, "browser")
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(session, 80*time.Millisecond)
		defer cancel()
		m.pollTokenFrom(ctx, epoch, "code", 0, minPollInterval)

		if polls.Load() < 2 {
			t.Fatalf("expected network poll retries, got %d polls", polls.Load())
		}
		events := r.Take()
		if len(events) != 1 || events[0]["outcome"] != "timeout" || events[0]["error"] != "timeout" || events[0]["step"] != loginTimeoutPollNetwork {
			t.Fatalf("got %v", events)
		}
	})

	t.Run("other_on_server_5xx", func(t *testing.T) {
		r := telemetrytest.Start(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		m := New(context.Background(), &memoryCredentials{}, server.URL)
		m.mu.Lock()
		session, epoch := m.resetLocked("authorizing")
		m.beginLoginLocked(epoch, "browser")
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(session, 60*time.Millisecond)
		defer cancel()
		m.pollTokenFrom(ctx, epoch, "code", 0, minPollInterval)

		events := r.Take()
		if len(events) != 1 || events[0]["outcome"] != "timeout" || events[0]["error"] != "timeout" || events[0]["step"] != loginTimeoutOther {
			t.Fatalf("got %v", events)
		}
	})
}

func TestLoginErrorKinds(t *testing.T) {
	for code, expected := range map[string]string{
		"network_unavailable": "network", "credential_save_failed": "disk", "credentials_unavailable": "disk",
		"access_approval_required": "auth", "account_access_blocked": "auth", "apple_email_required": "auth",
		"apple_session_email_required": "auth", "session_expired": "auth", "invalid_email_code": "auth",
		"access_denied": "canceled", "authorization_expired": "timeout", "future_failure": "unknown",
	} {
		if actual := loginErrorKind(code); actual != expected {
			t.Errorf("%s: got %s, want %s", code, actual, expected)
		}
	}
}

// FEN-1219: a canceled sign-in says who ended it, and failed browser sign-ins
// say whether the code was shown and how many polls Runta answered.
func TestLoginCancelSourceAndPolls(t *testing.T) {
	prev := minPollInterval
	minPollInterval = 10 * time.Millisecond
	t.Cleanup(func() { minPollInterval = prev })

	start := func(url string) (*Manager, context.Context, uint64) {
		m := New(context.Background(), &memoryCredentials{}, url)
		m.mu.Lock()
		session, epoch := m.resetLocked("authorizing")
		m.beginLoginLocked(epoch, "browser")
		m.mu.Unlock()
		return m, session, epoch
	}
	one := func(t *testing.T, r *telemetrytest.Receiver) map[string]any {
		t.Helper()
		events := r.Take()
		if len(events) != 1 {
			t.Fatalf("events: %v", events)
		}
		return events[0]
	}

	t.Run("app_cancel_before_code", func(t *testing.T) {
		r := telemetrytest.Start(t)
		m, _, _ := start("http://127.0.0.1:1")
		if err := m.CancelAuthorization(context.Background()); err != nil {
			t.Fatal(err)
		}
		e := one(t, r)
		if e["outcome"] != "canceled" || e["step"] != loginCanceledApp {
			t.Fatalf("got %v", e)
		}
		if _, ok := e["attempts"]; ok {
			t.Fatalf("no code yet, attempts must be absent: %v", e)
		}
	})

	t.Run("app_cancel_while_waiting_for_browser", func(t *testing.T) {
		r := telemetrytest.Start(t)
		var polls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			polls.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
		}))
		defer server.Close()
		m, session, epoch := start(server.URL)
		done := make(chan struct{})
		go func() { m.pollTokenFrom(session, epoch, "code", 0, minPollInterval); close(done) }()
		for polls.Load() < 2 {
			time.Sleep(time.Millisecond)
		}
		if err := m.CancelAuthorization(context.Background()); err != nil {
			t.Fatal(err)
		}
		<-done
		e := one(t, r)
		if e["outcome"] != "canceled" || e["step"] != loginCanceledApp {
			t.Fatalf("got %v", e)
		}
		if n, ok := e["attempts"].(float64); !ok || n < 1 {
			t.Fatalf("attempts: %v", e)
		}
	})

	t.Run("denied_in_browser", func(t *testing.T) {
		r := telemetrytest.Start(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "access_denied"})
		}))
		defer server.Close()
		m, session, epoch := start(server.URL)
		m.pollTokenFrom(session, epoch, "code", 0, minPollInterval)
		e := one(t, r)
		if e["outcome"] != "canceled" || e["error"] != "canceled" || e["step"] != loginCanceledDenied {
			t.Fatalf("got %v", e)
		}
		if n, ok := e["attempts"].(float64); !ok || n != 1 {
			t.Fatalf("attempts: %v", e)
		}
	})

	t.Run("uninstall", func(t *testing.T) {
		r := telemetrytest.Start(t)
		m, _, _ := start("http://127.0.0.1:1")
		if err := m.CancelAuthorizationForUninstall(context.Background()); err != nil {
			t.Fatal(err)
		}
		if e := one(t, r); e["outcome"] != "canceled" || e["step"] != loginCanceledUninstall {
			t.Fatalf("got %v", e)
		}
	})
}
