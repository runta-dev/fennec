package cli

import (
	"fennec/internal/setup"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestWithGitIdentityLeavesInputsAloneWithoutAnIdentity(t *testing.T) {
	inputs := []string{"codex"}
	if got := withGitIdentity(inputs, setup.GitIdentity{}); !reflect.DeepEqual(got, any(inputs)) {
		t.Fatalf("inputs changed: %v", got)
	}
	if got := withGitIdentity(inputs, setup.GitIdentity{Name: "A", Email: "not-valid"}); !reflect.DeepEqual(got, any(inputs)) {
		t.Fatalf("invalid identity changed inputs: %v", got)
	}
}

// A new or changed identity prepares the runtime again, so an existing cloud
// computer picks it up; an unchanged one keeps its checkpoint.
func TestGitIdentityChangesInstallationFingerprint(t *testing.T) {
	home, artifacts := t.TempDir(), t.TempDir()
	for _, name := range []string{"fennec-terminal-linux-amd64", "fennec-terminal-linux-arm64"} {
		if err := os.WriteFile(filepath.Join(artifacts, name), []byte("artifact"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fingerprint := func(identity setup.GitIdentity) string {
		t.Helper()
		value, err := installationFingerprint(home, "account", "runtime", withGitIdentity([]string{"codex"}, identity), artifacts)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	none := fingerprint(setup.GitIdentity{})
	first := fingerprint(setup.GitIdentity{Name: "A", Email: "a@example.test"})
	if none == first {
		t.Fatal("adding an identity kept the checkpoint")
	}
	if first != fingerprint(setup.GitIdentity{Name: "A", Email: "a@example.test"}) {
		t.Fatal("same identity changed the fingerprint")
	}
	if first == fingerprint(setup.GitIdentity{Name: "B", Email: "b@example.test"}) {
		t.Fatal("changed identity kept the checkpoint")
	}
}
