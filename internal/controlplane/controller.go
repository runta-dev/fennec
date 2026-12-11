// Package controlplane is the shared application API for native and CLI clients.
// Clients receive public state only; credentials stay with the account manager.
package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/agent"
	"fennec/internal/connectivity"
	"fennec/internal/control"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type Controller struct {
	Additional         map[string]control.Handler
	Services           func() any
	Settings           func() any
	UpdateState        func() any
	PreparationBlocked func() bool
	UninstallState     func() any
	LoginAllowed       func() bool
	authActions        sync.Mutex
	Account            *account.Manager
	Connectivity       *connectivity.Monitor
	Prepare            func(context.Context, account.Principal, io.Writer) error
	Session            func(context.Context, account.Principal, string, string, SessionParams) (any, error)
	// FenbaseSession routes sessions.* to the active Fenbase context only when
	// the request explicitly targets Fenbase or a session bound to Fenbase.
	FenbaseEnabled      func() bool
	FenbaseSession      func(context.Context, string, json.RawMessage) (any, bool, error)
	FenbaseActive       func() bool
	FenbaseSessionOwned func(sessionID string) bool
	CloudConnection     func(epoch uint64) string
	UnreachableCause    func(epoch uint64) string
	RunningTerminal     func(epoch uint64, runtimeID string) *TerminalStatus
	RelayActiveCommands func() int
	mu                  sync.Mutex
	runtime             RuntimeState
	runtimeAgain        bool
	runtimeRetry        bool
	// FEN-620: the preparation in flight was cancelled because the network
	// went offline (cancelInFlightOffline), not by a person or a teardown.
	runtimeOfflineCancel bool
	// FEN-702 / FEN-1292: stop looping forever when the same preparation error
	// or step+error kind repeats consecutively; reset on success, manual retry,
	// or reconnect.
	lastFailureKey          string
	consecutiveFailures     int
	lastStepFailureKey      string
	consecutiveStepFailures int
	// preparation times one preparation, across its retries, for telemetry.
	preparation       preparationTiming
	runtimeGeneration uint64
	runtimeCancel     context.CancelFunc
	runtimeDone       chan struct{}
	runtimeWake       chan struct{}
	maintenance       bool
	cloudPaused       bool
	cloudPausedEpoch  uint64
	// replacing holds off preparation while services bound to a cloud computer
	// deleted outside Fennec are torn down (ReplaceDeletedRuntime).
	replacing bool
}

func (c *Controller) SetFenbase(enabled func() bool, active func() bool, session func(context.Context, string, json.RawMessage) (any, bool, error)) {
	c.mu.Lock()
	c.FenbaseEnabled = enabled
	c.FenbaseActive = active
	c.FenbaseSession = session
	c.mu.Unlock()
}

func (c *Controller) fenbaseActive() bool {
	c.mu.Lock()
	enabled, active := c.FenbaseEnabled, c.FenbaseActive
	c.mu.Unlock()
	return enabled != nil && enabled() && active != nil && active()
}

func (c *Controller) fenbaseSessionHandler() func(context.Context, string, json.RawMessage) (any, bool, error) {
	c.mu.Lock()
	enabled, session := c.FenbaseEnabled, c.FenbaseSession
	c.mu.Unlock()
	if enabled == nil || !enabled() {
		return nil
	}
	return session
}

func (c *Controller) fenbaseSessionOwned(sessionID string) bool {
	if sessionID == "" {
		return false
	}
	c.mu.Lock()
	owned := c.FenbaseSessionOwned
	c.mu.Unlock()
	return owned != nil && owned(sessionID)
}

func (c *Controller) fenbaseTargets(method string, raw json.RawMessage) bool {
	// An agent sign-in on the selected Fenbase service needs no cloud computer.
	if strings.HasPrefix(method, "agent.login.") {
		var hint struct {
			Backend string `json:"backend"`
		}
		return c.fenbaseActive() && json.Unmarshal(raw, &hint) == nil && hint.Backend == "fenbase"
	}
	if !strings.HasPrefix(method, "sessions.") {
		return false
	}
	if !c.fenbaseActive() {
		return false
	}
	operation := strings.TrimPrefix(method, "sessions.")
	return c.sessionTargetsFenbase(operation, raw)
}

func (c *Controller) sessionTargetsFenbase(operation string, raw json.RawMessage) bool {
	var hint struct {
		Backend           string `json:"backend"`
		ExpectedRuntimeID string `json:"expected_runtime_id"`
		SessionID         string `json:"session_id"`
	}
	if len(raw) > 0 && string(raw) != "null" {
		if json.Unmarshal(raw, &hint) != nil {
			return false
		}
	}
	if hint.Backend == "fenbase" || strings.HasPrefix(hint.ExpectedRuntimeID, "fenbase:") {
		return true
	}
	if hint.Backend == "" && hint.ExpectedRuntimeID == "" && isSessionScopedOperation(operation) && hint.SessionID != "" {
		return c.fenbaseSessionOwned(hint.SessionID)
	}
	return false
}

func isSessionScopedOperation(operation string) bool {
	switch operation {
	case "read", "peek", "send", "stop", "attach", "resume":
		return true
	default:
		return false
	}
}

func (c *Controller) Handlers() map[string]control.Handler {
	buildID := control.BuildID()
	executable, _ := os.Executable()
	handlers := map[string]control.Handler{
		"daemon.ping": func(context.Context, json.RawMessage) (any, error) {
			reply := map[string]any{"pid": os.Getpid(), "protocol": control.Version, "build_id": buildID, "executable": executable}
			if c.RelayActiveCommands != nil {
				reply["relay_active_commands"] = c.RelayActiveCommands()
			}
			return reply, nil
		},
		"state.get": func(context.Context, json.RawMessage) (any, error) {
			state := map[string]any{
				"account": c.Account.Snapshot(),
				"runtime": c.runtimeSnapshot(),
				"online":  c.Connectivity == nil || c.Connectivity.Online(),
			}
			if c.Services != nil {
				state["services"] = c.Services()
			}
			if c.Settings != nil {
				state["settings"] = c.Settings()
			}
			if c.UninstallState != nil {
				state["uninstall"] = c.UninstallState()
			}
			if c.UpdateState != nil {
				state["update"] = c.UpdateState()
			}
			return state, nil
		},
		"account.status":  func(context.Context, json.RawMessage) (any, error) { return c.Account.Snapshot(), nil },
		"account.profile": func(ctx context.Context, _ json.RawMessage) (any, error) { return c.Account.Profile(ctx) },
		"account.avatar": func(ctx context.Context, raw json.RawMessage) (any, error) {
			var request struct {
				URL    string `json:"url"`
				Pixels int    `json:"pixels"`
			}
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &request); err != nil {
					return nil, err
				}
			}
			path, err := c.Account.Avatar(ctx, request.URL, request.Pixels)
			if err != nil {
				return nil, err
			}
			return map[string]string{"path": path}, nil
		},
		"account.billing": func(ctx context.Context, _ json.RawMessage) (any, error) { return c.Account.Billing(ctx) },
		"account.plan":    func(ctx context.Context, _ json.RawMessage) (any, error) { return c.Account.Plan(ctx) },
		"account.plan.purchase": func(ctx context.Context, raw json.RawMessage) (any, error) {
			var request account.PlanPurchase
			if err := json.Unmarshal(raw, &request); err != nil {
				return nil, err
			}
			return c.Account.PurchasePlan(ctx, request)
		},
		"account.billing.dismiss": func(ctx context.Context, raw json.RawMessage) (any, error) {
			var request struct {
				Stage string `json:"stage"`
			}
			if err := json.Unmarshal(raw, &request); err != nil {
				return nil, err
			}
			return nil, c.Account.DismissBillingNotice(ctx, request.Stage)
		},
		"account.login": func(ctx context.Context, raw json.RawMessage) (any, error) {
			for !c.authActions.TryLock() {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(10 * time.Millisecond):
				}
			}
			defer c.authActions.Unlock()
			if c.LoginAllowed != nil && !c.LoginAllowed() {
				return nil, &control.Fault{Code: "uninstall_pending", Message: "Wait for uninstall to finish before signing in"}
			}
			if c.Account.Snapshot().Status == account.StatusPaired {
				return nil, &control.Fault{Code: "self_hosted_paired", Message: "Unpair your own cloud computer before signing in to Runta"}
			}
			var request struct {
				Reauthenticate bool `json:"reauthenticate"`
			}
			if len(raw) > 0 && json.Unmarshal(raw, &request) != nil {
				return nil, &control.Fault{Code: "invalid_params", Message: "Invalid login request"}
			}
			if request.Reauthenticate {
				state := c.Account.Reauthenticate(ctx)
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				return state, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return c.Account.Login(), nil
		},
		"account.pair_device": func(ctx context.Context, _ json.RawMessage) (any, error) {
			pairing, err := c.Account.PairDevice(ctx, "Fennec on iPhone")
			switch {
			case err == nil:
				return pairing, nil
			case errors.Is(err, account.ErrPairingRateLimited):
				return nil, &control.Fault{Code: "pairing_rate_limited", Message: "Too many sign-in codes from this network; try again in 15 minutes", Retryable: true}
			default:
				// The panel shows its own copy for this code; the message helps `fen control` diagnosis.
				return nil, &control.Fault{Code: "pairing_failed", Message: "Couldn't create a sign-in code: " + err.Error(), Retryable: true}
			}
		},
		"account.cancel": func(ctx context.Context, _ json.RawMessage) (any, error) {
			for !c.authActions.TryLock() {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(10 * time.Millisecond):
				}
			}
			defer c.authActions.Unlock()
			if err := c.Account.CancelAuthorization(ctx); err != nil {
				return nil, err
			}
			return c.Account.Snapshot(), nil
		},
		"account.logout": func(ctx context.Context, _ json.RawMessage) (any, error) {
			if err := c.Account.Logout(ctx); err != nil {
				return nil, &control.Fault{Code: "credentials_unavailable", Message: "Unable to update login credentials"}
			}
			return c.Account.Snapshot(), nil
		},
		"agents.list": func(context.Context, json.RawMessage) (any, error) { return agent.PanelList(agent.Discover()), nil },
		"state.wait": func(ctx context.Context, raw json.RawMessage) (any, error) {
			var request struct {
				Revision uint64 `json:"revision"`
			}
			if err := json.Unmarshal(raw, &request); err != nil {
				return nil, &control.Fault{Code: "invalid_params", Message: "revision required"}
			}
			changed := c.Account.Changes()
			snapshot := c.Account.Snapshot()
			if snapshot.Revision != request.Revision {
				return snapshot, nil
			}
			timer := time.NewTimer(20 * time.Second)
			defer timer.Stop()
			select {
			case <-changed:
			case <-timer.C:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			return c.Account.Snapshot(), nil
		},
	}
	if c.Prepare != nil {
		handlers["runtime.ensure"] = c.ensureRuntime
		handlers["runtime.retry"] = c.retryRuntime
		handlers["runtime.status"] = func(context.Context, json.RawMessage) (any, error) { return c.runtimeSnapshot(), nil }
	}
	for method, handler := range c.Additional {
		handlers[method] = handler
	}
	if c.Session != nil {
		for _, operation := range []string{"list", "refresh", "launch", "read", "peek", "send", "stop", "attach", "resume"} {
			handlers["sessions."+operation] = c.sessionHandler(operation)
		}
	}
	handlers["api.methods"] = func(context.Context, json.RawMessage) (any, error) {
		names := make([]string, 0, len(handlers))
		for name := range handlers {
			names = append(names, name)
		}
		sort.Strings(names)
		return names, nil
	}
	for name, handler := range handlers {
		if strings.HasPrefix(name, "uninstall.") || name == "state.get" || name == "daemon.ping" || name == "api.methods" || name == "account.status" || name == "account.login" || name == "account.cancel" || name == "settings.get" || name == "runtime.status" || name == "logs.export" {
			continue
		}
		handlers[name] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			epoch := c.Account.Snapshot().Epoch
			c.mu.Lock()
			blocked := c.maintenance || c.PreparationBlocked != nil && c.PreparationBlocked()
			cloudPaused := c.cloudPaused && c.cloudPausedEpoch == epoch
			c.mu.Unlock()
			if blocked {
				return nil, &control.Fault{Code: "uninstall_pending", Message: "Finish the pending uninstall before changing Fennec"}
			}
			if cloudPaused && (strings.HasPrefix(name, "sessions.") || strings.HasPrefix(name, "agent.login.")) && !c.fenbaseTargets(name, raw) {
				return nil, &control.Fault{Code: "cloud_disabled", Message: "Create a cloud computer to continue"}
			}
			return handler(ctx, raw)
		}
	}
	return handlers
}
