package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
)

// CloudProviderRemoval names what the owner removed in Providers (FEN-1264):
// Magpie provider ids, and the agents whose sign-ins those providers serve.
type CloudProviderRemoval struct {
	Providers []string `json:"providers"`
	Agents    []string `json:"agents,omitempty"`
}

// CloudProviderRemovalReport lists the stores and files that were removed or
// rewritten, by name only, never their contents.
type CloudProviderRemovalReport struct {
	Removed []string `json:"removed"`
}

var removableProviderID = func(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return id != "." && id != ".."
}

func ValidateCloudProviderRemoval(r CloudProviderRemoval) error {
	if len(r.Providers) == 0 || len(r.Providers) > 32 || len(r.Agents) > 32 {
		return fmt.Errorf("invalid provider removal")
	}
	for _, id := range r.Providers {
		if !removableProviderID(id) {
			return fmt.Errorf("invalid provider removal")
		}
	}
	for _, agent := range r.Agents {
		if !removableProviderID(agent) {
			return fmt.Errorf("invalid provider removal")
		}
	}
	return nil
}

// RemoveCloudProviderCredentials deletes a provider's credentials from the
// cloud computer, whoever put them there (a copy from the Mac or a sign-in on
// the cloud): its Magpie sign-ins and plugin sign-ins, its entry in
// providers.json with any hidden/quiet/tucked/forgot/keepLogin state, and the
// agents' own credential files (CODEX_HOME and the like, a cloud login of the
// agent, and the default home). Magpie's own "Remove provider" only hides an
// account provider, which left an import afterwards with no models. The
// migration baselines forget them too, so the next import is a new one.
// Idempotent.
func RemoveCloudProviderCredentials(ctx context.Context, home string, r CloudProviderRemoval) (CloudProviderRemovalReport, error) {
	report := CloudProviderRemovalReport{Removed: []string{}}
	if err := ValidateCloudProviderRemoval(r); err != nil {
		return report, err
	}
	agents := slices.Clone(r.Agents)
	for _, id := range r.Providers {
		if nativeAccountAgent(id) && !slices.Contains(agents, id) {
			agents = append(agents, id)
		}
	}
	sort.Strings(agents)
	removed, err := removeMagpieProviderStores(home, r.Providers, agents)
	report.Removed = append(report.Removed, removed...)
	if err != nil {
		return report, err
	}
	removed, err = removeNativeAgentCredentials(ctx, home, agents)
	report.Removed = append(report.Removed, removed...)
	return report, err
}

func removeMagpieProviderStores(home string, providers, agents []string) ([]string, error) {
	root := filepath.Join(home, ".config/magpie")
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return nil, nil
	}
	lock, err := os.OpenFile(filepath.Join(root, ".fennec-migration.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, fmt.Errorf("credential lock unavailable")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return nil, fmt.Errorf("credential lock failed")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	marker := filepath.Join(root, ".fennec-migration.json")
	baseline := map[string]json.RawMessage{}
	if data, err := readCredentialFile(marker); err == nil {
		if json.Unmarshal(data, &baseline) != nil {
			baseline = nil // Leave a baseline this code does not understand.
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	baselineChanged := false
	forget := func(key string) {
		if baseline == nil {
			return
		}
		if _, ok := baseline[key]; ok {
			delete(baseline, key)
			baselineChanged = true
		}
	}
	isAgent := func(agent string) bool { return slices.Contains(agents, agent) }
	isProvider := func(id string) bool { return slices.Contains(providers, id) }
	var removed []string
	rewrite := func(name string, edit func(any) (any, int)) error {
		path := filepath.Join(root, name)
		previous, err := readCredentialFile(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		value, err := parseCredentialJSON(previous)
		if err != nil {
			return nil
		}
		next, count := edit(value)
		if count == 0 {
			return nil
		}
		data, _ := json.Marshal(next)
		if err := atomicCredential(path, data, credentialWrite{path: path, data: data, previous: previous, existed: true}); err != nil {
			return err
		}
		removed = append(removed, fmt.Sprintf("magpie/%s (%d)", name, count))
		return nil
	}
	err = rewrite("logins.json", func(value any) (any, int) {
		list, ok := value.([]any)
		if !ok {
			return nil, 0
		}
		kept := []any{}
		for _, item := range list {
			entry, ok := item.(map[string]any)
			agent := credentialText(entry["agent"])
			if !ok || !(isAgent(agent) || isProvider(agent)) {
				kept = append(kept, item)
				continue
			}
			key := "login:" + credentialHash(legacyCredentialJSON([]any{agent, credentialText(entry["id"])}))
			forget("v2:" + key)
			forget(key)
		}
		return kept, len(list) - len(kept)
	})
	if err != nil {
		return removed, err
	}
	err = rewrite("plugin-auth.json", func(value any) (any, int) {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, 0
		}
		count := 0
		for key := range object {
			if owner := strings.SplitN(key, "#", 2)[0]; isProvider(owner) || isAgent(owner) {
				delete(object, key)
				forget("plugin:" + key)
				count++
			}
		}
		return object, count
	})
	if err != nil {
		return removed, err
	}
	err = rewrite("providers.json", func(value any) (any, int) {
		doc, ok := value.(map[string]any)
		if !ok {
			return nil, 0
		}
		list, ok := doc["providers"].([]any)
		if !ok {
			return nil, 0
		}
		kept := []any{}
		for _, item := range list {
			entry, ok := item.(map[string]any)
			if id := credentialText(entry["id"]); ok && isProvider(id) {
				forget(providerEntryKey("entry", id))
				continue
			}
			kept = append(kept, item)
		}
		doc["providers"] = kept
		return doc, len(list) - len(kept)
	})
	if err != nil {
		return removed, err
	}
	if baselineChanged {
		state, _ := json.Marshal(baseline)
		if err := atomicCredential(marker, state); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// removeNativeAgentCredentials deletes the agents' credential files in the
// shared native root (CODEX_HOME, CLAUDE_CONFIG_DIR, ... on the cloud), in a
// cloud login of the agent, and in the agent's default home, and drops them
// from the native baseline so a later copy from the Mac is taken as new.
func removeNativeAgentCredentials(ctx context.Context, home string, agents []string) ([]string, error) {
	var native []string
	for _, agent := range agents {
		if nativeAccountAgent(agent) {
			native = append(native, agent)
		}
	}
	if len(native) == 0 {
		return nil, nil
	}
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }
	var removed []string
	root, unlock, err := lockNativeRoot(ctx, home)
	if err != nil {
		return nil, err
	}
	defer unlock()
	logins, err := readCloudLogins(home)
	if err != nil {
		logins = map[string]string{}
	}
	baseline, err := readNativeBaseline(root)
	if err != nil {
		baseline = nil
	}
	selectionChanged, baselineChanged := false, false
	for _, agent := range native {
		before := nativeCredentialPaths(root, agent)
		if err := clearNativeAccountRoot(root, agent); err != nil {
			return removed, err
		}
		for _, path := range before {
			if !exists(path) {
				removed = append(removed, "native/"+strings.TrimPrefix(path, root+"/"))
			}
		}
		if id := logins[agent]; id != "" {
			login := nativeLoginDirectory(home, id)
			if validateNativeLoginDirectory(home, filepath.Join(login, agent)) == nil {
				if err := clearNativeAccountRoot(login, agent); err != nil {
					return removed, err
				}
				removed = append(removed, "native-login/"+agent)
			}
			delete(logins, agent)
			selectionChanged = true
		}
		if path := defaultAgentCredentialFile(home, agent); path != "" && filepath.Dir(path) != filepath.Join(root, agent) && exists(path) {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return removed, err
			}
			removed = append(removed, "~/"+strings.TrimPrefix(path, home+"/"))
		}
		for name := range baseline {
			if strings.HasPrefix(name, agent+"/") {
				delete(baseline, name)
				baselineChanged = true
			}
		}
	}
	if selectionChanged {
		raw, _ := json.Marshal(logins)
		if err := atomicCredential(filepath.Join(root, ".cloud-logins.json"), raw); err != nil {
			return removed, err
		}
	}
	if baselineChanged {
		if err := writeNativeBaseline(root, baseline); err != nil {
			return removed, err
		}
	}
	return removed, nil
}

func nativeCredentialPaths(root, agent string) []string {
	var paths []string
	for name, owner := range nativeCredentialFiles {
		if owner == agent {
			path := filepath.Join(root, filepath.FromSlash(name))
			if _, err := os.Lstat(path); err == nil {
				paths = append(paths, path)
			}
		}
	}
	sort.Strings(paths)
	return paths
}

// defaultAgentCredentialFile is the agent's sign-in in its default home,
// which an agent started without Fennec's environment reads.
func defaultAgentCredentialFile(home, agent string) string {
	switch agent {
	case "codex":
		return filepath.Join(home, ".codex/auth.json")
	case "claude":
		return filepath.Join(home, ".claude/.credentials.json")
	}
	return ""
}
