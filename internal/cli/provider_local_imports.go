package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/agent"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"fennec/internal/telemetry"
	"os"
	"sort"
	"strings"
	"time"
)

type localAgentImportView struct {
	Agent     string   `json:"agent"`
	Name      string   `json:"name"`
	Icon      string   `json:"icon"`
	Account   string   `json:"account"`
	Providers []string `json:"providers"`
	Imported  bool     `json:"imported"`
}

type localMagpieImportView struct {
	Installed bool     `json:"installed"`
	Providers []string `json:"providers,omitempty"`
	Count     int      `json:"count,omitempty"`
	Imported  bool     `json:"imported,omitempty"`
}

type localProviderImportsView struct {
	Agents         []localAgentImportView `json:"agents"`
	Magpie         localMagpieImportView  `json:"magpie"`
	ImportedAgent  string                 `json:"imported_agent,omitempty"`
	ImportedMagpie bool                   `json:"imported_magpie,omitempty"`
}

func localAgentIcon(id string) string {
	switch id {
	case "claude":
		return "claudecode-color.svg"
	case "agy":
		return "antigravity-color.svg"
	case "codex":
		return "codex-color.svg"
	case "pi":
		return "pi.svg"
	case "kimi":
		return "kimi-color.svg"
	case "zcode":
		return "zcode-color.svg"
	case "opencode":
		return "opencode.svg"
	case "grok":
		return "xai.svg"
	case "cursor":
		return "cursor.svg"
	default:
		return ""
	}
}

func localMagpieProviderIDs(files map[string]string) []string {
	seen := map[string]bool{}
	add := func(id string) {
		canonical := setup.CanonicalCredentialProvider(id)
		if canonical != "" {
			seen[canonical] = true
		}
	}
	if raw, ok := files["providers.json"]; ok && raw != "" {
		var providers map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &providers) == nil {
			for id := range providers {
				add(id)
			}
		}
	}
	if raw, ok := files["logins.json"]; ok && raw != "" {
		var entries []struct {
			Agent  string `json:"agent"`
			Hidden string `json:"hidden"`
		}
		if json.Unmarshal([]byte(raw), &entries) == nil {
			for _, entry := range entries {
				if entry.Hidden == "" {
					add(entry.Agent)
				}
			}
		}
	}
	if raw, ok := files["plugin-auth.json"]; ok && raw != "" {
		var plugins map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &plugins) == nil {
			for id := range plugins {
				add(id)
			}
		}
	}
	result := make([]string, 0, len(seen))
	for id := range seen {
		result = append(result, id)
	}
	sort.Strings(result)
	return result
}

func allProvidersAllowed(consent setup.CloudCredentialConsent, providers []string) bool {
	if len(providers) == 0 {
		return false
	}
	for _, p := range providers {
		if !consent.Allows(p) {
			return false
		}
	}
	return true
}

func (s *daemonServices) buildLocalProviderImportsView(ctx context.Context, user string) localProviderImportsView {
	consent := setup.LoadCloudCredentialConsent(credentialConsentDir(s.home), user)
	orderedAgents := []string{"codex", "claude", "agy", "pi", "kimi", "zcode", "opencode", "grok", "cursor"}
	source, _ := setup.GatherNativeAccounts(ctx, s.home, orderedAgents)
	agents := []localAgentImportView{}
	for _, id := range orderedAgents {
		view := setup.NativeAccountFromFiles(id, source.Files)
		if view.Status != "signed_in" || len(view.Accounts) == 0 {
			continue
		}
		providers := setup.NativeAgentCredentialProviders(source, id)
		if len(providers) == 0 {
			if canonical := setup.CanonicalCredentialProvider(id); canonical != "" {
				providers = []string{canonical}
			}
		}
		account := strings.TrimSpace(view.Accounts[0].Email)
		if account == "" {
			account = strings.TrimSpace(view.Accounts[0].Provider)
		}
		agents = append(agents, localAgentImportView{
			Agent:     id,
			Name:      agent.Name(id),
			Icon:      localAgentIcon(id),
			Account:   account,
			Providers: providers,
			Imported:  allProvidersAllowed(consent, providers),
		})
	}
	magpie := localMagpieImportView{
		Installed: installedMagpie(s.home, "/Applications", agent.ExecutableSearchPath(s.home)),
	}
	if magpie.Installed {
		if files, err := setup.GatherMagpieCredentials(s.home); err == nil {
			providers := localMagpieProviderIDs(files)
			magpie.Providers = providers
			magpie.Count = len(providers)
			magpie.Imported = allProvidersAllowed(consent, providers)
		}
	}
	return localProviderImportsView{Agents: agents, Magpie: magpie}
}

// nativeAgentToMagpieFiles converts a local native agent's gathered credentials
// into Magpie logins.json format so all cloud credentials are imported through
// cloud Magpie rather than written as raw native agent files.
func nativeAgentToMagpieFiles(agentID string, source setup.ModelAccountsRequest) map[string]string {
	var fileKey string
	switch agentID {
	case "codex":
		fileKey = "codex/auth.json"
	case "claude":
		fileKey = "claude/.credentials.json"
	case "kimi":
		fileKey = "kimi/credentials/kimi-code.json"
	case "grok":
		fileKey = "grok/auth.json"
	case "zcode":
		fileKey = "zcode/credentials.json"
	default:
		return nil
	}
	encoded, ok := source.Files[fileKey]
	if !ok || strings.TrimSpace(encoded) == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var auth any
	if json.Unmarshal(raw, &auth) != nil {
		return nil
	}
	view := setup.NativeAccountFromFiles(agentID, source.Files)
	user := agentID
	if len(view.Accounts) > 0 && strings.TrimSpace(view.Accounts[0].Email) != "" {
		user = strings.TrimSpace(view.Accounts[0].Email)
	}
	entries := []map[string]any{{
		"agent": agentID,
		"on":    true,
		"id":    "local-" + agentID,
		"user":  user,
		"auth":  auth,
	}}
	data, err := json.Marshal(entries)
	if err != nil {
		return nil
	}
	return map[string]string{"logins.json": base64.StdEncoding.EncodeToString(data)}
}

func (s *daemonServices) syncFilesToCloudMagpie(ctx context.Context, channel *terminalChannel, c *controlplane.Controller, files map[string]string, agents ...string) {
	agent := ""
	if len(agents) > 0 {
		agent = agents[0]
	}
	done := telemetry.BeginOnboarding("credential_import", agent)
	if len(files) == 0 {
		done(telemetry.Reason("not_found"))
		return
	}
	if channel == nil {
		done(telemetry.Reason("unavailable"))
		return
	}
	if transport := channel.peekAlive(); transport != nil && transport.Supports("magpie_credentials_sync") {
		step, cancel := context.WithTimeout(ctx, 15*time.Second)
		_, err := transport.Operate(step, cloudops.Operation{Kind: "magpie_credentials_sync", MagpieCredentials: files})
		cancel()
		done(err)
		go refreshCloudModelCatalog(context.Background(), s, c, nil)
		return
	}
	done(telemetry.Reason("unavailable"))
}

func installProviderLocalImports(s *daemonServices, c *controlplane.Controller) {
	c.Additional["providers.local_imports"] = func(request context.Context, raw json.RawMessage) (any, error) {
		var params struct {
			Action string `json:"action"`
			Agent  string `json:"agent"`
		}
		if len(raw) > 0 && json.Unmarshal(raw, &params) != nil {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid request"}
		}
		lifecycle, _, epoch, ok := s.account.Session()
		if !ok {
			return nil, &control.Fault{Code: "login_required", Message: "Sign in to Runta first"}
		}
		s.mu.Lock()
		user, current := s.user, s.epoch
		channel := s.channel
		s.mu.Unlock()
		if user == "" || current != epoch {
			return nil, &control.Fault{Code: "not_ready", Message: "Cloud computer is connecting", Retryable: true}
		}
		configDir := credentialConsentDir(s.home)
		switch params.Action {
		case "", "list":
			return s.buildLocalProviderImportsView(request, user), nil
		case "import_agent":
			if !map[string]bool{"codex": true, "claude": true, "pi": true, "kimi": true, "zcode": true, "cursor": true, "grok": true, "opencode": true, "agy": true}[params.Agent] {
				return nil, &control.Fault{Code: "invalid_params", Message: "Unsupported agent"}
			}
			source, err := setup.GatherNativeAccounts(request, s.home, []string{params.Agent})
			if err != nil {
				return nil, err
			}
			view := setup.NativeAccountFromFiles(params.Agent, source.Files)
			if view.Status != "signed_in" {
				return nil, &control.Fault{Code: "not_signed_in", Message: "Agent is not signed in on this Mac"}
			}
			providers := setup.NativeAgentCredentialProviders(source, params.Agent)
			if len(providers) == 0 {
				if canonical := setup.CanonicalCredentialProvider(params.Agent); canonical != "" {
					providers = []string{canonical}
				}
			}
			if _, err := setup.AllowCloudCredentials(configDir, user, providers, true); err != nil {
				return nil, err
			}
			// Always import into cloud Magpie (never bypass cloud Magpie by
			// writing raw native agent credential files).
			if magpieFiles := nativeAgentToMagpieFiles(params.Agent, source); len(magpieFiles) > 0 {
				s.syncFilesToCloudMagpie(request, channel, c, magpieFiles, params.Agent)
			}
			_ = os.Remove(checkpointPath(s.home))
			if c != nil {
				go func() { _, _ = c.Reconcile(lifecycle) }()
			}
			result := s.buildLocalProviderImportsView(request, user)
			result.ImportedAgent = params.Agent
			return result, nil
		case "import_magpie":
			if !installedMagpie(s.home, "/Applications", agent.ExecutableSearchPath(s.home)) {
				return nil, &control.Fault{Code: "not_installed", Message: "Magpie is not installed on this Mac"}
			}
			files, err := setup.GatherMagpieCredentials(s.home)
			if err != nil {
				return nil, err
			}
			providers := localMagpieProviderIDs(files)
			if len(providers) > 0 {
				if _, err := setup.AllowCloudCredentials(configDir, user, providers, true); err != nil {
					return nil, err
				}
			}
			s.syncFilesToCloudMagpie(request, channel, c, files)
			_ = os.Remove(checkpointPath(s.home))
			if c != nil {
				go func() { _, _ = c.Reconcile(lifecycle) }()
			}
			result := s.buildLocalProviderImportsView(request, user)
			result.ImportedMagpie = true
			return result, nil
		default:
			return nil, &control.Fault{Code: "invalid_params", Message: "Unsupported action"}
		}
	}
}

// importAgentProviderOnDemand imports and allows the local model provider
// credentials (from native agent sign-in or installed local Magpie) into cloud
// Magpie when the user enables Run in cloud.
func (s *daemonServices) importAgentProviderOnDemand(ctx context.Context, epoch uint64, agentID string, c *controlplane.Controller) {
	configAgent := agentID
	if configAgent == agent.CodexDesktopID {
		configAgent = "codex"
	}
	s.mu.Lock()
	channel, user, current := s.channel, s.user, s.epoch
	s.mu.Unlock()
	if current != epoch || user == "" {
		return
	}
	configDir := credentialConsentDir(s.home)
	seen := map[string]bool{}
	addProvider := func(p string) {
		if canonical := setup.CanonicalCredentialProvider(p); canonical != "" {
			seen[canonical] = true
		}
	}
	var nativeSource setup.ModelAccountsRequest
	var nativeErr error
	if source, err := setup.GatherNativeAccounts(ctx, s.home, []string{configAgent}); err == nil {
		nativeSource = source
		for _, p := range setup.NativeAgentCredentialProviders(source, configAgent) {
			addProvider(p)
		}
	} else {
		nativeErr = err
	}
	addProvider(configAgent)
	providers := make([]string, 0, len(seen))
	for p := range seen {
		providers = append(providers, p)
	}
	sort.Strings(providers)
	if len(providers) > 0 {
		_, _ = setup.AllowCloudCredentials(configDir, user, providers, true)
	}
	// Always import into cloud Magpie: prefer local Magpie store for this
	// provider when installed, otherwise convert the local native credential
	// into Magpie format and sync into cloud Magpie.
	synced := false
	if installedMagpie(s.home, "/Applications", agent.ExecutableSearchPath(s.home)) {
		if files, err := setup.GatherMagpieCredentials(s.home); err == nil && len(files) > 0 {
			consent := setup.LoadCloudCredentialConsent(configDir, user)
			scoped, _ := setup.ScopeMagpieStores(files, providers, consent)
			if len(scoped) > 0 {
				s.syncFilesToCloudMagpie(ctx, channel, c, scoped, configAgent)
				synced = true
			}
		}
	}
	if !synced {
		if magpieFiles := nativeAgentToMagpieFiles(configAgent, nativeSource); len(magpieFiles) > 0 {
			s.syncFilesToCloudMagpie(ctx, channel, c, magpieFiles, configAgent)
		} else {
			kind := "auth"
			if nativeErr != nil {
				kind = telemetry.ErrorKind(nativeErr)
			}
			telemetry.Onboarding("credential_import", "failed", configAgent, telemetry.Fields{"error": kind})
		}
	}
	_ = os.Remove(checkpointPath(s.home))
}

// disableAgentCleanup stops all running cloud sessions for agentID and, when
// removeProvider is true, removes its model provider credentials through cloud
// Magpie.
func (s *daemonServices) disableAgentCleanup(ctx context.Context, epoch uint64, agentID string, removeProvider bool, c *controlplane.Controller) {
	configAgent := agentID
	if configAgent == agent.CodexDesktopID {
		configAgent = "codex"
	}
	s.mu.Lock()
	channel, runtimeID, user, current := s.channel, s.config.RuntimeID, s.user, s.epoch
	s.mu.Unlock()
	if current != epoch {
		return
	}
	// 1. Stop all cloud sessions running for this agent.
	if channel != nil && runtimeID != "" {
		channel.mu.Lock()
		service := channel.service
		channel.mu.Unlock()
		if service != nil {
			step, cancel := context.WithTimeout(ctx, 15*time.Second)
			service.update(step)
			service.mu.Lock()
			var targets []struct {
				id      string
				address string
			}
			for _, session := range service.sessions {
				if session.Receipt.Agent != configAgent && session.Receipt.Agent != agentID {
					continue
				}
				state := strings.ToLower(strings.TrimSpace(session.Status))
				if state == "exited" || state == "finished" || state == "stopped" {
					continue
				}
				targets = append(targets, struct {
					id      string
					address string
				}{id: session.Receipt.SessionID, address: session.Receipt.Address})
			}
			service.mu.Unlock()
			for _, target := range targets {
				_ = service.handle(step, fenServiceRequest{Operation: "kill", RuntimeID: runtimeID, SessionID: target.id, Address: target.address})
			}
			cancel()
		}
	}
	// 2. When requested, revoke and prune this agent's model provider
	// credentials from cloud Magpie.
	if removeProvider && user != "" {
		configDir := credentialConsentDir(s.home)
		consent := setup.LoadCloudCredentialConsent(configDir, user)
		seen := map[string]bool{}
		addProvider := func(p string) {
			if canonical := setup.CanonicalCredentialProvider(p); canonical != "" {
				seen[canonical] = true
			}
		}
		addProvider(configAgent)
		for _, need := range consent.Needs {
			for _, a := range need.Agents {
				if a == configAgent || a == agentID {
					addProvider(need.Provider)
				}
			}
		}
		if source, err := setup.GatherNativeAccounts(ctx, s.home, []string{configAgent}); err == nil {
			for _, p := range setup.NativeAgentCredentialProviders(source, configAgent) {
				addProvider(p)
			}
		}
		providers := make([]string, 0, len(seen))
		for p := range seen {
			providers = append(providers, p)
		}
		sort.Strings(providers)
		if len(providers) > 0 {
			_, _ = setup.RevokeCloudCredentials(configDir, user, providers)
		}
		s.pruneCloudCredentialsNow(ctx, epoch, user)
		go refreshCloudModelCatalog(context.Background(), s, c, nil)
	}
}
