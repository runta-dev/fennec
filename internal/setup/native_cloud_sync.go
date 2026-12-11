package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Cloud sync choice for Mac-to-cloud credential copy. FEN-902: the cloud
// computer's agents and owner agent depend on the Mac's sign-ins even when
// the Mac has no Magpie, so unset means upload; only opted_out (signing the
// agent out on the cloud computer) keeps the Mac's credentials there.
const (
	CloudSyncUnset    = ""
	CloudSyncOptedIn  = "opted_in"
	CloudSyncOptedOut = "opted_out"
)

type nativeCloudSyncPreferences struct {
	Runtime string            `json:"runtime"`
	Agents  map[string]string `json:"agents"`
}

func cloudSyncPreferencePath(directory, user string) (string, error) {
	path, err := preferencePath(directory, user)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), "native-cloud-sync.json"), nil
}

// CloudSyncPreference returns the persisted sync choice for one agent.
// Unset means the agent has never been opted in on this runtime.
func CloudSyncPreference(directory, user, runtime, agent string) string {
	prefs := loadCloudSyncPreferences(directory, user, runtime)
	if prefs == nil {
		return CloudSyncUnset
	}
	switch prefs.Agents[agent] {
	case CloudSyncOptedIn, CloudSyncOptedOut:
		return prefs.Agents[agent]
	default:
		return CloudSyncUnset
	}
}

// ShouldSyncAgentToCloud is the agent-level policy both live sync and
// preparation call before gathering Mac credentials for an agent. What is
// gathered is then limited by provider consent (ScopeNativeAccounts), so an
// agent that is not opted out still copies nothing its owner has not allowed.
// home may be empty when the caller has no sync-state digest file to consult
// for migration.
func ShouldSyncAgentToCloud(directory, user, runtime, home, agent string) bool {
	if agent == "" || strings.Contains(agent, "/") {
		return false
	}
	MigrateCloudSyncPreferences(directory, user, runtime, home)
	return CloudSyncPreference(directory, user, runtime, agent) != CloudSyncOptedOut
}

// SetCloudSyncPreference stores opted_in or opted_out for one agent.
func SetCloudSyncPreference(directory, user, runtime, agent, state string) error {
	if agent == "" || strings.Contains(agent, "/") {
		return fmt.Errorf("invalid agent")
	}
	if state != CloudSyncOptedIn && state != CloudSyncOptedOut {
		return fmt.Errorf("invalid cloud sync state")
	}
	path, err := cloudSyncPreferencePath(directory, user)
	if err != nil {
		return err
	}
	prefs := loadCloudSyncPreferences(directory, user, runtime)
	if prefs == nil {
		prefs = &nativeCloudSyncPreferences{Runtime: runtime, Agents: map[string]string{}}
	}
	if prefs.Agents == nil {
		prefs.Agents = map[string]string{}
	}
	prefs.Runtime = runtime
	prefs.Agents[agent] = state
	return writeCloudSyncPreferences(path, prefs)
}

// MigrateCloudSyncPreferences treats already-synced or cloud-signed-in agents as
// opted_in so an upgrade does not break running sessions. home is optional; when
// set, live-sync digests also count as evidence of a prior sync.
func MigrateCloudSyncPreferences(directory, user, runtime, home string) {
	if user == "" || runtime == "" {
		return
	}
	path, err := cloudSyncPreferencePath(directory, user)
	if err != nil {
		return
	}
	prefs := loadCloudSyncPreferences(directory, user, runtime)
	if prefs == nil {
		prefs = &nativeCloudSyncPreferences{Runtime: runtime, Agents: map[string]string{}}
	}
	if prefs.Agents == nil {
		prefs.Agents = map[string]string{}
	}
	changed := false
	for agent := range NativeCloudLogins(directory, user, runtime) {
		if prefs.Agents[agent] != CloudSyncUnset {
			continue
		}
		prefs.Agents[agent] = CloudSyncOptedIn
		changed = true
	}
	if home != "" {
		scope := user + "/" + runtime
		state := LoadNativeCredentialSyncState(home, scope)
		seen := map[string]bool{}
		for name := range state.Mac {
			if agent := NativeCredentialAgent(name); agent != "" {
				seen[agent] = true
			}
		}
		for name := range state.Cloud {
			if agent := NativeCredentialAgent(name); agent != "" {
				seen[agent] = true
			}
		}
		for agent := range seen {
			if prefs.Agents[agent] != CloudSyncUnset {
				continue
			}
			prefs.Agents[agent] = CloudSyncOptedIn
			changed = true
		}
	}
	if !changed {
		return
	}
	prefs.Runtime = runtime
	_ = writeCloudSyncPreferences(path, prefs)
}

func loadCloudSyncPreferences(directory, user, runtime string) *nativeCloudSyncPreferences {
	path, err := cloudSyncPreferencePath(directory, user)
	if err != nil {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var prefs nativeCloudSyncPreferences
	if json.Unmarshal(data, &prefs) != nil || prefs.Runtime != runtime {
		return nil
	}
	return &prefs
}

func writeCloudSyncPreferences(path string, prefs *nativeCloudSyncPreferences) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(prefs)
	if err != nil {
		return err
	}
	return atomicCredential(path, data)
}
