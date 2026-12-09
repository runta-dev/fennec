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

// CloudCredentialScope is what the Mac lets the cloud computer keep of the
// credentials it copied: Keep names allowed providers in use (canonical,
// CanonicalCredentialProvider). Agents are the cloud agents whose readiness
// the Mac wants back after pruning.
type CloudCredentialScope struct {
	Keep   []string `json:"keep"`
	Agents []string `json:"agents,omitempty"`
	// Scoped prunes only the providers in Remove, the ones the owner revoked
	// (FEN-1264). Without it everything outside Keep went, which removed
	// providers the cloud had that were never allowed or not in use.
	Scoped bool     `json:"scoped,omitempty"`
	Remove []string `json:"remove,omitempty"`
}

// CloudCredentialPruneReport carries counts and readiness, never material.
type CloudCredentialPruneReport struct {
	Removed     int             `json:"removed"`
	NativeReady map[string]bool `json:"native_ready,omitempty"`
}

func ValidateCloudCredentialScope(scope CloudCredentialScope) error {
	if len(scope.Keep) > 256 || validateAgentInventory(scope.Agents) != nil {
		return fmt.Errorf("invalid credential scope")
	}
	if len(scope.Remove) > 256 {
		return fmt.Errorf("invalid credential scope")
	}
	for _, provider := range append(slices.Clone(scope.Keep), scope.Remove...) {
		if provider == "" || CanonicalCredentialProvider(provider) != provider {
			return fmt.Errorf("invalid credential scope")
		}
	}
	return nil
}

// PruneCloudCredentials removes from the cloud computer every credential the
// Mac copied that belongs to a provider outside scope.Keep: Magpie accounts,
// plugin sign-ins and provider entries the Mac sent (its migration baseline
// names them), and native agent files, provider entries and variables.
// Accounts the cloud signed in to itself, and agents signed in on the cloud
// with an isolated login, are never touched. Idempotent.
func PruneCloudCredentials(ctx context.Context, home string, scope CloudCredentialScope) (CloudCredentialPruneReport, error) {
	report := CloudCredentialPruneReport{}
	if err := ValidateCloudCredentialScope(scope); err != nil {
		return report, err
	}
	keep := func(provider string) bool { return slices.Contains(scope.Keep, CanonicalCredentialProvider(provider)) }
	if scope.Scoped {
		keep = func(provider string) bool {
			return !slices.Contains(scope.Remove, CanonicalCredentialProvider(provider))
		}
	}
	removed, err := pruneMagpieCredentials(home, keep)
	report.Removed += removed
	if err != nil {
		return report, err
	}
	removed, err = pruneNativeCredentials(ctx, home, keep)
	report.Removed += removed
	if err != nil {
		return report, err
	}
	report.NativeReady = map[string]bool{}
	for _, id := range scope.Agents {
		root, _, err := NativeAccountRoot(home, id)
		if err != nil {
			return report, err
		}
		report.NativeReady[id] = nativeHasCredentials(root, id)
	}
	return report, nil
}

func pruneMagpieCredentials(home string, keep func(string) bool) (int, error) {
	root := filepath.Join(home, ".config/magpie")
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return 0, nil
	}
	lock, err := os.OpenFile(filepath.Join(root, ".fennec-migration.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return 0, fmt.Errorf("credential lock unavailable")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX) != nil {
		return 0, fmt.Errorf("credential lock failed")
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	marker := filepath.Join(root, ".fennec-migration.json")
	baseline := map[string]json.RawMessage{}
	if data, err := readCredentialFile(marker); err == nil {
		if json.Unmarshal(data, &baseline) != nil {
			return 0, fmt.Errorf("invalid migration baseline")
		}
	} else if os.IsNotExist(err) {
		return 0, nil // Nothing was ever copied from the Mac.
	} else {
		return 0, err
	}
	removed := 0
	rewrite := func(name string, edit func(any) (any, bool)) error {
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
			return nil // Leave a store this code does not understand.
		}
		next, changed := edit(value)
		if !changed {
			return nil
		}
		data, _ := json.Marshal(next)
		return atomicCredential(path, data, credentialWrite{path: path, data: data, previous: previous, existed: true})
	}
	err = rewrite("logins.json", func(value any) (any, bool) {
		list, ok := value.([]any)
		if !ok {
			return nil, false
		}
		kept := []any{}
		for _, item := range list {
			entry, ok := item.(map[string]any)
			if !ok {
				kept = append(kept, item)
				continue
			}
			agent := credentialText(entry["agent"])
			key := "login:" + credentialHash(legacyCredentialJSON([]any{agent, credentialText(entry["id"])}))
			_, fromMac := baseline["v2:"+key]
			if fromMac && !credentialTruth(entry["home"]) && !keep(agent) {
				delete(baseline, "v2:"+key)
				delete(baseline, key)
				removed++
				continue
			}
			kept = append(kept, item)
		}
		return kept, len(kept) != len(list)
	})
	if err != nil {
		return removed, err
	}
	err = rewrite("plugin-auth.json", func(value any) (any, bool) {
		object, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		changed := false
		for key := range object {
			if _, fromMac := baseline["plugin:"+key]; fromMac && !keep(strings.SplitN(key, "#", 2)[0]) {
				delete(object, key)
				delete(baseline, "plugin:"+key)
				removed++
				changed = true
			}
		}
		return object, changed
	})
	if err != nil {
		return removed, err
	}
	err = rewrite("providers.json", func(value any) (any, bool) {
		doc, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		list, ok := doc["providers"].([]any)
		if !ok {
			return nil, false
		}
		kept := []any{}
		for _, item := range list {
			entry, ok := item.(map[string]any)
			id := credentialText(entry["id"])
			key := providerEntryKey("entry", id)
			if _, fromMac := baseline[key]; ok && fromMac && !keep(id) {
				delete(baseline, key)
				removed++
				continue
			}
			kept = append(kept, item)
		}
		doc["providers"] = kept
		return doc, len(kept) != len(list)
	})
	if err != nil {
		return removed, err
	}
	state, _ := json.Marshal(baseline)
	return removed, atomicCredential(marker, state)
}

// pruneNativeFiles lists the native files that can carry credentials.
func pruneNativeFiles() []string {
	names := []string{}
	for name := range nativeFiles {
		if name == kimiRegionFile || name == cursorConfigFile || name == "pi/settings.json" || strings.HasPrefix(name, "zcode/") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func pruneNativeCredentials(ctx context.Context, home string, keep func(string) bool) (int, error) {
	if _, err := os.Stat(filepath.Join(home, ".local/fennec/native")); os.IsNotExist(err) {
		return 0, nil
	}
	root, unlock, err := lockNativeRoot(ctx, home)
	if err != nil {
		return 0, err
	}
	defer unlock()
	baseline, err := readNativeBaseline(root)
	if err != nil {
		return 0, err
	}
	cloudLogins, err := readCloudLogins(home)
	if err != nil {
		return 0, err
	}
	removed := 0
	for _, name := range pruneNativeFiles() {
		agent, _, _ := strings.Cut(name, "/")
		if name != "env.json" && cloudLogins[agent] != "" {
			continue // The cloud's own sign-in, not a copy from the Mac.
		}
		path := filepath.Join(root, filepath.FromSlash(name))
		previous, err := readNativeFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return removed, err
		}
		data, remove, err := filterNativeFile(name, previous, keep)
		if err != nil {
			continue // Leave a file this code cannot rewrite.
		}
		if remove {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return removed, err
			}
			delete(baseline, name)
			removed++
			continue
		}
		if string(data) == string(previous) {
			continue
		}
		if err := atomicCredential(path, data, credentialWrite{path: path, data: data, previous: previous, existed: true}); err != nil {
			return removed, err
		}
		// The Mac's next copy is compared with what is here now, so this
		// removal is not taken for an edit made on the cloud computer.
		pair := baseline[name]
		pair.Remote = credentialHash(data)
		baseline[name] = pair
		removed++
	}
	return removed, writeNativeBaseline(root, baseline)
}
