package cloudops

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/subscriptions"
)

func TestProviderAccounts(t *testing.T) {
	for _, raw := range []string{`{}`, `null`, `{"providers":null}`, `{"providers":[{}]}`, `{"providers":[],"fileError":"offline"}`, `{`} {
		if providerAccounts([]byte(raw), time.Now()) != nil {
			t.Fatalf("invalid response considered authoritative: %s", raw)
		}
	}
	started := time.Now()
	snapshot := providerAccounts([]byte(`{"providers":[
		{"id":"codex","account":{"agent":"codex","logins":[
			{"user":"a","on":true,"active":false},{"user":"b","on":false,"active":true},{"user":"c"}
		]}},
		{"id":"custom","account":{"agent":"plugin:copilot","user":"login"}},
		{"id":"claude","off":true,"account":{"user":"old"}},
		{"id":"google","billingKind":"payg"}
	]}`), started)
	if snapshot == nil || snapshot.Started != started {
		t.Fatal("missing snapshot")
	}
	accounts := snapshot.Providers
	if !accounts["codex"]["a"] || accounts["codex"]["b"] || !accounts["codex"]["c"] ||
		!accounts["copilot"]["login"] || accounts["claude"] == nil || len(accounts["claude"]) != 0 || accounts["google"] != nil {
		t.Fatalf("unexpected provider accounts: %v", accounts)
	}
}

func TestAgyWindows(t *testing.T) {
	windows := agyWindows([]byte(`{"groups":[{"name":"Models","buckets":[
		{"name":"Gemini","remaining_fraction":0.25,"reset_time":"2026-12-30T01:00:00Z"},
		{"name":"Other","remaining_fraction":0},
		{"name":"Credits","remaining_amount":100},
		{"name":"Invalid","remaining_fraction":2},
		{"name":"Disabled","disabled":true,"remaining_fraction":1}
	]}]}`))
	if len(windows) != 2 || windows[0].Left != 25 || windows[0].Used != 75 || windows[0].ResetsAt.IsZero() || windows[1].Left != 0 {
		t.Fatalf("unexpected windows: %+v", windows)
	}
	for _, raw := range []string{`{"groups":[]}`, `{`, `{"error":"unavailable"}`} {
		if len(agyWindows([]byte(raw))) != 0 {
			t.Fatalf("unexpected reading for %s", raw)
		}
	}
}

func TestNativeUsageWithoutQuota(t *testing.T) {
	home := t.TempDir()
	ctx := context.Background()
	result := subscriptions.Usage{Providers: make([]subscriptions.ProviderUsage, 0, 2)}
	addNativeUsage(ctx, home, &result)
	if len(result.Providers) != 0 {
		t.Fatal("signed-out account appeared")
	}
	dir := filepath.Join(home, ".local/fennec/native/agy")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	token := `{"auth_method":"gcp","id_token_email":"private@example.test","project_id":"private-project","token":{"refresh_token":"private-refresh"}}`
	if err := os.WriteFile(filepath.Join(dir, "antigravity-oauth-token"), []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	cached := result.Providers[:1]
	addNativeUsage(ctx, home, &result)
	addNativeUsage(ctx, home, &result)
	if cached[0].Provider != "" || len(result.Providers) != 1 {
		t.Fatal("mutated cached slice or duplicated native row")
	}
	row := result.Providers[0]
	if row.Provider != "agy" || row.Plan != "Agent Platform" || row.Error != "" || row.Windows == nil || len(row.Windows) != 0 {
		t.Fatal("expected a signed-in account without quota data")
	}
	if data, err := json.Marshal(result); err != nil || strings.Contains(string(data), "private") {
		t.Fatal("invalid usage payload")
	}
}
