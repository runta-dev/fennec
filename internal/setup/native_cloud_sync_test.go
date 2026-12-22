package setup

import (
	"path/filepath"
	"testing"
)

// FEN-902: the Mac's sign-ins reach the cloud computer (and its Magpie)
// unless the person signed the agent out there; a Mac without Magpie used
// to upload nothing, leaving the gateway without an available model.
func TestShouldSyncAgentToCloudUnlessOptedOut(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	if !ShouldSyncAgentToCloud(dir, "owner", "runtime", home, "codex") {
		t.Fatal("unset must sync")
	}
	if err := SetCloudSyncPreference(dir, "owner", "runtime", "codex", CloudSyncOptedIn); err != nil {
		t.Fatal(err)
	}
	if !ShouldSyncAgentToCloud(dir, "owner", "runtime", home, "codex") {
		t.Fatal("opted_in must sync")
	}
	if err := SetCloudSyncPreference(dir, "owner", "runtime", "codex", CloudSyncOptedOut); err != nil {
		t.Fatal(err)
	}
	if ShouldSyncAgentToCloud(dir, "owner", "runtime", home, "codex") {
		t.Fatal("opted_out must not sync")
	}
	if !ShouldSyncAgentToCloud(dir, "owner", "runtime", home, "claude") {
		t.Fatal("other agents stay unset and sync")
	}
}

func TestMigrateCloudSyncFromLoginAndDigests(t *testing.T) {
	dir := t.TempDir()
	home := t.TempDir()
	if err := SaveNativeCloudPreference(dir, "owner", "runtime", "claude", "login-fixture"); err != nil {
		t.Fatal(err)
	}
	digest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := SaveNativeCredentialSyncState(home, NativeCredentialSyncState{
		Scope: "owner/runtime",
		Mac:   map[string]string{"codex/auth.json": digest},
		Cloud: map[string]string{"pi/auth.json": digest},
	}); err != nil {
		t.Fatal(err)
	}
	MigrateCloudSyncPreferences(dir, "owner", "runtime", home)
	for _, agent := range []string{"claude", "codex", "pi"} {
		if CloudSyncPreference(dir, "owner", "runtime", agent) != CloudSyncOptedIn {
			t.Fatalf("%s want opted_in, got %q", agent, CloudSyncPreference(dir, "owner", "runtime", agent))
		}
	}
	if CloudSyncPreference(dir, "owner", "runtime", "cursor") != CloudSyncUnset {
		t.Fatal("unrelated agent changed")
	}
	// Opted-out stays opted-out even when digests exist.
	if err := SetCloudSyncPreference(dir, "owner", "runtime", "codex", CloudSyncOptedOut); err != nil {
		t.Fatal(err)
	}
	MigrateCloudSyncPreferences(dir, "owner", "runtime", home)
	if CloudSyncPreference(dir, "owner", "runtime", "codex") != CloudSyncOptedOut {
		t.Fatal("migration overwrote opted_out")
	}
	if _, err := filepath.Glob(filepath.Join(dir, "users", "*", "native-cloud-sync.json")); err != nil {
		t.Fatal(err)
	}
}

func TestSetCloudSyncPreferenceRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	if err := SetCloudSyncPreference(dir, "owner", "runtime", "codex", "maybe"); err == nil {
		t.Fatal("invalid state accepted")
	}
	if err := SetCloudSyncPreference(dir, "owner", "runtime", "../x", CloudSyncOptedIn); err == nil {
		t.Fatal("invalid agent accepted")
	}
}
