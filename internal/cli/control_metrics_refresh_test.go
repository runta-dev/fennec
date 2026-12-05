package cli

import (
	"testing"
	"time"

	"fennec/internal/account"
)

func TestMetricsAPIRefreshCoalescesAndUsesDemand(t *testing.T) {
	now := time.Now()
	principal := account.Principal{Kind: account.PrincipalRunta, Token: "test-token"}
	services := &daemonServices{}
	first := services.beginMetricsAPIRefresh(now, principal, "runtime")
	if first == nil {
		t.Fatal("initial refresh was skipped")
	}
	if services.beginMetricsAPIRefresh(now.Add(time.Second), principal, "runtime") != nil {
		t.Fatal("UI and collector started duplicate requests")
	}
	first.finish(now, true)
	if services.beginMetricsAPIRefresh(now.Add(20*time.Second), principal, "runtime") != nil {
		t.Fatal("idle refresh did not reuse resource limits")
	}
	services.metricsDemandAt = now.Add(20 * time.Second)
	active := services.beginMetricsAPIRefresh(now.Add(20*time.Second), principal, "runtime")
	if active == nil {
		t.Fatal("opening the UI did not restore the active refresh interval")
	}
	active.finish(now.Add(20*time.Second), true)
	services.metricsDemandAt = now.Add(30 * time.Second)
	if services.beginMetricsAPIRefresh(now.Add(30*time.Second), principal, "runtime") != nil {
		t.Fatal("active UI refreshed before 15 seconds")
	}
	if services.beginMetricsAPIRefresh(now.Add(80*time.Second), principal, "runtime") == nil {
		t.Fatal("idle refresh did not resume after a minute")
	}
}

func TestMetricsAPIRefreshBackoffAndScope(t *testing.T) {
	now := time.Now()
	principal := account.Principal{Kind: account.PrincipalRunta, Token: "test-token"}
	services := &daemonServices{metricsDemandAt: now}
	refresh := services.beginMetricsAPIRefresh(now, principal, "runtime")
	for _, delay := range []time.Duration{5, 10, 20, 40, 60, 60} {
		if refresh == nil {
			t.Fatal("retry was skipped after its deadline")
		}
		refresh.finish(now, false)
		if refresh.retryAt.Sub(now) != delay*time.Second {
			t.Fatalf("retry delay = %s, want %s", refresh.retryAt.Sub(now), delay*time.Second)
		}
		if services.beginMetricsAPIRefresh(refresh.retryAt.Add(-time.Millisecond), principal, "runtime") != nil {
			t.Fatal("failed refresh retried before its deadline")
		}
		now = refresh.retryAt
		refresh = services.beginMetricsAPIRefresh(now, principal, "runtime")
	}
	refresh.finish(now, true)
	if refresh.failureDelay != 0 || !refresh.retryAt.IsZero() {
		t.Fatal("success did not clear failure backoff")
	}
	next := services.beginMetricsAPIRefresh(now, principal, "other-runtime")
	if next == nil || next == refresh {
		t.Fatal("runtime switch reused the old refresh")
	}
	principal.Token = "other-test-token"
	if changed := services.beginMetricsAPIRefresh(now, principal, "other-runtime"); changed == nil || changed == next {
		t.Fatal("account switch reused the pending refresh")
	}
}
