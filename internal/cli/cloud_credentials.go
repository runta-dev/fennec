package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/agent"
	"fennec/internal/cloudops"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/setup"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"time"
)

// Provider sync consent: every sender of Mac credentials (preparation,
// reconfiguration, live native sync, the Magpie store watcher and model
// switches) copies only providers the cloud agents use, of those the owner
// allowed (internal/setup/cloud_credential_consent.go).

type credentialScope struct {
	user    string
	consent setup.CloudCredentialConsent
	gateway []string
	// blocked are native agents without any allowed provider.
	blocked []string
}

func credentialConsentDir(home string) string { return filepath.Join(home, ".config/fennec") }

// scopeCloudCredentials applies the owner's consent to a native gather and
// records which providers the cloud agents use. routes are the Magpie routes
// of agents Magpie serves; they name the providers the cloud's Magpie needs.
func scopeCloudCredentials(home, user string, native setup.ModelAccountsRequest, routes []setup.AgentRoute, magpie bool) (setup.ModelAccountsRequest, credentialScope) {
	directory := credentialConsentDir(home)
	consent := setup.LoadCloudCredentialConsent(directory, user)
	scoped, nativeNeeds, blocked := setup.ScopeNativeAccounts(native, consent)
	gateway := []string{}
	var magpieNeeds []setup.CloudCredentialNeed
	magpieRead := true
	if magpie {
		gateway = setup.MagpieRouteProviders(routes)
		files, err := setup.GatherMagpieCredentials(home)
		magpieRead = err == nil
		if magpieRead {
			_, magpieNeeds = setup.ScopeMagpieStores(files, gateway, consent)
		}
	}
	// An agent this gather could not read (Keychain access denied, a file
	// being rewritten) keeps what it used before: a failed read must never
	// look like a provider no longer in use, which pruning would remove.
	var carried []setup.CloudCredentialNeed
	for _, need := range consent.Needs {
		for _, agent := range need.Agents {
			if native.NativeProblems[agent] != "" || (agent == "magpie" && !magpieRead) {
				carried = append(carried, setup.CloudCredentialNeed{Provider: need.Provider, Agents: []string{agent}, Items: need.Items})
			}
		}
	}
	if user != "" {
		if recorded, err := setup.RecordCloudCredentialNeeds(directory, user, setup.MergeCloudCredentialNeeds(nativeNeeds, magpieNeeds, carried), gateway); err == nil {
			consent = recorded
		}
	}
	return scoped, credentialScope{user: user, consent: consent, gateway: gateway, blocked: blocked}
}

func (c credentialScope) magpieFiles(files map[string]string) map[string]string {
	scoped, _ := setup.ScopeMagpieStores(files, c.gateway, c.consent)
	return scoped
}

// fingerprint makes a consent change prepare again: Magpie stores enter the
// preparation fingerprint as files, before scoping.
func (c credentialScope) fingerprint() any {
	return map[string]any{"credential_consent": c.consent.Reviewed, "keep": c.consent.Keep()}
}

// routeBlocked reports whether a Magpie route waits for consent: its provider
// has credentials on this Mac that the owner has not allowed. A provider the
// cloud signed in to itself has nothing here and is never blocked.
func (c credentialScope) routeBlocked(model string) bool {
	provider := setup.CanonicalCredentialProvider(providerOfModel(model))
	need, mac := c.consent.Needs[provider]
	return mac && len(need.Items) > 0 && !c.consent.Allows(provider)
}

func providerOfModel(model string) string {
	for i := 0; i < len(model); i++ {
		if model[i] == '/' {
			return model[:i]
		}
	}
	return ""
}

// scopedMagpieCredentials is GatherMagpieCredentials for a sender without
// routes of its own (the store watcher, a model switch): it uses the Magpie
// providers the last preparation recorded.
func scopedMagpieCredentials(home, user string) (map[string]string, error) {
	files, err := setup.GatherMagpieCredentials(home)
	if err != nil {
		return nil, err
	}
	consent := setup.LoadCloudCredentialConsent(credentialConsentDir(home), user)
	scoped, _ := setup.ScopeMagpieStores(files, consent.Gateway, consent)
	return scoped, nil
}

// pruneCloudCredentials tells the cloud computer what it may keep of the
// Mac's credentials when that changed since it last confirmed. It returns
// the readiness of agents after pruning (nil when nothing was sent).
func pruneCloudCredentials(ctx context.Context, home, user string, agents []string, supported bool, operate func(context.Context, cloudops.Operation) (json.RawMessage, error)) (map[string]bool, error) {
	directory := credentialConsentDir(home)
	consent := setup.LoadCloudCredentialConsent(directory, user)
	if user == "" || !consent.PruneDue() {
		return nil, nil
	}
	if !supported {
		return nil, fmt.Errorf("cloud computer is updating")
	}
	keep := consent.Keep()
	// Only what the owner revoked leaves the cloud (FEN-1264).
	raw, err := operate(ctx, cloudops.Operation{Kind: "cloud_credential_prune", CredentialScope: &setup.CloudCredentialScope{Keep: keep, Agents: agents, Scoped: true, Remove: consent.Revoked()}})
	if err != nil {
		return nil, err
	}
	var report setup.CloudCredentialPruneReport
	if json.Unmarshal(raw, &report) != nil {
		return nil, fmt.Errorf("credential removal was not confirmed")
	}
	if err := setup.ConfirmCloudCredentialPrune(directory, user, keep); err != nil {
		return nil, err
	}
	return report.NativeReady, nil
}

type cloudCredentialProviderView struct {
	Provider  string   `json:"provider"`
	Agents    []string `json:"agents"`
	Items     []string `json:"items"`
	InUse     bool     `json:"in_use"`
	Allowed   bool     `json:"allowed"`
	AllowedAt string   `json:"allowed_at,omitempty"`
}

// cloudCredentialsView is what the panel shows: names and hosts only, never
// a credential value.
type cloudCredentialsView struct {
	Reviewed  bool                          `json:"reviewed"`
	Providers []cloudCredentialProviderView `json:"providers"`
	// Removal is "pending" while the cloud has not confirmed removing what
	// is no longer allowed.
	Removal string `json:"removal,omitempty"`
}

func newCloudCredentialsView(consent setup.CloudCredentialConsent) cloudCredentialsView {
	view := cloudCredentialsView{Reviewed: consent.Reviewed, Providers: []cloudCredentialProviderView{}}
	seen := map[string]bool{}
	for _, need := range consent.Needs {
		grant, allowed := consent.Grants[need.Provider]
		view.Providers = append(view.Providers, cloudCredentialProviderView{Provider: need.Provider, Agents: need.Agents, Items: need.Items, InUse: true, Allowed: allowed, AllowedAt: grant.At})
		seen[need.Provider] = true
	}
	for provider, grant := range consent.Grants {
		if !seen[provider] {
			view.Providers = append(view.Providers, cloudCredentialProviderView{Provider: provider, Agents: []string{}, Items: grant.Items, Allowed: true, AllowedAt: grant.At})
		}
	}
	sort.Slice(view.Providers, func(i, j int) bool { return view.Providers[i].Provider < view.Providers[j].Provider })
	if consent.PruneDue() {
		view.Removal = "pending"
	}
	return view
}

// installCloudCredentials serves cloud.credentials: get, allow (one provider
// from an agent card), review (the one-time choice that ends the pause) and
// revoke. Changes are saved first, so copying stops at once; removal from the
// cloud is confirmed over the resident channel, or retried at the next
// preparation when the cloud computer is away.
func installCloudCredentials(s *daemonServices, c *controlplane.Controller) {
	c.Additional["cloud.credentials"] = func(request context.Context, raw json.RawMessage) (any, error) {
		var params struct {
			Action    string   `json:"action"`
			Providers []string `json:"providers"`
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
		s.mu.Unlock()
		if user == "" || current != epoch {
			return nil, &control.Fault{Code: "not_ready", Message: "Cloud computer is connecting", Retryable: true}
		}
		if len(params.Providers) > 256 {
			return nil, &control.Fault{Code: "invalid_params", Message: "Too many providers"}
		}
		for _, provider := range params.Providers {
			if setup.CanonicalCredentialProvider(provider) == "" {
				return nil, &control.Fault{Code: "invalid_params", Message: "Unknown provider"}
			}
		}
		directory := credentialConsentDir(s.home)
		var err error
		switch params.Action {
		case "", "get":
			return newCloudCredentialsView(setup.LoadCloudCredentialConsent(directory, user)), nil
		case "allow":
			_, err = setup.AllowCloudCredentials(directory, user, params.Providers, false)
		case "review":
			_, err = setup.AllowCloudCredentials(directory, user, params.Providers, true)
		case "revoke":
			_, err = setup.RevokeCloudCredentials(directory, user, params.Providers)
		default:
			return nil, &control.Fault{Code: "invalid_params", Message: "Unsupported action"}
		}
		if err != nil {
			return nil, err
		}
		s.pruneCloudCredentialsNow(request, epoch, user)
		if params.Action != "revoke" && c != nil {
			// Copy what was just allowed. Preparation takes seconds; the
			// panel already shows the saved choice.
			go func() { _, _ = c.Reconcile(lifecycle) }()
		}
		return newCloudCredentialsView(setup.LoadCloudCredentialConsent(directory, user)), nil
	}
}

// pruneCloudCredentialsNow asks the connected cloud computer to remove what
// is no longer allowed. Without a connection the removal stays pending.
func (s *daemonServices) pruneCloudCredentialsNow(ctx context.Context, epoch uint64, user string) {
	s.mu.Lock()
	channel, current := s.channel, s.epoch
	s.mu.Unlock()
	if channel == nil || current != epoch {
		return
	}
	transport := channel.peekAlive()
	if transport == nil {
		return
	}
	step, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := pruneCloudCredentials(step, s.home, user, agent.CloudAgentIDs(), transport.Supports("cloud_credential_prune_scoped"), transport.Operate); err != nil {
		log.Printf("cloud credentials: removal pending: %v", err)
	}
}
