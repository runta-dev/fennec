package cli

import (
	"fennec/internal/setup"
	"path/filepath"
	"testing"
)

// Mirrors the Mac-gather filter used by preparation and reconfigure.
func preparationSyncAgents(home, owner, runtime string, prefs desktopPreferences, ids []string) []string {
	configDir := filepath.Join(home, ".config/fennec")
	cloudAccounts := setup.NativeCloudPreferences(configDir, owner, runtime)
	setup.MigrateCloudSyncPreferences(configDir, owner, runtime, home)
	var sourceIDs []string
	for _, id := range ids {
		if prefs.magpieFor(id) {
			sourceIDs = append(sourceIDs, id)
			continue
		}
		if cloudAccounts[id] {
			continue
		}
		if setup.ShouldSyncAgentToCloud(configDir, owner, runtime, home, id) {
			sourceIDs = append(sourceIDs, id)
		}
	}
	return sourceIDs
}

func TestPreparationSkipsAgentsWithoutCloudOptIn(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".config/fennec")
	ids := []string{"codex", "claude", "pi"}
	prefs := desktopPreferences{}
	if got := preparationSyncAgents(home, "owner", "runtime", prefs, ids); len(got) != 0 {
		t.Fatalf("unset agents synced: %v", got)
	}
	if err := setup.SetCloudSyncPreference(configDir, "owner", "runtime", "codex", setup.CloudSyncOptedIn); err != nil {
		t.Fatal(err)
	}
	if got := preparationSyncAgents(home, "owner", "runtime", prefs, ids); len(got) != 1 || got[0] != "codex" {
		t.Fatalf("got %v", got)
	}
	if err := setup.SetCloudSyncPreference(configDir, "owner", "runtime", "codex", setup.CloudSyncOptedOut); err != nil {
		t.Fatal(err)
	}
	if got := preparationSyncAgents(home, "owner", "runtime", prefs, ids); len(got) != 0 {
		t.Fatalf("opted-out still synced: %v", got)
	}
}

func TestPreparationKeepsMigratedSyncedAgents(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".config/fennec")
	digest := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if err := setup.SaveNativeCredentialSyncState(home, setup.NativeCredentialSyncState{
		Scope: "owner/runtime",
		Mac:   map[string]string{"claude/.credentials.json": digest},
	}); err != nil {
		t.Fatal(err)
	}
	if err := setup.SaveNativeCloudPreference(configDir, "owner", "runtime", "pi", "login-fixture"); err != nil {
		t.Fatal(err)
	}
	got := preparationSyncAgents(home, "owner", "runtime", desktopPreferences{}, []string{"codex", "claude", "pi"})
	// claude migrates to opted_in from digests; pi has an isolated cloud login so
	// Mac gather skips it even though it is opted in.
	if len(got) != 1 || got[0] != "claude" {
		t.Fatalf("got %v", got)
	}
}
