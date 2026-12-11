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

	// Enabling the switch allows active Fenbase sessions to handle requests.
	fenbaseEnabled = true
	got, err := handlers["sessions.list"](ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Fenbase sessions.list failed while signed out/paused: %v", err)
	}
	if got.(map[string]any)["source"] != "fenbase" {
		t.Fatalf("unexpected result: %+v", got)
	}
	fenbaseActive = false
	if _, err := handlers["sessions.list"](ctx, json.RawMessage(`{}`)); err == nil {
		t.Fatal("expected fallback to reject when Fenbase is inactive and cloud is paused")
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
