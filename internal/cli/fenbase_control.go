package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/fenbaselink"
	"fennec/internal/runta"
	"strings"
	"sync"
	"time"
)

// fenbaseControl gives Fennec Desktop and the menu bar the daemon's single
// Fenbase connection to the current context of the shared context file (the
// one fen login and fen context use write). Passwords stay in the private
// credentials file and this process; replies carry redacted servers only.
type fenbaseControl struct {
	home    string
	ctx     context.Context
	account *account.Manager

	mu      sync.Mutex
	link    *fenbaselink.Link
	stamp   string
	changed chan struct{}
}

func installFenbase(ctx context.Context, services *daemonServices, controller *controlplane.Controller) *fenbaseControl {
	h := &fenbaseControl{home: services.home, ctx: ctx, account: controller.Account, changed: make(chan struct{})}
	h.reload()
	services.fenbase = h
	controller.FenbaseSession = h.handleSession
	controller.FenbaseActive = h.active
	controller.Additional["fenbase.status"] = h.status
	controller.Additional["fenbase.connect"] = h.connect
	controller.Additional["fenbase.use"] = h.use
	controller.Additional["fenbase.logout"] = h.logout
	controller.Additional["fenbase.reload"] = func(context.Context, json.RawMessage) (any, error) {
		h.reload()
		return h.snapshot(), nil
	}
	controller.Additional["fenbase.call"] = h.call
	controller.Additional["fenbase.hosted.create"] = h.hostedCreate
	go func() {
		<-ctx.Done()
		h.replace(nil, "")
	}()
	return h
}

func (h *fenbaseControl) replace(link *fenbaselink.Link, stamp string) {
	h.mu.Lock()
	previous := h.link
	h.link, h.stamp = link, stamp
	changed := h.changed
	h.changed = make(chan struct{})
	h.mu.Unlock()
	if changed != nil {
		close(changed)
	}
	if previous != nil {
		previous.Close()
	}
	if link != nil {
		link.Start(h.ctx)
	}
}

func (h *fenbaseControl) notifyChanged() {
	h.mu.Lock()
	changed := h.changed
	h.changed = make(chan struct{})
	h.mu.Unlock()
	if changed != nil {
		close(changed)
	}
}

func (h *fenbaseControl) changes() <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.changed == nil {
		h.changed = make(chan struct{})
	}
	return h.changed
}

// reload connects to the current context. The daemon ignores FENBASE_URI and
// FENBASE_CONTEXT: those override one CLI command, not every client.
func (h *fenbaseControl) reload() {
	stamp := fenbaselink.Stamp(h.home)
	settings, err := fenbaselink.ResolveCurrent(h.home)
	if err != nil {
		h.replace(nil, stamp)
		return
	}
	link, err := fenbaselink.New(settings)
	if err != nil {
		h.replace(nil, stamp)
		return
	}
	h.replace(link, stamp)
}

// reloadIfChanged follows a login or switch the CLI made while this daemon
// missed the fenbase.reload call (for example because it was starting).
func (h *fenbaseControl) reloadIfChanged() {
	h.mu.Lock()
	stale := h.stamp != fenbaselink.Stamp(h.home)
	h.mu.Unlock()
	if stale {
		h.reload()
	}
}

func (h *fenbaseControl) current() *fenbaselink.Link {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.link
}

type fenbaseContextRow struct {
	Name    string `json:"name"`
	Server  string `json:"server"`
	Current bool   `json:"current"`
}

type fenbaseSnapshot struct {
	Configured bool                `json:"configured"`
	Context    string              `json:"context,omitempty"`
	Contexts   []fenbaseContextRow `json:"contexts"`
	Status     *fenbaselink.Status `json:"status,omitempty"`
	// Hosting reports whether Runta can create a hosted Fenbase server.
	Hosting string `json:"hosting"`
}

func (h *fenbaseControl) snapshot() fenbaseSnapshot {
	snapshot := fenbaseSnapshot{Hosting: fenbaseHostingState, Contexts: []fenbaseContextRow{}}
	if config, err := fenbaselink.LoadConfig(h.home); err == nil {
		snapshot.Context = config.CurrentContext
		for _, item := range config.Contexts {
			snapshot.Contexts = append(snapshot.Contexts, fenbaseContextRow{Name: item.Name, Server: item.Server, Current: item.Name == config.CurrentContext})
		}
	}
	if link := h.current(); link != nil {
		status := link.Status()
		snapshot.Configured, snapshot.Status = true, &status
	}
	return snapshot
}

func (h *fenbaseControl) status(context.Context, json.RawMessage) (any, error) {
	h.reloadIfChanged()
	return h.snapshot(), nil
}

// connect is fen login for Desktop and the menu bar: it verifies the
// connection string, saves it as a context and makes it current.
func (h *fenbaseControl) connect(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		URI              string `json:"uri"`
		Name             string `json:"name"`
		InsecureLoopback bool   `json:"insecure_loopback"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Enter a Fenbase connection string"}
	}
	settings := fenbaselink.Settings{URI: strings.TrimSpace(params.URI), InsecureLoopback: params.InsecureLoopback, Origin: "manual", Home: h.home}
	if !fenbaselink.HasPassword(settings.URI) {
		return nil, &control.Fault{Code: "invalid_uri", Message: "Use fennec://user:password@host[:port]/workspace"}
	}
	link, err := fenbaselink.New(settings)
	if err != nil {
		return nil, &control.Fault{Code: "invalid_uri", Message: "Use fennec://user:password@host[:port]/workspace"}
	}
	// Verify before saving so a mistyped password never replaces a working
	// connection. A server that is only unreachable right now is kept: the
	// link keeps retrying, as it does after any disconnect.
	verifyCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	link.Start(h.ctx)
	_, verifyErr := link.Wait(verifyCtx)
	link.Close()
	if verifyErr != nil && fenbaselink.Fatal(verifyErr) {
		return nil, &control.Fault{Code: "authentication_failed", Message: "Fenbase rejected this user name or password"}
	}
	if _, err := fenbaselink.Login(h.home, settings.URI, params.Name, params.InsecureLoopback, "manual"); err != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: err.Error()}
	}
	h.reload()
	return h.snapshot(), nil
}

func (h *fenbaseControl) use(_ context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &params); err != nil || params.Name == "" {
		return nil, &control.Fault{Code: "invalid_params", Message: "name is required"}
	}
	if err := fenbaselink.Use(h.home, params.Name); err != nil {
		return nil, &control.Fault{Code: "fenbase_context_not_found", Message: err.Error()}
	}
	h.reload()
	return h.snapshot(), nil
}

// logout forgets a context and its password; without a name, the current one.
func (h *fenbaseControl) logout(_ context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Name string `json:"name"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "name must be a string"}
		}
	}
	if params.Name == "" {
		config, err := fenbaselink.LoadConfig(h.home)
		if err != nil {
			return nil, err
		}
		params.Name = config.CurrentContext
	}
	if params.Name == "" {
		return h.snapshot(), nil
	}
	if err := fenbaselink.Delete(h.home, params.Name); err != nil {
		return nil, &control.Fault{Code: "fenbase_context_not_found", Message: err.Error()}
	}
	h.reload()
	return h.snapshot(), nil
}

// call forwards one Fenbase protocol operation over the shared connection.
// Session following stays with fen attach, which owns its cursor.
func (h *fenbaseControl) call(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Operation string          `json:"op"`
		Session   string          `json:"session"`
		Params    json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &params); err != nil || params.Operation == "" {
		return nil, &control.Fault{Code: "invalid_params", Message: "op is required"}
	}
	if params.Operation == "session.attach" || strings.HasPrefix(params.Operation, "auth.") {
		return nil, &control.Fault{Code: "invalid_params", Message: "operation is not available through fenbase.call"}
	}
	link := h.current()
	if link == nil {
		return nil, &control.Fault{Code: "fenbase_not_connected", Message: "Connect to Fenbase first"}
	}
	input := any(nil)
	if len(params.Params) > 0 {
		input = params.Params
	}
	callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var result json.RawMessage
	if err := link.Call(callCtx, params.Operation, params.Session, input, &result); err != nil {
		var fault *control.Fault
		if errors.As(err, &fault) {
			return nil, fault
		}
		return nil, &control.Fault{Code: "fenbase_call_failed", Message: err.Error(), Retryable: !fenbaselink.Fatal(err)}
	}
	return result, nil
}

// fenbaseHostingState is "available": Fennec provisions an isolated Runta cloud
// computer via the existing CreateRuntime flow, installs and starts Fenbase on
// loopback, and connects through the Runta SSH gateway.
const fenbaseHostingState = "available"

func (h *fenbaseControl) hostedCreate(ctx context.Context, raw json.RawMessage) (any, error) {
	if h.account == nil {
		return nil, &control.Fault{Code: "login_required", Message: "Sign in to Runta first"}
	}
	_, principal, _, ok := h.account.Session()
	if !ok {
		return nil, &control.Fault{Code: "login_required", Message: "Sign in to Runta first"}
	}
	token, isRunta := principal.RuntaToken()
	if !isRunta || strings.TrimSpace(token) == "" {
		return nil, &control.Fault{Code: "runta_account_required", Message: "Sign in to a Runta account to create a hosted Fenbase server"}
	}
	var params struct {
		Name      string `json:"name"`
		Workspace string `json:"workspace"`
		User      string `json:"user"`
		Context   string `json:"context"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "invalid parameters"}
		}
	}
	createCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	result, err := createHostedFenbase(createCtx, h.home, token, hostedCreateOptions{
		Name:      params.Name,
		Workspace: params.Workspace,
		User:      params.User,
		Context:   params.Context,
	})
	if err != nil {
		if runta.BillingRestricted(err) {
			return nil, &control.Fault{Code: "billing_restricted", Message: err.Error()}
		}
		return nil, &control.Fault{Code: "fenbase_hosted_create_failed", Message: err.Error()}
	}
	h.reload()
	return map[string]any{
		"runtime_id": result.RuntimeID,
		"context":    result.Context,
		"server":     result.Server,
		"uri":        result.URI,
		"snapshot":   h.snapshot(),
	}, nil
}
