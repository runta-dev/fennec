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

// FEN-902: without Magpie on the Mac, preparation still gathers every
// agent's sign-in for the cloud computer; only an agent signed out on the
// cloud computer (opted_out) or with its own cloud sign-in is left there.
func TestPreparationGathersAgentsWithoutLocalMagpie(t *testing.T) {
	home := t.TempDir()
	configDir := filepath.Join(home, ".config/fennec")
	ids := []string{"codex", "claude", "pi"}
	prefs := desktopPreferences{}
	if got := preparationSyncAgents(home, "owner", "runtime", prefs, ids); len(got) != 3 {
		t.Fatalf("unset agents not gathered: %v", got)
	}
	if err := setup.SetCloudSyncPreference(configDir, "owner", "runtime", "codex", setup.CloudSyncOptedOut); err != nil {
		t.Fatal(err)
	}
	if got := preparationSyncAgents(home, "owner", "runtime", prefs, ids); len(got) != 2 || got[0] != "claude" || got[1] != "pi" {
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
	// claude migrates to opted_in from digests and codex is unset (FEN-902:
	// both sync); pi has an isolated cloud login so Mac gather skips it.
	if len(got) != 2 || got[0] != "codex" || got[1] != "claude" {
		t.Fatalf("got %v", got)
	}
}
