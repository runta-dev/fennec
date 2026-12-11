package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/control"
	"io"
	"testing"
)

func TestSessionCannotSubstituteAccountOrRuntime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	called := false
	c := &Controller{Account: manager, Session: func(_ context.Context, principal account.Principal, runtimeID, operation string, params SessionParams) (any, error) {
		called = true
		if principal.Token != "private" || runtimeID != "owned" || operation != "list" {
			t.Error("incorrect authoritative context")
		}
		return []any{}, nil
	}}
	c.runtime = RuntimeState{Epoch: manager.Snapshot().Epoch, RuntimeID: "owned", Stage: "ready"}
	handler := c.sessionHandler("list")
	for _, raw := range []string{`{"token":"other"}`, `{"runtime_id":"other"}`, `{} {}`, `{"unknown":1}`} {
		if _, err := handler(ctx, json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if called {
		t.Fatal("invalid request reached service")
	}
	if _, err := handler(ctx, json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("valid request not served")
	}
	if err := manager.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := handler(ctx, json.RawMessage(`{}`)); err == nil {
		t.Fatal("signed-out session request accepted")
	}
}

func TestFenbaseSessionHookBypassesRuntaLoginAndCloudPause(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{}, "")
	fenbaseEnabled := false
	fenbaseActive := true
	fenbaseCalls := 0
	c := &Controller{
		Account: manager,
		Session: func(context.Context, account.Principal, string, string, SessionParams) (any, error) {
			t.Fatal("Runta session handler should not be called while signed out or paused")
			return nil, nil
		},
		FenbaseActive: func() bool { return fenbaseActive },
		FenbaseSession: func(_ context.Context, operation string, _ json.RawMessage) (any, bool, error) {
			fenbaseCalls++
			if !fenbaseActive {
				return nil, false, nil
			}
			return map[string]any{"source": "fenbase", "op": operation}, true, nil
		},
	}
	c.cloudPaused = true
	c.cloudPausedEpoch = manager.Snapshot().Epoch
	handlers := c.Handlers()

	// When FenbaseEnabled is nil, Fenbase must not bypass cloudPaused or Runta login.
	var fault *control.Fault
	if _, err := handlers["sessions.list"](ctx, json.RawMessage(`{}`)); !errors.As(err, &fault) || fault.Code != "cloud_disabled" {
		t.Fatalf("expected cloud_disabled with nil FenbaseEnabled, got %v", err)
	}
	c.cloudPaused = false
	if _, err := handlers["sessions.list"](ctx, json.RawMessage(`{}`)); !errors.As(err, &fault) || fault.Code != "login_required" {
		t.Fatalf("expected login_required with nil FenbaseEnabled, got %v", err)
	}

	// When FenbaseEnabled returns false, Fenbase still must not bypass checks.
	c.FenbaseEnabled = func() bool { return fenbaseEnabled }
	c.cloudPaused = true
	if _, err := handlers["sessions.list"](ctx, json.RawMessage(`{}`)); !errors.As(err, &fault) || fault.Code != "cloud_disabled" {
		t.Fatalf("expected cloud_disabled with FenbaseEnabled=false, got %v", err)
	}
	if fenbaseCalls != 0 {
		t.Fatalf("FenbaseSession called %d times while disabled", fenbaseCalls)
	}

	// Enabling the switch alone must NOT hijack normal sessions.* requests
	// (e.g. Menubar or normal Desktop): they still hit cloudPaused/Runta login.
	fenbaseEnabled = true
	if _, err := handlers["sessions.list"](ctx, json.RawMessage(`{}`)); !errors.As(err, &fault) || fault.Code != "cloud_disabled" {
		t.Fatalf("expected cloud_disabled for normal sessions.list even when Fenbase is enabled, got %v", err)
	}
	if fenbaseCalls != 0 {
		t.Fatalf("FenbaseSession called %d times for normal sessions.list", fenbaseCalls)
	}

	// Explicit backend:"fenbase" (or fenbase:<ctx> runtime_id) routes to Fenbase
	// and bypasses Runta cloudPaused/login while enabled and active.
	got, err := handlers["sessions.list"](ctx, json.RawMessage(`{"backend":"fenbase"}`))
	if err != nil {
		t.Fatalf("explicit Fenbase sessions.list failed while signed out/paused: %v", err)
	}
	if got.(map[string]any)["source"] != "fenbase" {
		t.Fatalf("unexpected result: %+v", got)
	}
	fenbaseActive = false
	if _, err := handlers["sessions.list"](ctx, json.RawMessage(`{"backend":"fenbase"}`)); err == nil {
		t.Fatal("expected fallback to reject when Fenbase is inactive and cloud is paused")
	}
}

func TestSessionRoutingIsolatesLegacyAndFenbaseSessions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	fenbaseEnabled := true
	fenbaseActive := true
	var runtaOps []string
	var fenbaseOps []string
	ownedFenbase := map[string]bool{"11111111111141118111111111111111": true}

	c := &Controller{
		Account: manager,
		Session: func(_ context.Context, _ account.Principal, runtimeID, operation string, params SessionParams) (any, error) {
			runtaOps = append(runtaOps, operation+":"+params.SessionID+":"+runtimeID)
			return map[string]any{"backend": "runta", "op": operation}, nil
		},
		FenbaseEnabled:      func() bool { return fenbaseEnabled },
		FenbaseActive:       func() bool { return fenbaseActive },
		FenbaseSessionOwned: func(id string) bool { return ownedFenbase[id] },
		FenbaseSession: func(_ context.Context, operation string, raw json.RawMessage) (any, bool, error) {
			fenbaseOps = append(fenbaseOps, operation)
			return map[string]any{"backend": "fenbase", "op": operation}, true, nil
		},
	}
	c.runtime = RuntimeState{Epoch: manager.Snapshot().Epoch, RuntimeID: "rt-runta", Stage: "ready"}
	handlers := c.Handlers()

	// With Fenbase enabled AND active, all normal sessions.* (without explicit
	// backend:"fenbase" or fenbase: runtime) must stay on the legacy Runta backend.
	for _, tc := range []struct {
		method string
		params string
	}{
		{"sessions.list", `{}`},
		{"sessions.refresh", `{}`},
		{"sessions.read", `{"session_id":"calm-fox"}`},
		{"sessions.send", `{"session_id":"calm-fox","text":"hello"}`},
		{"sessions.stop", `{"session_id":"calm-fox"}`},
		{"sessions.resume", `{"session_id":"calm-fox"}`},
	} {
		got, err := handlers[tc.method](ctx, json.RawMessage(tc.params))
		if err != nil {
			t.Fatalf("%s failed: %v", tc.method, err)
		}
		if got.(map[string]any)["backend"] != "runta" {
			t.Fatalf("%s routed to %v, want runta", tc.method, got)
		}
	}
	if len(fenbaseOps) != 0 {
		t.Fatalf("Fenbase handler unexpectedly called for legacy sessions: %v", fenbaseOps)
	}

	// A session owned by Fenbase routes to Fenbase even without explicit backend.
	got, err := handlers["sessions.stop"](ctx, json.RawMessage(`{"session_id":"11111111111141118111111111111111"}`))
	if err != nil || got.(map[string]any)["backend"] != "fenbase" {
		t.Fatalf("owned Fenbase stop = %v, %v", got, err)
	}

	// Turning Fenbase off must reject both explicit and owned Fenbase sessions
	// with fenbase_disabled, never crossing over to Runta.
	fenbaseEnabled = false
	beforeRunta := len(runtaOps)
	var fault *control.Fault
	for _, tc := range []struct {
		method string
		params string
	}{
		{"sessions.list", `{"backend":"fenbase"}`},
		{"sessions.send", `{"session_id":"11111111111141118111111111111111","expected_runtime_id":"fenbase:demo","text":"hi"}`},
		{"sessions.stop", `{"session_id":"11111111111141118111111111111111"}`},
		{"sessions.read", `{"session_id":"11111111111141118111111111111111"}`},
		{"sessions.resume", `{"session_id":"11111111111141118111111111111111"}`},
	} {
		if _, err := handlers[tc.method](ctx, json.RawMessage(tc.params)); !errors.As(err, &fault) || fault.Code != "fenbase_disabled" {
			t.Fatalf("%s while disabled = %v, want fenbase_disabled", tc.method, err)
		}
	}
	if len(runtaOps) != beforeRunta {
		t.Fatalf("Fenbase operations crossed over to Runta after disable: %v", runtaOps[beforeRunta:])
	}

	// Conflicting backend + expected_runtime_id is rejected as runtime_mismatch.
	if _, err := handlers["sessions.stop"](ctx, json.RawMessage(`{"session_id":"calm-fox","backend":"runta","expected_runtime_id":"fenbase:demo"}`)); !errors.As(err, &fault) || fault.Code != "runtime_mismatch" {
		t.Fatalf("conflicting backend/runtime = %v, want runtime_mismatch", err)
	}
}

// Re-preparing the same computer (a retry, or a reconcile after a settings or
// credential change) must not refuse session operations: the broker serving
// that computer stays up while preparation runs.
func TestSessionsStayAvailableWhileTheSameComputerIsReprepared(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	c := &Controller{
		Account: manager,
		Prepare: func(ctx context.Context, _ account.Principal, _ io.Writer) error {
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		},
		Session: func(_ context.Context, _ account.Principal, runtimeID, _ string, _ SessionParams) (any, error) {
			return runtimeID, nil
		},
	}
	epoch := manager.Snapshot().Epoch
	c.runtime = RuntimeState{Epoch: epoch, RuntimeID: "owned", Stage: "failed"}
	if _, err := c.retryRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	<-started
	if state := c.runtimeSnapshot(); state.Stage != "preparing" || state.RuntimeID != "owned" {
		t.Fatalf("re-preparation dropped the computer: %+v", state)
	}
	got, err := c.sessionHandler("list")(ctx, json.RawMessage(`{}`))
	if err != nil || got != "owned" {
		t.Fatalf("sessions refused during re-preparation: %v %v", got, err)
	}
	close(release)

	// A new epoch (another principal) never inherits the previous computer.
	c.mu.Lock()
	c.runtime = RuntimeState{Epoch: epoch - 1, RuntimeID: "stale", Stage: "failed"}
	c.mu.Unlock()
	if _, err := c.ensureRuntime(ctx, nil); err != nil {
		t.Fatal(err)
	}
	<-started
	if state := c.runtimeSnapshot(); state.RuntimeID != "" {
		t.Fatalf("a new epoch inherited a computer: %+v", state)
	}
}

func TestSessionSendValidatesInput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager := account.New(ctx, &testCredentials{token: "private"}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	var sent []string
	c := &Controller{Account: manager, Session: func(_ context.Context, _ account.Principal, _, _ string, p SessionParams) (any, error) {
		sent = append(sent, p.Text)
		return map[string]bool{"ok": true}, nil
	}}
	c.runtime = RuntimeState{Epoch: manager.Snapshot().Epoch, RuntimeID: "owned", Stage: "ready"}
	handler := c.sessionHandler("send")
	for _, text := range []string{"", " ", "\n\n", "x\x00y"} {
		payload, _ := json.Marshal(map[string]any{"session_id": "calm-fox", "text": text})
		var fault *control.Fault
		if _, err := handler(ctx, payload); !errors.As(err, &fault) || fault.Code != "invalid_params" {
			t.Fatalf("text %q: want invalid_params fault, got %v", text, err)
		}
	}
	for _, text := range []string{"hello", "\r", "\n", "\r\n"} {
		payload, _ := json.Marshal(map[string]any{"session_id": "calm-fox", "text": text})
		if _, err := handler(ctx, payload); err != nil {
			t.Fatalf("text %q rejected: %v", text, err)
		}
	}
	if len(sent) != 4 {
		t.Fatalf("sent = %q, want 4 valid sends", sent)
	}
}
