package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Cloud credential consent. No credential leaves the Mac for the cloud
// computer until its owner allows the provider it belongs to, and only the
// providers the cloud agents use are copied (ScopeNativeAccounts,
// ScopeMagpieStores). A replacement computer requires a fresh confirmation.
//
// An account that has never reviewed (Reviewed false) is paused: only
// providers it granted one by one (Sign in on cloud) are copied, no Magpie
// store or shared environment is sent, and nothing is removed, so copies an
// earlier version left on the cloud computer keep working until the owner
// decides. Confirming the review removes every Mac-originated copy that was
// not allowed.

// CloudCredentialNeed is one provider the cloud agents use, with what copying
// it would send. Items are names, never values: "api_key", "sign_in",
// "endpoint:<host>", "env:<VARIABLE>".
type CloudCredentialNeed struct {
	Provider string   `json:"provider"`
	Agents   []string `json:"agents"`
	Items    []string `json:"items"`
}

type CloudCredentialGrant struct {
	At    string   `json:"at"`
	Items []string `json:"items,omitempty"`
}

type CloudCredentialConsent struct {
	RuntimeID string                          `json:"runtime_id,omitempty"`
	Version   int                             `json:"version"`
	Reviewed  bool                            `json:"reviewed"`
	Grants    map[string]CloudCredentialGrant `json:"grants"`
	// Needs are the providers the last preparation found in use.
	Needs map[string]CloudCredentialNeed `json:"needs"`
	// Gateway lists the providers the cloud's Magpie routes use, for the
	// Magpie store watcher, which has no routes of its own.
	Gateway []string `json:"gateway,omitempty"`
	// Confirmed is the keep list the cloud computer last confirmed pruning
	// to; a different Keep() is pruned at the next chance.
	Confirmed []string `json:"confirmed,omitempty"`
	// PruneConfirmed is false until the cloud has pruned once since review.
	PruneConfirmed bool `json:"prune_confirmed,omitempty"`
}

var cloudCredentialConsentMu sync.Mutex

var credentialProviderAliases = map[string]string{
	"claude": "anthropic", "claude-code": "anthropic",
	"codex": "openai", "openai-codex": "openai", "chatgpt": "openai",
	"agy": "google", "antigravity": "google", "gemini": "google", "google-gemini": "google",
	"grok": "xai", "x-ai": "xai",
	"azure": "azure-openai", "azure-openai-responses": "azure-openai",
	"bedrock": "amazon-bedrock", "aws": "amazon-bedrock",
}

// CanonicalCredentialProvider names a provider the same way in Magpie stores
// ("claude", "plugin:devin"), agent configurations ("managed:kimi-code",
// "anthropic") and consent, so one Allow covers every place it appears.
func CanonicalCredentialProvider(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	id = strings.TrimPrefix(id, "plugin:")
	id = strings.TrimPrefix(id, "managed:")
	if alias, ok := credentialProviderAliases[id]; ok {
		return alias
	}
	if len(id) > 128 || strings.ContainsAny(id, "/\x00\r\n") {
		return ""
	}
	return id
}

func cloudCredentialConsentPath(directory, user string) (string, error) {
	path, err := preferencePath(directory, user)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "cloud-credential-consent.json"), nil
}

// LoadCloudCredentialConsent never fails: an unreadable record is paused.
func LoadCloudCredentialConsent(directory, user string) CloudCredentialConsent {
	consent := CloudCredentialConsent{Version: 1}
	if path, err := cloudCredentialConsentPath(directory, user); err == nil {
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &consent) != nil {
			consent = CloudCredentialConsent{Version: 1}
		}
	}
	if consent.Grants == nil {
		consent.Grants = map[string]CloudCredentialGrant{}
	}
	if consent.Needs == nil {
		consent.Needs = map[string]CloudCredentialNeed{}
	}
	return consent
}

// UpdateCloudCredentialConsent applies change under the store's lock and
// saves when change reports a difference.
func UpdateCloudCredentialConsent(directory, user string, change func(*CloudCredentialConsent) bool) (CloudCredentialConsent, error) {
	cloudCredentialConsentMu.Lock()
	defer cloudCredentialConsentMu.Unlock()
	consent := LoadCloudCredentialConsent(directory, user)
	if !change(&consent) {
		return consent, nil
	}
	path, err := cloudCredentialConsentPath(directory, user)
	if err != nil {
		return consent, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return consent, err
	}
	data, err := json.Marshal(consent)
	if err != nil {
		return consent, err
	}
	return consent, atomicCredential(path, data)
}

// Allows reports whether credentials of provider may be copied now. A grant
// counts before the review too (Sign in on cloud asks for one agent); the
// review only decides when the cloud may remove copies.
func (c CloudCredentialConsent) Allows(provider string) bool {
	_, ok := c.Grants[CanonicalCredentialProvider(provider)]
	return ok && CanonicalCredentialProvider(provider) != ""
}

// Keep is what the cloud computer may hold of the Mac's credentials: allowed
// providers that a cloud agent uses.
func (c CloudCredentialConsent) Keep() []string {
	keep := []string{}
	for provider := range c.Grants {
		if _, used := c.Needs[provider]; used {
			keep = append(keep, provider)
		}
	}
	sort.Strings(keep)
	return keep
}

// Revoked are providers the cloud last confirmed keeping that the owner no
// longer allows: the only ones a prune removes (FEN-1264). A provider merely
// not in use, or never allowed, is left where it is.
func (c CloudCredentialConsent) Revoked() []string {
	revoked := []string{}
	for _, provider := range c.Confirmed {
		if _, allowed := c.Grants[provider]; !allowed {
			revoked = append(revoked, provider)
		}
	}
	sort.Strings(revoked)
	return revoked
}

// PruneDue reports whether the cloud should be told the keep list again.
func (c CloudCredentialConsent) PruneDue() bool {
	return c.Reviewed && (!c.PruneConfirmed || !slices.Equal(c.Keep(), c.Confirmed))
}

// RecordCloudCredentialNeeds stores what preparation found in use. gateway
// is nil when the caller did not compute Magpie routes (kept as it was).
func RecordCloudCredentialNeeds(directory, user string, needs []CloudCredentialNeed, gateway []string) (CloudCredentialConsent, error) {
	return UpdateCloudCredentialConsent(directory, user, func(c *CloudCredentialConsent) bool {
		next := map[string]CloudCredentialNeed{}
		for _, need := range needs {
			next[need.Provider] = need
		}
		changed := !needsEqual(c.Needs, next)
		c.Needs = next
		if gateway != nil {
			sorted := append([]string(nil), gateway...)
			sort.Strings(sorted)
			if !slices.Equal(sorted, c.Gateway) {
				c.Gateway = sorted
				changed = true
			}
		}
		return changed
	})
}

// AddCloudCredentialNeed records one provider an agent switched to (a model
// change), without a full preparation.
func AddCloudCredentialNeed(directory, user, agent, provider string, items []string, gateway bool) (CloudCredentialConsent, error) {
	provider = CanonicalCredentialProvider(provider)
	return UpdateCloudCredentialConsent(directory, user, func(c *CloudCredentialConsent) bool {
		if provider == "" {
			return false
		}
		need := c.Needs[provider]
		changed := false
		if need.Provider == "" {
			need = CloudCredentialNeed{Provider: provider}
			changed = true
		}
		for _, item := range items {
			if !slices.Contains(need.Items, item) {
				need.Items = append(need.Items, item)
				sort.Strings(need.Items)
				changed = true
			}
		}
		if !slices.Contains(need.Agents, agent) {
			need.Agents = append(need.Agents, agent)
			sort.Strings(need.Agents)
			changed = true
		}
		c.Needs[provider] = need
		if gateway && !slices.Contains(c.Gateway, provider) {
			c.Gateway = append(c.Gateway, provider)
			sort.Strings(c.Gateway)
			changed = true
		}
		return changed
	})
}

// AllowCloudCredentials grants providers. review ends the pause: from then
// on the cloud keeps only what is allowed and in use.
func AllowCloudCredentials(directory, user string, providers []string, review bool) (CloudCredentialConsent, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	return UpdateCloudCredentialConsent(directory, user, func(c *CloudCredentialConsent) bool {
		c.Reviewed = c.Reviewed || review
		for _, provider := range providers {
			provider = CanonicalCredentialProvider(provider)
			if provider == "" {
				continue
			}
			c.Grants[provider] = CloudCredentialGrant{At: now, Items: c.Needs[provider].Items}
		}
		return true
	})
}

// RevokeCloudCredentials withdraws providers; the caller prunes the cloud.
func RevokeCloudCredentials(directory, user string, providers []string) (CloudCredentialConsent, error) {
	return UpdateCloudCredentialConsent(directory, user, func(c *CloudCredentialConsent) bool {
		c.Reviewed = true
		for _, provider := range providers {
			delete(c.Grants, CanonicalCredentialProvider(provider))
		}
		return true
	})
}

// ConfirmCloudCredentialPrune records the keep list the cloud confirmed.
func ConfirmCloudCredentialPrune(directory, user string, keep []string) error {
	_, err := UpdateCloudCredentialConsent(directory, user, func(c *CloudCredentialConsent) bool {
		c.Confirmed = append([]string{}, keep...)
		c.PruneConfirmed = true
		return true
	})
	return err
}

func needsEqual(a, b map[string]CloudCredentialNeed) bool {
	if len(a) != len(b) {
		return false
	}
	for key, left := range a {
		right, ok := b[key]
		if !ok || !slices.Equal(left.Agents, right.Agents) || !slices.Equal(left.Items, right.Items) {
			return false
		}
	}
	return true
}

// BindCloudCredentialConsent runs before a runtime starts credential watchers.
// Legacy/unbound grants cannot silently authorize a newly resolved target.
// Pausing must never prune credentials already present on the cloud.
func BindCloudCredentialConsent(directory, user, runtimeID string) error {
	if user == "" || runtimeID == "" {
		return fmt.Errorf("cloud credential target is required")
	}
	_, err := UpdateCloudCredentialConsent(directory, user, func(c *CloudCredentialConsent) bool {
		if c.RuntimeID == runtimeID {
			return false
		}
		*c = CloudCredentialConsent{Version: 1, RuntimeID: runtimeID, Grants: map[string]CloudCredentialGrant{}, Needs: map[string]CloudCredentialNeed{}}
		return true
	})
	return err
}
