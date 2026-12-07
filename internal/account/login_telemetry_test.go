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
	events = r.Take()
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
	for _, step := range []string{loginTimeoutCodeExpired, loginTimeoutPollNetwork, loginTimeoutOther} {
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
