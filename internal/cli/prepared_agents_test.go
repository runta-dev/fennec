package cli

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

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

func TestSavedTakeoverAgents(t *testing.T) {
	home := t.TempDir()
	if got := savedTakeoverAgents(home); len(got) != 0 {
		t.Fatalf("missing file = %v", got)
	}
	path := cloudtarget.TakeoverPreferencesPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"runtime_id":"r","agents":["codex","cursor"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := savedTakeoverAgents(home); !got["codex"] || !got["cursor"] || len(got) != 2 {
		t.Fatalf("saved = %v", got)
	}
}
