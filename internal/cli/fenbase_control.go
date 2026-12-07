package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/fenbaselink"
	"strings"
	"sync"
	"time"
)

// fenbaseControl gives Fennec Desktop and the menu bar the daemon's single
// Fenbase connection. The connection string lives only in the private
// settings file and this process; replies carry the redacted target.
type fenbaseControl struct {
	home string
	ctx  context.Context

	mu   sync.Mutex
	link *fenbaselink.Link
}

func installFenbase(ctx context.Context, services *daemonServices, controller *controlplane.Controller) *fenbaseControl {
	h := &fenbaseControl{home: services.home, ctx: ctx}
	h.reload()
	controller.Additional["fenbase.status"] = h.status
	controller.Additional["fenbase.connect"] = h.connect
	controller.Additional["fenbase.disconnect"] = h.disconnect
	controller.Additional["fenbase.reload"] = func(context.Context, json.RawMessage) (any, error) {
		h.reload()
		return h.snapshot(), nil
	}
	controller.Additional["fenbase.call"] = h.call
	controller.Additional["fenbase.hosted.create"] = h.hostedCreate
	go func() {
		<-ctx.Done()
		h.replace(nil)
	}()
	return h
}

func (h *fenbaseControl) replace(link *fenbaselink.Link) {
	h.mu.Lock()
	previous := h.link
	h.link = link
	h.mu.Unlock()
	if previous != nil {
		previous.Close()
	}
	if link != nil {
		link.Start(h.ctx)
	}
}

// reload follows the settings file, which fen fenbase connect/disconnect write.
func (h *fenbaseControl) reload() {
	settings, err := fenbaselink.Load(h.home)
	if err != nil || settings.URI == "" {
		h.replace(nil)
		return
	}
	link, err := fenbaselink.New(settings)
	if err != nil {
		h.replace(nil)
		return
	}
	h.replace(link)
}

func (h *fenbaseControl) current() *fenbaselink.Link {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.link
}

type fenbaseSnapshot struct {
	Configured bool                `json:"configured"`
	Status     *fenbaselink.Status `json:"status,omitempty"`
	// Hosting reports whether Runta can create a hosted Fenbase server.
	Hosting string `json:"hosting"`
}

func (h *fenbaseControl) snapshot() fenbaseSnapshot {
	snapshot := fenbaseSnapshot{Hosting: fenbaseHostingState}
	if link := h.current(); link != nil {
		status := link.Status()
		snapshot.Configured, snapshot.Status = true, &status
	}
	return snapshot
}

func (h *fenbaseControl) status(context.Context, json.RawMessage) (any, error) {
	return h.snapshot(), nil
}

func (h *fenbaseControl) connect(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		URI              string `json:"uri"`
		InsecureLoopback bool   `json:"insecure_loopback"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, &control.Fault{Code: "invalid_params", Message: "Enter a Fenbase connection string"}
	}
	settings := fenbaselink.Settings{URI: strings.TrimSpace(params.URI), InsecureLoopback: params.InsecureLoopback, Origin: "manual", Source: fenbaselink.SourceSettings}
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
	if _, err := link.Wait(verifyCtx); err != nil && fenbaselink.Fatal(err) {
		link.Close()
		return nil, &control.Fault{Code: "authentication_failed", Message: "Fenbase rejected this user name or password"}
	}
	if err := fenbaselink.Save(h.home, settings); err != nil {
		link.Close()
		return nil, err
	}
	h.mu.Lock()
	previous := h.link
	h.link = link
	h.mu.Unlock()
	if previous != nil {
		previous.Close()
	}
	return h.snapshot(), nil
}

func (h *fenbaseControl) disconnect(context.Context, json.RawMessage) (any, error) {
	if err := fenbaselink.Clear(h.home); err != nil {
		return nil, err
	}
	h.replace(nil)
	return h.snapshot(), nil
}

// call forwards one Fenbase protocol operation over the shared connection.
// Session following stays with fen attach --fenbase, which owns its cursor.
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

// fenbaseHostingState is "unavailable" until Runta offers a hosted Fenbase
// service: Runta has generic runtimes and HTTP(S) ingress, but nothing that
// provisions a Fenbase server, creates its first account and returns a
// connection string. See docs/design/fen-1170-fenbase-menubar/runta-hosting.md.
const fenbaseHostingState = "unavailable"

func (h *fenbaseControl) hostedCreate(context.Context, json.RawMessage) (any, error) {
	return nil, &control.Fault{Code: "fenbase_hosting_unavailable", Message: "Runta cannot create a hosted Fenbase server yet. Enter a connection string instead."}
}
