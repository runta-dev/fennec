package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"

	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBillingAggregationAndPublicProfile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private" {
			t.Error("missing daemon credential")
		}
		var data any
		switch r.URL.Path {
		case "/v2/me":
			data = map[string]any{"user_id": "owner", "display_name": "Name", "organization_id": "org", "role": "owner", "scopes": []string{"runtimes:write", "billing:read"}, "access_token": "do-not-forward"}
		case "/v2/organizations/org/billing/account":
			data = map[string]any{"currency": "USD", "access_state": "active", "credit_balance": map[string]any{"amount_minor": 123, "freshness": "stale"}}
		case "/v2/organizations/org/billing/usage":
			data = map[string]any{"freshness": "fresh", "breakdown": []any{map[string]any{"amount_minor": 20}, map[string]any{"amount_minor": 30}}, "quantities": []any{map[string]any{"metric": "runta_vcpu_hours", "quantity_decimal": "1.25"}}}
		case "/v2/organizations/org/billing/plan":
			data = map[string]any{"plan": "starter", "next_plan": nil, "period_start": "2026-11-28T12:00:00Z", "period_end": "2026-12-28T12:00:00Z", "cancel_at_period_end": false, "allowances": []any{
				map[string]any{"resource": "cpu", "unit": "vCPU-h", "included_quantity_decimal": "6000", "remaining_quantity_decimal": "5990"},
			}}
		default:
			t.Error("unexpected path", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	profile, err := m.Profile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, found := profile["access_token"]; found {
		t.Fatal("unprojected credential field")
	}
	result, err := m.billing(ctx, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if result["balance"] != int64(123) || result["spend"] != int64(50) || result["cpu"] != "1.25 vCPU-h" || result["stale"] != true {
		t.Fatal(result)
	}
	if result["memory"] != "0.00 GiB-h" || result["disk"] != "0.00 GiB-h" {
		t.Fatalf("expected omitted fresh metrics to report 0.00 instead of missing: %+v", result)
	}
	allowances, _ := result["plan_allowances"].([]map[string]any)
	if result["plan"] != "starter" || result["plan_period_end"] != "2026-12-28T12:00:00Z" || result["plan_cancel_at_period_end"] != false ||
		len(allowances) != 1 || allowances[0]["remaining"] != "5990" || allowances[0]["included"] != "6000" || allowances[0]["unit"] != "vCPU-h" {
		t.Fatalf("plan: %+v", result)
	}
	if _, found := result["plan_next"]; found {
		t.Fatalf("no scheduled plan expected: %+v", result)
	}
}

func TestBillingWithoutPlansKeepsTheBillingCard(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data any
		switch r.URL.Path {
		case "/v2/me":
			data = map[string]any{"user_id": "owner", "organization_id": "org", "role": "owner", "scopes": []string{"billing:read"}}
		case "/v2/organizations/org/billing/account":
			data = map[string]any{"currency": "USD", "access_state": "active", "credit_balance": map[string]any{"amount_minor": 5000, "freshness": "fresh"}}
		case "/v2/organizations/org/billing/usage":
			data = map[string]any{"freshness": "fresh", "breakdown": []any{}, "quantities": []any{}}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := m.billing(ctx, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if result["balance"] != int64(5000) {
		t.Fatal(result)
	}
	if _, found := result["plan"]; found {
		t.Fatalf("no plan fields expected without the plan endpoint: %+v", result)
	}
}

func TestOnlyUnauthorizedResponseReturnsAccountToSignIn(t *testing.T) {
	for _, status := range []int{401, 403, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status); fmt.Fprint(w, `{}`) }))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := &memoryCredentials{token: "fixture-private"}
			m := New(ctx, store, server.URL)
			if err := m.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Profile(ctx); err == nil {
				t.Fatal("API failure ignored")
			}
			state := m.Snapshot()
			if status == 401 {
				if state.Status != "signed_out" || state.Error != "session_expired" {
					t.Fatal("expired credential trapped in authorized state", state)
				}
			} else if state.Status != "authorized" {
				t.Fatal("permission/server failure logged user out", state)
			}
			if token, _ := store.Read(ctx); token != "fixture-private" {
				t.Fatal("stored recovery credential erased")
			}
		})
	}
}
func TestLateUnauthorizedResponseCannotSignOutNewLogin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := &memoryCredentials{token: "same-fixture-token"}
	m := New(ctx, store, "")
	_ = m.Restore(ctx)
	_, principal, epoch, _ := m.Session()
	token := principal.Token
	if err := m.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	store.Write(ctx, token)
	_ = m.Restore(ctx)
	m.RejectCredential(token, epoch)
	if m.Snapshot().Status != "authorized" {
		t.Fatal("old request invalidated a newer epoch using the same token")
	}
}

func TestBillingForbiddenReturnsWebDashboardFallbackInsteadOfRetryError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/me" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"user_id": "u1", "organization_id": "org", "role": "admin", "scopes": []string{"billing:read"}}})
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{}`)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	result, err := m.billing(ctx, server.URL)
	if err != nil {
		t.Fatalf("expected structured web_only fallback for HTTP 403, got err=%v", err)
	}
	if result["web_only"] != true || m.Snapshot().Status != "authorized" {
		t.Fatalf("unexpected 403 billing result: %+v", result)
	}
}

func TestBillingDetectsMissingScopeForReauthAndScopedCredentialsIsolation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/me" {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"user_id": "u1", "organization_id": "org", "role": "owner", "scopes": []string{"runtimes:write"}}})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	activeScope := "https://api.runta.com"
	base := &memoryCredentials{token: "prod-legacy-token"}
	scoped := &ScopedCredentials{Base: base, Scope: func() string { return activeScope }}

	m := New(ctx, scoped, "https://api.runta.com")
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if tok, _ := m.Token(); tok != "prod-legacy-token" {
		t.Fatalf("expected legacy production token, got %q", tok)
	}

	// Switch to integration: signed_out initially while production remains intact.
	activeScope = "https://api.runta.xyz"
	if err := m.SetEndpoint(ctx, "https://api.runta.xyz", "https://dashboard.runta.xyz"); err != nil {
		t.Fatal(err)
	}
	if m.Snapshot().Status != "signed_out" || m.DashboardURL() != "https://dashboard.runta.xyz" {
		t.Fatalf("expected integration to start signed_out with xyz dashboard, got %+v %s", m.Snapshot(), m.DashboardURL())
	}

	// Save an integration token, then verify switching back restores production token!
	if err := scoped.Write(ctx, "integ-token"); err != nil {
		t.Fatal(err)
	}
	activeScope = server.URL
	if err := scoped.Write(ctx, "old-scope-token"); err != nil {
		t.Fatal(err)
	}
	if err := m.SetEndpoint(ctx, server.URL, "https://dashboard.runta.xyz"); err != nil {
		t.Fatal(err)
	}
	billingRes, err := m.Billing(ctx)
	if err != nil || billingRes["reauth_required"] != true {
		t.Fatalf("expected reauth_required for legacy token missing billing:read, got %+v err=%v", billingRes, err)
	}

	activeScope = "https://api.runta.com"
	if err := m.SetEndpoint(ctx, "https://api.runta.com", "https://dashboard.runta.com"); err != nil {
		t.Fatal(err)
	}
	if tok, _ := m.Token(); tok != "prod-legacy-token" {
		t.Fatalf("switching back to production lost original token: %q", tok)
	}
}

// Billing could only start after /v2/me answered; the identity is reused for
// the same credential, so billing costs one API round trip.
func TestIdentityIsSharedByProfileAndBilling(t *testing.T) {
	var identityRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var data any
		switch r.URL.Path {
		case "/v2/me":
			identityRequests.Add(1)
			data = map[string]any{"user_id": "owner", "organization_id": "org", "role": "owner"}
		case "/v2/organizations/org/billing/account":
			data = map[string]any{"currency": "USD", "credit_balance": map[string]any{"amount_minor": 1}}
		case "/v2/organizations/org/billing/usage":
			data = map[string]any{"freshness": "fresh"}
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := m.Profile(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := m.billing(ctx, server.URL); err != nil {
			t.Fatal(err)
		}
	}
	if got := identityRequests.Load(); got != 1 {
		t.Fatalf("identity fetched %d times", got)
	}
	// Another sign-in asks again.
	m.meMu.Lock()
	m.meCache.epoch++
	m.meMu.Unlock()
	if _, err := m.Profile(ctx); err != nil || identityRequests.Load() != 2 {
		t.Fatal("identity reused across credentials", err)
	}
}

func TestRejectedCredentialIsForgottenWhenAsked(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, forget := range []bool{false, true} {
		store := &memoryCredentials{token: "revoked-key"}
		m := New(ctx, store, "")
		if forget {
			m.ForgetRejectedCredentials()
		}
		_ = m.Restore(ctx)
		_, principal, epoch, ok := m.Session()
		token := principal.Token
		if !ok {
			t.Fatal("not restored")
		}
		m.RejectCredential(token, epoch)
		if s := m.Snapshot(); s.Status != "signed_out" || s.Error != "session_expired" {
			t.Fatalf("state %+v", s)
		}
		deadline := time.Now().Add(2 * time.Second)
		for forget && time.Now().Before(deadline) {
			if _, err := store.Read(ctx); errors.Is(err, ErrNotFound) {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		_, err := store.Read(ctx)
		if forget != errors.Is(err, ErrNotFound) {
			t.Fatalf("forget=%v: stored credential error %v", forget, err)
		}
		// A relaunch must not come back signed in with the rejected key.
		if forget {
			again := New(ctx, store, "")
			_ = again.Restore(ctx)
			if _, _, _, ok := again.Session(); ok {
				t.Fatal("rejected key restored after relaunch")
			}
		}
	}
}

func TestRefreshProfileReflectsAccountDeletionPending(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/me" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) == 1 {
			json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"user_id":        "user-1",
					"display_name":   "Alex",
					"email":          "alex@example.com",
					"account_status": "active",
				},
			})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"user_id":               "user-1",
				"display_name":          "Alex",
				"email":                 "alex@example.com",
				"account_status":        "account_deletion_pending",
				"deletion_requested_at": "2026-12-02T03:30:00Z",
			},
		})
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m := New(ctx, &memoryCredentials{token: "private"}, server.URL)
	if err := m.Restore(ctx); err != nil {
		t.Fatal(err)
	}

	first, err := m.Profile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first["account_status"] != "active" {
		t.Fatalf("first account_status = %v, want active", first["account_status"])
	}

	refreshed, err := m.RefreshProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed["account_status"] != "account_deletion_pending" {
		t.Fatalf("refreshed account_status = %v, want account_deletion_pending", refreshed["account_status"])
	}
	if refreshed["deletion_requested_at"] != "2026-12-02T03:30:00Z" {
		t.Fatalf("deletion_requested_at = %v", refreshed["deletion_requested_at"])
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, want 2", calls.Load())
	}
}

func TestProfileProjectsFennecIOSUsage(t *testing.T) {
	for _, test := range []struct {
		name  string
		value any
		known bool
	}{
		{"used", true, true},
		{"unused", false, true},
		{"legacy", nil, false},
		{"invalid", "true", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				data := map[string]any{"user_id": "owner"}
				if test.value != nil {
					data["has_used_fennec_ios"] = test.value
				}
				json.NewEncoder(w).Encode(map[string]any{"data": data})
			}))
			defer server.Close()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			manager := New(ctx, &memoryCredentials{token: "private"}, server.URL)
			if err := manager.Restore(ctx); err != nil {
				t.Fatal(err)
			}
			profile, err := manager.Profile(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if value, known := profile["has_used_fennec_ios"]; known != test.known || known && value != test.value {
				t.Fatalf("unexpected iOS usage: %v (present: %v)", value, known)
			}
		})
	}
}

func TestIOSProfileReportsClient(t *testing.T) {
	agents := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		agents <- req.UserAgent()
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]string{"user_id": "owner"}})
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for _, test := range []struct {
		manager *Manager
		iOS     bool
	}{
		{New(ctx, &memoryCredentials{token: "private"}, server.URL), false},
		{NewIOS(ctx, &memoryCredentials{token: "private"}, server.URL), true},
	} {
		if err := test.manager.Restore(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := test.manager.Profile(ctx); err != nil {
			t.Fatal(err)
		}
		if agent := <-agents; (agent == "Fennec-iOS") != test.iOS {
			t.Fatalf("unexpected profile User-Agent: %q", agent)
		}
	}
}
