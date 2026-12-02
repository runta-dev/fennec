package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"fennec/internal/byoc/byoctest"
	"fennec/internal/cloudtarget"
)

func TestPreparedAgentIDs(t *testing.T) {
	cloud := []string{"claude", "codex", "pi", "kimi", "cursor", "grok", "opencode", "agy", "inkwell"}
	installed := map[string]bool{"cursor": true}
	want := []string{"cursor", "grok", "opencode", "agy", "inkwell"}
	if got := preparedAgentIDs(cloud, installed, nil); !reflect.DeepEqual(got, want) {
		t.Fatalf("unselected = %v, want %v", got, want)
	}
	want = []string{"codex", "cursor", "grok", "opencode", "agy", "inkwell"}
	if got := preparedAgentIDs(cloud, installed, map[string]bool{"codex": true}); !reflect.DeepEqual(got, want) {
		t.Fatalf("codex selected = %v, want %v", got, want)
	}
	if got := preparedAgentIDs(cloud, nil, nil); !reflect.DeepEqual(got, cloud) {
		t.Fatalf("nothing discovered = %v, want all", got)
	}
}

func writeTakeoverPreferences(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestSavedTakeoverAgents(t *testing.T) {
	home := t.TempDir()
	path := cloudtarget.TakeoverPreferencesPath(home)
	if got := savedTakeoverAgents(path, "r"); len(got) != 0 {
		t.Fatalf("missing file = %v", got)
	}
	writeTakeoverPreferences(t, path, `{"runtime_id":"r","agents":["codex","cursor"]}`)
	if got := savedTakeoverAgents(path, "r"); !got["codex"] || !got["cursor"] || len(got) != 2 {
		t.Fatalf("saved = %v", got)
	}
	// A selection saved for the previous computer never applies to its replacement.
	if got := savedTakeoverAgents(path, "replacement"); len(got) != 0 {
		t.Fatalf("runtime mismatch = %v", got)
	}
	if got := savedTakeoverAgents(path, ""); len(got) != 0 {
		t.Fatalf("empty runtime = %v", got)
	}
	writeTakeoverPreferences(t, path, `{"agents":["codex"]}`)
	if got := savedTakeoverAgents(path, "r"); len(got) != 0 {
		t.Fatalf("missing runtime_id = %v", got)
	}
	writeTakeoverPreferences(t, path, `{"runtime_id":"r","agents":`)
	if got := savedTakeoverAgents(path, "r"); len(got) != 0 {
		t.Fatalf("malformed = %v", got)
	}
	// Fallback inventory is the default one.
	cloud := []string{"claude", "codex", "cursor"}
	want := []string{"cursor"}
	if got := preparedAgentIDs(cloud, map[string]bool{"cursor": true}, savedTakeoverAgents(path, "r")); !reflect.DeepEqual(got, want) {
		t.Fatalf("fallback inventory = %v, want %v", got, want)
	}
}

// The selection is read from the selected computer's own file, so a local
// self-hosted pairing never leaks into a Runta preparation or the reverse.
func TestTakeoverPreferencesFollowTheSelectedComputer(t *testing.T) {
	home := t.TempDir()
	runtaComputer := newRuntaComputer(home, "token", false)
	paired := byoctest.New(t).Pair(t, home)
	hosted := selfHostedComputer{home: home, machine: paired.MachineID}
	if runtaComputer.TakeoverPreferencesPath() == hosted.TakeoverPreferencesPath() {
		t.Fatal("Runta and self-hosted computers share a preferences file")
	}
	writeTakeoverPreferences(t, runtaComputer.TakeoverPreferencesPath(), `{"runtime_id":"shared","agents":["codex"]}`)
	writeTakeoverPreferences(t, hosted.TakeoverPreferencesPath(), `{"runtime_id":"`+paired.MachineID+`","agents":["claude"]}`)
	// The pairing on disk would make the global helper choose the BYOC file.
	if cloudtarget.TakeoverPreferencesPath(home) != hosted.TakeoverPreferencesPath() {
		t.Fatal("test needs the pairing to select the BYOC file")
	}
	if got := savedTakeoverAgents(runtaComputer.TakeoverPreferencesPath(), "shared"); !got["codex"] || got["claude"] || len(got) != 1 {
		t.Fatalf("Runta computer read %v", got)
	}
	if got := savedTakeoverAgents(hosted.TakeoverPreferencesPath(), paired.MachineID); !got["claude"] || got["codex"] || len(got) != 1 {
		t.Fatalf("self-hosted computer read %v", got)
	}
	if got := savedTakeoverAgents(runtaComputer.TakeoverPreferencesPath(), paired.MachineID); len(got) != 0 {
		t.Fatalf("Runta file matched a BYOC runtime = %v", got)
	}
}
