package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/agentcmd"
	"fennec/internal/fenbaselink"
	"fennec/internal/setup"
)

// Discovery stays on this Mac; only the explicitly selected credentials travel
// over the authenticated connection captured before discovery begins.
func (h *fenbaseControl) localImports(ctx context.Context, link *fenbaselink.Link, raw json.RawMessage) (any, error) {
	var input struct {
		Action string `json:"action"`
		Agent  string `json:"agent"`
	}
	if json.Unmarshal(raw, &input) != nil {
		return nil, errors.New("invalid import request")
	}
	scope := "fenbase:" + link.Status().Target + ":" + link.Status().User + ":" + link.Status().Workspace
	view := h.services.buildLocalProviderImportsView(ctx, scope)
	if input.Action == "" || input.Action == "list" {
		return view, nil
	}
	var files map[string]string
	var nativeSource *setup.ModelAccountsRequest
	var consentProviders []string
	switch input.Action {
	case "import_agent":
		found := false
		for _, item := range view.Agents {
			if item.Agent == input.Agent {
				found = true
			}
		}
		if !found {
			return nil, errors.New("agent is not signed in on this Mac")
		}
		source, err := setup.GatherNativeAccounts(ctx, h.home, []string{input.Agent})
		if err != nil {
			return nil, err
		}
		if setup.NativeAccountFromFiles(input.Agent, source.Files).Status != "signed_in" {
			return nil, errors.New("agent is not signed in on this Mac")
		}
		nativeSource = &source
		if !agentcmd.NativeOnly(input.Agent) {
			files = nativeAgentToMagpieFiles(input.Agent, source)
		}
		consentProviders = setup.NativeAgentCredentialProviders(source, input.Agent)
		if len(consentProviders) == 0 {
			if canonical := setup.CanonicalCredentialProvider(input.Agent); canonical != "" {
				consentProviders = []string{canonical}
			}
		}
	case "import_magpie":
		if !view.Magpie.Installed {
			return nil, errors.New("local provider manager is not installed")
		}
		var err error
		files, err = setup.GatherMagpieCredentials(h.home)
		if err != nil {
			return nil, err
		}
		consentProviders = importedMagpieProviders(files)
	default:
		return nil, errors.New("unsupported import action")
	}
	if len(files) > 0 {
		if err := setup.ValidateMagpieCredentials(files); err != nil {
			return nil, err
		}
	}
	if h.current() != link {
		return nil, errors.New("service changed; choose the import again")
	}
	if len(files) > 0 {
		var report setup.CredentialMigrationReport
		if err := link.Call(ctx, "providers.import", "", map[string]any{"files": files, "show_providers": importedMagpieProviders(files)}, &report); err != nil {
			return nil, err
		}
		if report.Received != len(files) {
			return nil, errors.New("provider import was not confirmed")
		}
		if len(consentProviders) == 0 {
			consentProviders = importedMagpieProviders(files)
		}
	}
	if nativeSource != nil {
		if err := link.Call(ctx, "provider.accounts", "", map[string]any{"accounts": *nativeSource}, nil); err != nil {
			return nil, err
		}
	}
	if len(consentProviders) > 0 {
		if _, err := setup.AllowCloudCredentials(credentialConsentDir(h.home), scope, consentProviders, true); err != nil {
			return nil, err
		}
	}
	view = h.services.buildLocalProviderImportsView(ctx, scope)
	if input.Action == "import_agent" {
		view.ImportedAgent = input.Agent
	} else {
		view.ImportedMagpie = true
	}
	return view, nil
}
