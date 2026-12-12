package cli

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"fennec/internal/account"
	"fennec/internal/runta"
)

type metricsAPITransport func(*http.Request) (*http.Response, error)

func (f metricsAPITransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// The resource limits request keeps its own budget after the metrics answer
// that started it has gone (FEN-1358): a canceled parent must not fail it.
func TestMetricsAPIRefreshOutlivesTheAnswer(t *testing.T) {
	principal := account.Principal{Kind: account.PrincipalRunta, Token: "test-token"}
	services := &daemonServices{}
	refresh := services.beginMetricsAPIRefresh(time.Now(), principal, "runtime")
	client := &runta.Client{Endpoint: "https://example.invalid", HTTP: &http.Client{Transport: metricsAPITransport(func(req *http.Request) (*http.Response, error) {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		if deadline, ok := req.Context().Deadline(); !ok || time.Until(deadline) > metricsAPIBudget {
			t.Errorf("request deadline = %v, %v", deadline, ok)
		}
		body := `{"data":{"id":"runtime","resources":{"current":{"memory_mib":4096},"requests":{"memory_mib":2048,"vcpus":2},"limits":{"memory_mib":16384,"vcpus":8}}}}`
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	answer, cancel := context.WithCancel(context.Background())
	cancel()
	services.refreshMetricsAPI(context.WithoutCancel(answer), refresh, client, "runtime")
	if refresh.pending || refresh.succeededAt.IsZero() {
		t.Fatalf("refresh did not finish successfully: %+v", refresh)
	}
	if services.metricsRuntimeID != "runtime" || services.metricsMinMiB != 2048 || services.metricsCurMiB != 4096 || services.metricsMaxMiB != 16384 || services.metricsVCPUs != 8 {
		t.Fatalf("limits not stored: %q %d %d %d %d", services.metricsRuntimeID, services.metricsMinMiB, services.metricsCurMiB, services.metricsMaxMiB, services.metricsVCPUs)
	}
}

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
