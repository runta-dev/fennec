package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runNodeSetupFixture(t *testing.T, home string) {
	t.Helper()
	nodeBin := filepath.Join(home, ".local/fennec/node/bin")
	if err := os.MkdirAll(nodeBin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeBin, "node"), []byte("#!/bin/sh\necho v22.22.0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeBin, "npx"), []byte("#!/bin/sh\necho npx\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tools := filepath.Join(home, "tools")
	if err := os.MkdirAll(tools, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tools, "fd"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-s")
	cmd.Stdin = strings.NewReader(NodeSetupScript)
	cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+tools+":/usr/bin:/bin")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("NodeSetupScript failed: %v\n%s", err, output)
	}
}

func TestNodeSetupSymlinksNodeAndNpxIdempotently(t *testing.T) {
	home := t.TempDir()
	runNodeSetupFixture(t, home)
	runNodeSetupFixture(t, home)

	for _, tool := range []string{"node", "npx"} {
		want := filepath.Join(home, ".local/fennec/node/bin", tool)
		got, err := os.Readlink(filepath.Join(home, ".local/bin", tool))
		if err != nil {
			t.Fatalf("readlink %s: %v", tool, err)
		}
		if got != want {
			t.Fatalf("%s symlink = %q, want %q", tool, got, want)
		}
	}
}

func TestNodeSetupPreservesExistingNonFennecNode(t *testing.T) {
	t.Run("regular_file", func(t *testing.T) {
		home := t.TempDir()
		localBin := filepath.Join(home, ".local/bin")
		if err := os.MkdirAll(localBin, 0700); err != nil {
			t.Fatal(err)
		}
		existing := filepath.Join(localBin, "node")
		content := "#!/bin/sh\necho custom-node\n"
		if err := os.WriteFile(existing, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}

		runNodeSetupFixture(t, home)

		info, err := os.Lstat(existing)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			t.Fatal("existing regular node file was replaced with a symlink")
		}
		got, err := os.ReadFile(existing)
		if err != nil || string(got) != content {
			t.Fatalf("existing node content = %q (%v), want %q", got, err, content)
		}
	})

	t.Run("external_symlink", func(t *testing.T) {
		home := t.TempDir()
		localBin := filepath.Join(home, ".local/bin")
		if err := os.MkdirAll(localBin, 0700); err != nil {
			t.Fatal(err)
		}
		external := filepath.Join(home, "custom/node")
		existing := filepath.Join(localBin, "node")
		if err := os.Symlink(external, existing); err != nil {
			t.Fatal(err)
		}

		runNodeSetupFixture(t, home)

		got, err := os.Readlink(existing)
		if err != nil {
			t.Fatal(err)
		}
		if got != external {
			t.Fatalf("external node symlink = %q, want %q", got, external)
		}
	})
}

func TestNodeSetupUsesInstallLockWhenFlockPresent(t *testing.T) {
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock not available")
	}
	home := t.TempDir()
	runNodeSetupFixture(t, home)
	lockPath := filepath.Join(home, ".local/fennec/install-locks/node.lock")
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("expected node.lock at %s: %v", lockPath, err)
	}
}
