package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"fennec/internal/terminalstream"
	"io"
	"slices"
	"testing"
)

func TestDisableAgentAlwaysRemovesCredentials(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	manager := account.New(ctx, serviceCredentials{}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	lifecycle, _, epoch, _ := manager.Session()

	home := t.TempDir()
	if _, err := setup.AllowCloudCredentials(credentialConsentDir(home), "owner", []string{"codex"}, false); err != nil {
		t.Fatal(err)
	}

	toCloud, fromMac := io.Pipe()
	toMac, fromCloud := io.Pipe()
	var removals []setup.CloudProviderRemoval
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = terminalstream.ServeWithOperations(ctx, toCloud, fromCloud, nil, nil, nil, func(_ context.Context, op cloudops.Operation) (json.RawMessage, error) {
			if op.Kind == "cloud_provider_remove" && op.ProviderRemoval != nil {
				removals = append(removals, *op.ProviderRemoval)
				return json.Marshal(setup.CloudProviderRemovalReport{Removed: op.ProviderRemoval.Providers})
			}
			return json.RawMessage(`{}`), nil
		})
	}()
	transport := terminalstream.StartPipes(fromMac, toMac)
	t.Cleanup(func() {
		cancel()
		transport.Close()
		_ = fromMac.Close()
		_ = toCloud.Close()
		_ = fromCloud.Close()
		_ = toMac.Close()
		<-served
	})
	if err := transport.Ready(ctx); err != nil {
		t.Fatal(err)
	}

	s := newDaemonServices(home, manager)
	s.ctx, s.epoch, s.user = lifecycle, epoch, "owner"
	s.config = brokerConfiguration{RuntimeID: "owned"}
	s.selected = map[string]bool{"codex": true}
	s.channel = &terminalChannel{ctx: ctx, transport: transport}
	controller := &controlplane.Controller{Account: manager, Additional: map[string]control.Handler{}}

	// Even a legacy remove_provider:false payload must still remove credentials.
	raw := json.RawMessage(`{"agent":"codex","enabled":false,"cleanup":true,"remove_provider":false}`)
	if _, err := s.handlers(controller)["takeover.set"](ctx, raw); err != nil {
		t.Fatalf("takeover.set disable failed: %v", err)
	}
	if len(removals) != 1 || !slices.Equal(removals[0].Providers, []string{"codex"}) || !slices.Equal(removals[0].Agents, []string{"codex"}) {
		t.Fatalf("cloud_provider_remove calls = %+v, want single removal for codex", removals)
	}
	if setup.LoadCloudCredentialConsent(credentialConsentDir(home), "owner").Allows("codex") {
		t.Fatal("codex credential consent remained allowed after disable")
	}
	if s.selected["codex"] {
		t.Fatal("codex remained selected after disable")
	}
}

func TestDisableAgentReportsCredentialRemovalFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	manager := account.New(ctx, serviceCredentials{}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	lifecycle, _, epoch, _ := manager.Session()

	home := t.TempDir()
	s := newDaemonServices(home, manager)
	s.ctx, s.epoch, s.user = lifecycle, epoch, "owner"
	s.config = brokerConfiguration{RuntimeID: "owned"}
	s.selected = map[string]bool{"codex": true}
	controller := &controlplane.Controller{Account: manager, Additional: map[string]control.Handler{}}

	_, err := s.handlers(controller)["takeover.set"](ctx, json.RawMessage(`{"agent":"codex","enabled":false,"cleanup":true}`))
	var fault *control.Fault
	if !errors.As(err, &fault) || fault.Code != "provider_remove_failed" {
		t.Fatalf("err = %v, want provider_remove_failed fault", err)
	}
	if s.selected["codex"] {
		t.Fatal("codex remained selected after failed credential removal")
	}
}
