package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/control"
	"fennec/internal/runta"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func waitForReadyRuntime(t *testing.T, c *Controller) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if st := c.RuntimeStatus(); !st.Running && st.Stage == "ready" {
			return
		}
	}
	t.Fatalf("runtime not ready: %+v", c.RuntimeStatus())
}

func TestUnreachableCauseAndBillingStatus(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	cause := ""
	c := &Controller{
		Account:          manager,
		CloudConnection:  func(uint64) string { return "unreachable" },
		UnreachableCause: func(uint64) string { return cause },
		runtime:          RuntimeState{Epoch: manager.Snapshot().Epoch, RuntimeID: "rt-1", Stage: "ready"},
	}
	for _, tc := range []struct{ cause, status string }{
		{"stopped", "cloud_unreachable"},
		{"paused", "cloud_unreachable"},
		{"deleted", "cloud_unreachable"},
		{"failed", "cloud_unreachable"},
		{"", "cloud_unreachable"},
		{"billing_restricted", "billing_restricted"},
	} {
		cause = tc.cause
		if st := c.RuntimeStatus(); st.Stage != "unreachable" || st.Error != tc.cause || st.Preparation["status"] != tc.status {
			t.Fatalf("cause=%q: got stage=%q error=%q prep=%v", tc.cause, st.Stage, st.Error, st.Preparation)
		}
	}
}

func TestEnsureAndRetryActWhileUnreachable(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var prepares atomic.Int32
	conn := "ready"
	block := make(chan struct{})
	close(block)
	c := &Controller{
		Account: manager,
		Prepare: func(_ context.Context, _ account.Principal, w io.Writer) error {
			prepares.Add(1)
			<-block
			_, _ = io.WriteString(w, `{"type":"runtime_progress","runtime_id":"rt-1","stage":"agents_installed","status":"ready"}`+"\n")
			return nil
		},
		CloudConnection: func(uint64) string { return conn },
	}
	h := c.Handlers()
	_, _ = h["runtime.ensure"](ctx, nil)
	waitForReadyRuntime(t, c)
	// No-op when reachable and ready.
	_, _ = h["runtime.ensure"](ctx, nil)
	if prepares.Load() != 1 {
		t.Fatalf("got %d prepares while reachable", prepares.Load())
	}
	// Acts when unreachable.
	conn = "unreachable"
	_, _ = h["runtime.ensure"](ctx, nil)
	conn = "ready"
	waitForReadyRuntime(t, c)
	if prepares.Load() != 2 {
		t.Fatalf("ensure did not act while unreachable (prepares=%d)", prepares.Load())
	}
	// Retry acts while unreachable; concurrent retry returns busy.
	block = make(chan struct{})
	conn = "unreachable"
	_, _ = h["runtime.retry"](ctx, nil)
	var fault *control.Fault
	if _, err := h["runtime.retry"](ctx, nil); !errors.As(err, &fault) || fault.Code != "busy" {
		t.Fatalf("expected busy fault, got %v", err)
	}
	close(block)
	conn = "ready"
	waitForReadyRuntime(t, c)
	if prepares.Load() != 3 {
		t.Fatalf("retry did not act while unreachable (prepares=%d)", prepares.Load())
	}
}

func TestLaunchAutoStartsStoppedAndPausedNeverBackground(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var prepares, launches atomic.Int32
	link := &fakeRuntimeLink{conn: "ready"}
	c := &Controller{
		Account: manager,
		Prepare: func(_ context.Context, _ account.Principal, w io.Writer) error {
			n := prepares.Add(1)
			if link.billingFails() {
				return &runta.APIError{Status: http.StatusPaymentRequired, Code: "balance_exhausted"}
			}
			if n > 1 {
				link.set("ready", "")
			}
			_, _ = io.WriteString(w, `{"type":"runtime_progress","runtime_id":"rt-1","stage":"agents_installed","status":"ready"}`+"\n")
			return nil
		},
		CloudConnection:  link.connection,
		UnreachableCause: link.unreachableCause,
		Services:         func() any { return map[string]any{"broker_ready": true} },
		Session: func(_ context.Context, _ account.Principal, _, _ string, _ SessionParams) (any, error) {
			launches.Add(1)
			return map[string]any{"ok": true}, nil
		},
	}
	h := c.Handlers()
	_, _ = h["runtime.ensure"](ctx, nil)
	waitForReadyRuntime(t, c)

	// Background Start never auto-starts a stopped runtime.
	link.set("unreachable", "stopped")
	bgCtx, bgCancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { c.Start(bgCtx); close(done) }()
	time.Sleep(50 * time.Millisecond)
	bgCancel()
	<-done
	if prepares.Load() != 1 {
		t.Fatalf("background Start auto-started (%d prepares)", prepares.Load())
	}

	raw, _ := json.Marshal(SessionParams{SessionID: strings.Repeat("a", 32), Agent: "claude"})
	// Explicit launch auto-starts stopped and paused runtimes.
	for i, c0 := range []string{"stopped", "paused"} {
		link.set("unreachable", c0)
		if _, err := h["sessions.launch"](ctx, raw); err != nil {
			t.Fatalf("launch on %s failed: %v", c0, err)
		}
		if prepares.Load() != int32(i+2) || launches.Load() != int32(i+1) {
			t.Fatalf("after %s: prepares=%d launches=%d", c0, prepares.Load(), launches.Load())
		}
	}

	// Network outage does not auto-start.
	link.set("unreachable", "")
	if _, err := h["sessions.launch"](ctx, raw); err != nil || prepares.Load() != 3 {
		t.Fatalf("network outage auto-started or erred: err=%v prepares=%d", err, prepares.Load())
	}

	// Billing-restricted state and 402 prepare failure return billing_restricted fault.
	for _, tc := range []struct {
		cause string
		fail  bool
	}{{"billing_restricted", false}, {"stopped", true}} {
		link.set("unreachable", tc.cause)
		link.mu.Lock()
		link.failBilling = tc.fail
		link.mu.Unlock()
		var fault *control.Fault
		if _, err := h["sessions.launch"](ctx, raw); !errors.As(err, &fault) || fault.Code != "billing_restricted" || strings.Contains(fault.Message, "Fennec > Account > Choose a Runta saving plan") || !strings.Contains(fault.Message, "https://dashboard.runta.com/usage?view=plans") || !strings.Contains(fault.Message, "https://dashboard.runta.com/billing") || !strings.Contains(fault.Message, "fen runtime start") {
			t.Fatalf("case %+v: expected billing_restricted fault, got %v", tc, err)
		}
	}

	if got := BillingRestrictedMessage("https://dashboard.runta.xyz/"); !strings.Contains(got, "https://dashboard.runta.xyz/usage?view=plans") || !strings.Contains(got, "https://dashboard.runta.xyz/billing") || strings.Contains(got, "Fennec > Account") {
		t.Fatalf("custom dashboard URL: got %q", got)
	}
	if got := BillingRestrictedMessage(""); !strings.Contains(got, "https://dashboard.runta.com/usage?view=plans") || !strings.Contains(got, "https://dashboard.runta.com/billing") {
		t.Fatalf("default dashboard URL: got %q", got)
	}
}

// fakeRuntimeLink is the cloud connection a test reports. Preparation runs on
// its own goroutine and sets it back to ready while the test changes it, so it
// sits behind a lock (FEN-1251: go test -race).
type fakeRuntimeLink struct {
	mu          sync.Mutex
	conn, cause string
	failBilling bool
}

func (l *fakeRuntimeLink) set(conn, cause string) {
	l.mu.Lock()
	l.conn, l.cause = conn, cause
	l.mu.Unlock()
}

func (l *fakeRuntimeLink) connection(uint64) string { l.mu.Lock(); defer l.mu.Unlock(); return l.conn }

func (l *fakeRuntimeLink) unreachableCause(uint64) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cause
}

func (l *fakeRuntimeLink) billingFails() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.failBilling }
