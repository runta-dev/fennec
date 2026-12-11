package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/agent"
	"fennec/internal/agentcmd"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"fennec/internal/telemetry"
	"fmt"
	"log"
	"os"
	"slices"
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
	case "opencode":
		return openCodeToMagpieFiles(source)
	case "pi":
		return piToMagpieFiles(source)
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

// importedMagpieProviders names the Magpie providers whose sign-ins or
// settings an import carries: the logins' agents and providers.json ids.
func importedMagpieProviders(files map[string]string) []string {
	seen := map[string]bool{}
	if raw, err := base64.StdEncoding.DecodeString(files["logins.json"]); err == nil {
		var logins []struct {
			Agent string `json:"agent"`
		}
		if json.Unmarshal(raw, &logins) == nil {
			for _, login := range logins {
				seen[login.Agent] = login.Agent != ""
			}
		}
	}
	if raw, err := base64.StdEncoding.DecodeString(files["providers.json"]); err == nil {
		var doc struct {
			Providers []struct {
				ID string `json:"id"`
			} `json:"providers"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			for _, provider := range doc.Providers {
				seen[provider.ID] = provider.ID != ""
			}
		}
	}
	ids := []string{}
	for id, ok := range seen {
		if ok {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (s *daemonServices) syncFilesToCloudMagpie(ctx context.Context, channel *terminalChannel, c *controlplane.Controller, files map[string]string, agents ...string) error {
	agent := ""
	if len(agents) > 0 {
		agent = agents[0]
	}
	done := telemetry.BeginOnboarding("credential_import", agent)
	var err error
	defer func() {
		done(err)
		if err != nil {
			log.Printf("provider import: agent=%s failed: %v", agent, err)
		}
	}()
	if len(files) == 0 {
		err = fmt.Errorf("no provider credentials to import")
		return err
	}
	if channel == nil {
		err = fmt.Errorf("cloud provider import unavailable")
		return err
	}
	transport := channel.peekAlive()
	if transport == nil || !transport.Supports("magpie_credentials_sync") {
		err = fmt.Errorf("cloud provider import unavailable")
		return err
	}
	step, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var raw json.RawMessage
	var metrics map[string]float64
	// Every caller is an explicit import (the Agents confirmation or the
	// Providers tab), so a provider the cloud had hidden is shown again.
	raw, metrics, err = transport.OperateMeasured(step, cloudops.Operation{Kind: "magpie_credentials_sync", MagpieCredentials: files, ShowProviders: importedMagpieProviders(files)})
	log.Printf("agent enable: agent=%s stage=credential_sync timings_ms=%v error_kind=%s", agent, metrics, telemetry.ErrorKind(err))
	if err != nil {
		return err
	}
	var report setup.CredentialMigrationReport
	if json.Unmarshal(raw, &report) != nil || report.Received != len(files) {
		err = fmt.Errorf("cloud provider import was not confirmed")
		return err
	}
	go refreshCloudModelCatalog(context.Background(), s, c, nil)
	return nil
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
				if err := s.syncFilesToCloudMagpie(request, channel, c, magpieFiles, params.Agent); err != nil {
					return nil, err
				}
			}
			s.resendNativeSignIn(params.Agent)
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
			if err := s.syncFilesToCloudMagpie(request, channel, c, files); err != nil {
				return nil, err
			}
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
func (s *daemonServices) importAgentProviderOnDemand(ctx context.Context, epoch uint64, agentID string, c *controlplane.Controller) error {
	started := time.Now()
	defer func() {
		log.Printf("agent enable: agent=%s stage=import_and_configure elapsed_ms=%d", agentID, time.Since(started).Milliseconds())
	}()
	configAgent := agentID
	if configAgent == agent.CodexDesktopID {
		configAgent = "codex"
	}
	s.mu.Lock()
	channel, user, current := s.channel, s.user, s.epoch
	s.mu.Unlock()
	if current != epoch || user == "" {
		return fmt.Errorf("account services are not ready")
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
	} else {
		nativeErr = err
	}
	nativeOnly := agentcmd.NativeOnly(configAgent)
	var rawMagpieFiles map[string]string
	if !nativeOnly {
		rawMagpieFiles = nativeAgentToMagpieFiles(configAgent, nativeSource)
	}
	view := setup.NativeAccountFromFiles(configAgent, nativeSource.Files)
	if configAgent == "pi" || configAgent == "opencode" {
		routes := setup.ConfiguredAgentRoutes(s.home, []setup.Agent{{ID: configAgent, Version: "latest"}})
		if len(routes) == 1 && routes[0].Model != "" {
			addProvider(providerOfModel(routes[0].Model))
		}
		if len(seen) == 0 {
			for _, p := range setup.NativeAgentCredentialProviders(nativeSource, configAgent) {
				if !strings.EqualFold(p, "magpie") {
					addProvider(p)
				}
			}
		}
		if len(seen) == 0 {
			for _, p := range importedMagpieProviders(rawMagpieFiles) {
				if !strings.EqualFold(p, "magpie") {
					addProvider(p)
				}
			}
		}
		if len(seen) == 0 {
			for _, acct := range view.Accounts {
				if !strings.EqualFold(acct.Provider, "magpie") {
					addProvider(acct.Provider)
				}
			}
		}
	} else {
		nativeProviders := setup.NativeAgentCredentialProviders(nativeSource, configAgent)
		if len(nativeProviders) == 1 {
			addProvider(nativeProviders[0])
		} else {
			addProvider(configAgent)
		}
	}
	providers := make([]string, 0, len(seen))
	for p := range seen {
		providers = append(providers, p)
	}
	sort.Strings(providers)
	if len(providers) > 0 {
		if _, err := setup.AllowCloudCredentials(configDir, user, providers, true); err != nil {
			return err
		}
	}
	// Native-only agents (agy, cursor) never route through cloud Magpie; they
	// sync their own credentials directly via native credential sync.
	if nativeOnly {
		if view.Status != "signed_in" {
			kind := "auth"
			if nativeErr != nil {
				kind = telemetry.ErrorKind(nativeErr)
			}
			telemetry.Onboarding("credential_import", "failed", configAgent, telemetry.Fields{"error": kind, "rpc_code": "credentials_required", "credential_state": agentCredentialState(view.Status, nativeErr != nil || nativeSource.NativeProblems[configAgent] != "")})
			return &control.Fault{Code: "credentials_required", Message: "Sign in to the agent first"}
		}
		s.resendNativeSignIn(configAgent)
		_ = os.Remove(checkpointPath(s.home))
		telemetry.Onboarding("credential_import", "succeeded", configAgent, nil)
		return nil
	}
	// The confirmed agent's own sign-in is the primary source. A local
	// gateway with empty stores must not suppress that import.
	consent := setup.LoadCloudCredentialConsent(configDir, user)
	files, _ := setup.ScopeMagpieStores(rawMagpieFiles, providers, consent)
	if !hasImportableMagpieCredentials(files) {
		files = nil
	}
	if len(files) == 0 && installedMagpie(s.home, "/Applications", agent.ExecutableSearchPath(s.home)) {
		if local, err := setup.GatherMagpieCredentials(s.home); err == nil {
			scoped, _ := setup.ScopeMagpieStores(local, providers, consent)
			if hasImportableMagpieCredentials(scoped) {
				files = scoped
			}
		}
	}
	// Confirm authorizes this scoped payload. When the wanted model is known,
	// let the cloud sync and verify it in one resident request; no stale cache
	// is used as evidence of successful configuration.
	if len(files) > 0 && newDesktopSettings(s.home).value.magpieFor(configAgent) && agentID != agent.CodexDesktopID {
		route, err := confirmedAgentRoute(s.home, user, configAgent, providers, nativeSource)
		if err != nil {
			return err
		}
		if route.Problem == "" && modelOfProviders(route.Model, providers) && channel != nil {
			if transport := channel.peekAlive(); transport != nil && transport.Supports("enable_agent_sync") {
				configured, err := s.syncConfirmedAgent(ctx, epoch, user, route, files, transport, c)
				if err != nil {
					return err
				} // Never replay an uncertain mutation.
				s.resendNativeSignIn(configAgent)
				_ = os.Remove(checkpointPath(s.home))
				go refreshCloudModelCatalog(context.Background(), s, c, nil)
				if configured {
					return nil
				}
				// An explicit model_unavailable result proves sync completed
				// but the newly imported provider has not listed this model.
				// Retain the bounded catalog wait/fallback without reimporting.
				return s.configureConfirmedAgent(ctx, epoch, route, providers, c)
			}
		}
	}
	if len(files) > 0 {
		if err := s.syncFilesToCloudMagpie(ctx, channel, c, files, configAgent); err != nil {
			return err
		}
		s.resendNativeSignIn(configAgent)
	} else if view.Status == "signed_in" {
		telemetry.Onboarding("credential_import", "failed", configAgent, telemetry.Fields{"error": "provider", "rpc_code": "provider_import_unsupported", "credential_state": "signed_in"})
		return &control.Fault{Code: "provider_import_unsupported", Message: "Couldn't import this sign-in automatically. Add the provider in Providers"}
	} else {
		kind := "auth"
		if nativeErr != nil {
			kind = telemetry.ErrorKind(nativeErr)
		}
		telemetry.Onboarding("credential_import", "failed", configAgent, telemetry.Fields{"error": kind, "rpc_code": "credentials_required", "credential_state": agentCredentialState(view.Status, nativeErr != nil || nativeSource.NativeProblems[configAgent] != "")})
		return &control.Fault{Code: "credentials_required", Message: "Sign in to the agent first"}
	}
	_ = os.Remove(checkpointPath(s.home))
	if newDesktopSettings(s.home).value.magpieFor(configAgent) && agentID != agent.CodexDesktopID {
		route, err := confirmedAgentRoute(s.home, user, configAgent, providers, nativeSource)
		if err != nil {
			return err
		}
		return s.configureConfirmedAgent(ctx, epoch, route, providers, c)
	}
	return nil
}

// disableAgentCleanup stops all running cloud sessions for agentID and removes
// its model provider credentials through cloud Magpie.
func (s *daemonServices) disableAgentCleanup(ctx context.Context, epoch uint64, agentID string, c *controlplane.Controller) error {
	configAgent := agentID
	if configAgent == agent.CodexDesktopID {
		configAgent = "codex"
	}
	s.mu.Lock()
	channel, runtimeID, user, current := s.channel, s.config.RuntimeID, s.user, s.epoch
	s.mu.Unlock()
	if current != epoch {
		return nil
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
	// 2. Revoke and prune this agent's model provider credentials from cloud
	// Magpie.
	if user != "" {
		// FEN-1264: removing deletes the agent's sign-ins on the cloud too,
		// not only the copies the Mac sent.
		err := s.removeCloudProvider(ctx, epoch, user, configAgent, configAgent, agentID)
		if err != nil {
			log.Printf("provider remove: agent=%s failed: %v", configAgent, err)
		}
		go refreshCloudModelCatalog(context.Background(), s, c, nil)
		return err
	}
	return nil
}

// resendNativeSignIn has the live sync push the agent's own sign-in now
// (credentialSync.resend). An imported account of an agent signed out on
// the cloud is otherwise dropped by Magpie until the next preparation.
func (s *daemonServices) resendNativeSignIn(agent string) {
	s.mu.Lock()
	live := s.liveCredentials
	s.mu.Unlock()
	if live != nil {
		live.resend(agent)
	}
}

// nativeSignInSync is how the live sync's latest push of agent's own sign-in
// went, as the schema's native_sync word (FEN-1346).
func (s *daemonServices) nativeSignInSync(agent string) string {
	s.mu.Lock()
	live := s.liveCredentials
	s.mu.Unlock()
	if live == nil {
		return "not_running"
	}
	return live.outcome(agent)
}

// agentCredentialProviders are the consent providers (canonical) that carry
// an agent's sign-ins: its own, what consent recorded it uses, and what its
// sign-in on this Mac names.
func (s *daemonServices) agentCredentialProviders(ctx context.Context, user string, agents ...string) []string {
	consent := setup.LoadCloudCredentialConsent(credentialConsentDir(s.home), user)
	seen := map[string]bool{}
	add := func(p string) {
		if canonical := setup.CanonicalCredentialProvider(p); canonical != "" {
			seen[canonical] = true
		}
	}
	for _, id := range agents {
		if id == "" {
			continue
		}
		add(id)
		for _, need := range consent.Needs {
			if slices.Contains(need.Agents, id) {
				add(need.Provider)
			}
		}
		if source, err := setup.GatherNativeAccounts(ctx, s.home, []string{id}); err == nil {
			for _, p := range setup.NativeAgentCredentialProviders(source, id) {
				add(p)
			}
		}
	}
	providers := make([]string, 0, len(seen))
	for p := range seen {
		providers = append(providers, p)
	}
	sort.Strings(providers)
	return providers
}

// removeCloudProvider makes "Remove provider" a real removal (FEN-1264): the
// Mac stops copying the provider (its consent grant is revoked, so only a new
// import brings it back), the copies the Mac sent are pruned, and the cloud
// deletes every credential of the provider and its agent, its own sign-ins
// included, along with Magpie's hidden state for it. providerID is the Magpie
// provider; agent is the agent whose sign-in it serves ("" for none).
func (s *daemonServices) removeCloudProvider(ctx context.Context, epoch uint64, user, providerID, agent string, aliases ...string) error {
	started := time.Now()
	consentProviders := s.agentCredentialProviders(ctx, user, append([]string{providerID, agent}, aliases...)...)
	if len(consentProviders) > 0 {
		directory := credentialConsentDir(s.home)
		consent, err := setup.RevokeCloudCredentials(directory, user, consentProviders)
		if err != nil {
			return err
		}
		// No consent prune here (FEN-1264): it removed every provider the
		// Mac had copied outside the allowed set, not only this one. The
		// removal below is the only deletion, and the revocation counts as
		// confirmed so no later prune acts on it.
		confirmed := slices.DeleteFunc(slices.Clone(consent.Confirmed), func(p string) bool { return slices.Contains(consentProviders, p) })
		if err := setup.ConfirmCloudCredentialPrune(directory, user, confirmed); err != nil {
			return err
		}
	}
	s.mu.Lock()
	channel, current := s.channel, s.epoch
	s.mu.Unlock()
	if channel == nil || current != epoch {
		return fmt.Errorf("cloud computer is connecting")
	}
	transport := channel.peekAlive()
	if transport == nil {
		return fmt.Errorf("cloud computer is connecting")
	}
	if !transport.Supports("cloud_provider_remove") {
		return fmt.Errorf("cloud computer is updating")
	}
	removal := setup.CloudProviderRemoval{Providers: []string{providerID}}
	if agent != "" {
		removal.Agents = []string{agent}
	}
	step, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := transport.Operate(step, cloudops.Operation{Kind: "cloud_provider_remove", ProviderRemoval: &removal})
	var report setup.CloudProviderRemovalReport
	if err == nil && json.Unmarshal(raw, &report) != nil {
		err = fmt.Errorf("provider removal was not confirmed")
	}
	_ = os.Remove(checkpointPath(s.home))
	log.Printf("provider remove: provider=%s agent=%s consent_revoked=%v removed=%v elapsed_ms=%d error_kind=%s", providerID, agent, consentProviders, report.Removed, time.Since(started).Milliseconds(), telemetry.ErrorKind(err))
	return err
}
