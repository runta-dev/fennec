package subscriptions

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestUsageResetCountsAreKnownOnlyForSupportedAccounts(t *testing.T) {
	for _, test := range []struct {
		provider, resets, failure string
		known                     bool
		count                     int
		credit                    string
	}{
		{"codex", `{"count":3,"each":[{"id":"first"},{"id":"second"}]}`, "", true, 3, "first"},
		{"codex", `{"count":0}`, "", true, 0, ""},
		{"codex", `{"count":2}`, "", true, 2, ""},
		{"codex", `{}`, "", false, 0, ""},
		{"codex", `null`, "", false, 0, ""},
		{"codex", `{"count":-1}`, "", false, 0, ""},
		{"codex", `{"count":3}`, "signed out", false, 0, ""},
		{"claude", `{"count":3,"each":[{"id":"first"}]}`, "", false, 0, ""},
	} {
		body := `{"data":[{"provider":"` + test.provider + `","user":"account","resets":` + test.resets + `,"error":"` + test.failure + `","windows":[{"name":"7 days","used":50}]}]}`
		rows, err := parseMagpieQuotas([]byte(body))
		if err != nil || len(rows) != 1 {
			t.Fatalf("%s: %v", body, err)
		}
		resets := rows[0].Resets
		if (resets != nil) != test.known || resets != nil && (resets.Count != test.count || resets.Credit != test.credit) {
			t.Fatalf("%s: %+v", body, resets)
		}
	}
}

func TestUsageResetConfirmedPinnedAndRefreshesSchedulerCache(t *testing.T) {
	var spent atomic.Bool
	var calls atomic.Int32
	var refreshes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			refreshes.Add(1)
		}
		count, used, credit := 3, 95, "first"
		if spent.Load() {
			count, used, credit = 2, 0, "second"
		}
		json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{
			"provider": "codex", "user": "business", "resets": map[string]any{"count": count, "each": []any{map[string]any{"id": credit}}},
			"windows": []any{map[string]any{"name": "7 days", "used": used}},
		}}})
	}))
	defer server.Close()
	oldUsage, oldSpend := usage, SpendUsageReset
	usage = newUsageReader(server.URL + "/quotas")
	t.Cleanup(func() { usage, SpendUsageReset = oldUsage, oldSpend })
	SpendUsageReset = func(ctx context.Context, home, account, credit string) (string, error) {
		calls.Add(1)
		if account != "business" || credit != "first" {
			t.Fatalf("wrong target %s %s", account, credit)
		}
		spent.Store(true)
		return "reset", nil
	}
	store := Store{Home: t.TempDir()}
	ctx := context.Background()
	before := store.SubscriptionUsage(ctx)
	if before.Providers[0].Windows[0].Left != 5 {
		t.Fatal(before)
	}
	in := UsageResetRequest{Provider: "codex", Account: "business", Credit: "first"}
	if _, err := store.ResetSubscriptionUsage(ctx, in); !errors.Is(err, ErrInvalid) || calls.Load() != 0 {
		t.Fatal("unconfirmed spent")
	}
	in.Confirmed = true
	store.Accounts = &SubscriptionAccountSnapshot{Providers: map[string]map[string]bool{"codex": {"business": false}}}
	blocked, err := store.ResetSubscriptionUsage(ctx, in)
	if err != nil || blocked.Code != "unavailable" || len(blocked.Usage.Providers) != 0 || calls.Load() != 0 {
		t.Fatal("disabled account accepted for reset")
	}
	store.Accounts = &SubscriptionAccountSnapshot{Providers: map[string]map[string]bool{"codex": {"business": true}}}
	for _, invalid := range []UsageResetRequest{
		{Provider: "claude", Account: "business", Credit: "first", Confirmed: true},
		{Provider: "codex", Account: "personal", Credit: "first", Confirmed: true},
		{Provider: "codex", Account: "business", Credit: "stale", Confirmed: true},
	} {
		store.ResetSubscriptionUsage(ctx, invalid)
		if calls.Load() != 0 {
			t.Fatal("invalid target spent")
		}
	}
	result, err := store.ResetSubscriptionUsage(ctx, in)
	if err != nil || result.Code != "reset" || calls.Load() != 1 || refreshes.Load() != 1 {
		t.Fatalf("%+v %v calls %d", result, err, calls.Load())
	}
	if result.Usage.Providers[0].Resets.Count != 2 || store.SubscriptionUsage(ctx).Providers[0].Windows[0].Left != 100 {
		t.Fatal("stale quota after reset")
	}
	if result, err = store.ResetSubscriptionUsage(ctx, in); err != nil || result.Code != "unavailable" || calls.Load() != 1 {
		t.Fatal("replay spent another credit")
	}
}

func TestUsageResetUnknownResultDoesNotRetry(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":[{"provider":"codex","user":"account","resets":{"count":1,"each":[{"id":"one"}]},"windows":[{"name":"7 days","used":50}]}]}`))
	}))
	defer server.Close()
	oldUsage, oldSpend := usage, SpendUsageReset
	usage = newUsageReader(server.URL + "/quotas")
	t.Cleanup(func() { usage, SpendUsageReset = oldUsage, oldSpend })
	calls := 0
	SpendUsageReset = func(context.Context, string, string, string) (string, error) {
		calls++
		return "", errors.New("secret vendor detail")
	}
	result, err := (Store{Home: t.TempDir()}).ResetSubscriptionUsage(context.Background(), UsageResetRequest{Provider: "codex", Account: "account", Credit: "one", Confirmed: true})
	if err != nil || result.Code != "unknown" || calls != 1 {
		t.Fatalf("%+v %v %d", result, err, calls)
	}
}
