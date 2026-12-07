package account

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBillingNoticeDismissalPersistsByAccountAndStage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences", "billing-notices.json")
	manager := New(context.Background(), nil, "https://api.runta.xyz")
	if err := manager.SetBillingNoticePath(path); err != nil {
		t.Fatal(err)
	}
	if err := manager.saveBillingNoticeLocked("integration/account-one", "low"); err != nil {
		t.Fatal(err)
	}
	restored := New(context.Background(), nil, "https://api.runta.xyz")
	if err := restored.SetBillingNoticePath(path); err != nil {
		t.Fatal(err)
	}
	if !restored.noticeDismissals["integration/account-one"]["low"] || restored.noticeDismissals["integration/account-one"]["critical"] || restored.noticeDismissals["integration/account-two"]["low"] {
		t.Fatalf("dismissal must survive restart without hiding other stages or accounts: %v", restored.noticeDismissals)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("notice preferences must be private: %v, %v", info, err)
	}
	restored.noticePath = filepath.Join(path, "not-a-directory", "notices.json")
	if err := restored.saveBillingNoticeLocked("integration/account-one", "critical"); err == nil || restored.noticeDismissals["integration/account-one"]["critical"] {
		t.Fatal("failed persistence must not dismiss the next stage")
	}
}

func TestBillingNoticePriority(t *testing.T) {
	for _, test := range []struct {
		name, plan, restriction, want string
		balance                       int64
		exhausted                     bool
	}{
		{"healthy", "", "", "", 5000, false},
		{"low boundary", "", "", "low", 1000, false},
		{"urgent boundary", "", "", "critical", 200, false},
		{"empty", "", "balance_exhausted", "exhausted", 0, false},
		{"manual beats empty", "", "manual", "manual", 0, false},
		{"payment beats plan", "pro", "payment_failed", "payment_failed", 0, true},
		{"funded plan hides balance", "starter", "", "", 0, false},
		{"exhausted plan", "starter", "balance_exhausted", "plan_exhausted", 0, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := map[string]any{"balance": test.balance, "currency": "USD", "plan": test.plan}
			if test.restriction != "" {
				result["access_state"] = "restricted"
				result["restriction_reason"] = test.restriction
			}
			addBillingNotice(result, map[string]any{"plan_exhausted": test.exhausted}, nil, time.Now())
			if result["billing_notice"] != test.want {
				t.Fatalf("got %v, want %s", result, test.want)
			}
		})
	}
}

func TestBillingNoticeUsesSevenCompleteDays(t *testing.T) {
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	usage := map[string]any{"freshness": "fresh", "daily_usage": []any{
		map[string]any{"date": "2026-12-06", "total_cost_minor": 14000},
		map[string]any{"date": "2026-11-29", "total_cost_minor": 9999999},
		map[string]any{"date": "2026-12-07", "total_cost_minor": 9999999},
	}}
	result := map[string]any{"balance": int64(5000), "currency": "USD"}
	addBillingNotice(result, nil, usage, now)
	if result["billing_notice"] != "low" || result["balance_hours"] != int64(60) {
		t.Fatalf("unexpected estimate: %v", result)
	}
	result = map[string]any{"currency": "USD"}
	addBillingNotice(result, nil, usage, now)
	if result["billing_notice"] != "" {
		t.Fatalf("unknown balance must not look exhausted: %v", result)
	}
}

func TestCancelledPlanWithNoBalanceNeedsNoUsageEstimate(t *testing.T) {
	result := map[string]any{"balance": int64(0), "currency": "USD", "plan": "pro", "plan_cancel_at_period_end": true}
	addBillingNotice(result, nil, nil, time.Now())
	if result["billing_notice"] != "plan_ending" || result["balance_hours"] != int64(0) {
		t.Fatalf("cancelled plan without credit must warn: %v", result)
	}
}
