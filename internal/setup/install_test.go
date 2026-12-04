package setup

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallAllowlist(t *testing.T) {
	for _, a := range []Agent{{"evil", "1.0.0"}, {"claude", "1.0.0;id"}, {"codex", "$(id)"}} {
		if _, err := EnsureAgentScript(a); err == nil {
			t.Fatalf("accepted %+v", a)
		}
	}
	s, err := EnsureAgentScript(Agent{"codex", "latest"})
	if err != nil || !strings.Contains(s, "@openai/codex@latest") || !strings.Contains(s, "--version") {
		t.Fatalf("%v %s", err, s)
	}
}

func TestEnsureAgentInstallsLatestOnlyWhenMissing(t *testing.T) {
	script, err := EnsureAgentScript(Agent{ID: "codex", Version: "latest"})
	if err != nil || !strings.Contains(script, "if [ -x \"$HOME/.local/fennec/agents/bin/codex\" ]") || strings.Contains(script, "npm view") || !strings.Contains(script, "npm install --global --no-audit --no-fund --loglevel=error --prefix \"$stage\" -- @openai/codex@latest") {
		t.Fatal(err, script)
	}
	if strings.Contains(script, "DetectVersions") {
		t.Fatal("local version used by latest installer")
	}
}

func TestEnsureAgentSkipsExistingAndInstallsMissing(t *testing.T) {
	for _, installed := range []bool{true, false} {
		t.Run(fmt.Sprintf("installed=%v", installed), func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, ".local/fennec/agents/bin")
			os.MkdirAll(bin, 0700)
			os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\necho 'unexpected version execution' >&2\nexit 99\n"), 0700)
			tools := filepath.Join(home, "tools")
			os.MkdirAll(tools, 0700)
			npm := `#!/bin/sh
if [ "$1" = view ]; then echo 0.167.0; exit 0; fi
printf 'install\n' >> "$HOME/install-count"
while [ "$1" != --prefix ]; do shift; done
shift
prefix=$1
mkdir -p "$prefix/bin"
printf '#!/bin/sh\necho "codex-cli 0.167.0"\n' > "$prefix/bin/codex"
chmod +x "$prefix/bin/codex"
`
			os.WriteFile(filepath.Join(tools, "npm"), []byte(npm), 0700)
			flock := "#!/bin/sh\nwhile [ \"$1\" != \"${1#-}\" ]; do shift; done\nshift\nexec >&$1\n"
			os.WriteFile(filepath.Join(tools, "flock"), []byte(flock), 0700)
			if !installed {
				os.Remove(filepath.Join(bin, "codex"))
			}
			script, err := EnsureAgentScript(Agent{ID: "codex", Version: "latest"})
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-s")
			cmd.Stdin = strings.NewReader(script)
			cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+tools+":/usr/bin:/bin")
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, output)
			}
			count, err := os.ReadFile(filepath.Join(home, "install-count"))
			if installed && !os.IsNotExist(err) {
				t.Fatal("current latest release was reinstalled")
			}
			if !installed && (err != nil || string(count) != "install\n") {
				t.Fatal("latest upgrade was not installed", err)
			}
		})
	}
}

func TestAdditionalAgentPackages(t *testing.T) {
	for id, pkg := range map[string]string{"pi": "@earendil-works/pi-coding-agent", "opencode": "@opencode/cli"} {
		script, err := EnsureAgentScript(Agent{ID: id, Version: "latest"})
		if err != nil || !strings.Contains(script, pkg+"@latest") {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func TestConcurrentSameVersionInstallsOnce(t *testing.T) {
	home := t.TempDir()
	tools := filepath.Join(home, "tools")
	os.MkdirAll(tools, 0700)
	linkInstallTestFlock(t, tools)
	npm := `#!/bin/sh
while [ "$1" != --prefix ]; do shift; done
shift
prefix=$1
printf 'install\n' >> "$HOME/install-count"
sleep 0.2
mkdir -p "$prefix/bin"
printf '#!/bin/sh\necho "codex-cli 0.166.0"\n' > "$prefix/bin/codex"
chmod +x "$prefix/bin/codex"
`
	os.WriteFile(filepath.Join(tools, "npm"), []byte(npm), 0700)
	script, err := EnsureAgentScript(Agent{"codex", "latest"})
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() {
			cmd := exec.Command("sh", "-s")
			cmd.Stdin = strings.NewReader(script)
			cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+tools+":/usr/bin:/bin")
			output, err := cmd.CombinedOutput()
			if err != nil {
				results <- fmt.Errorf("%w: %s", err, output)
			} else {
				results <- nil
			}
		}()
	}
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	count, err := os.ReadFile(filepath.Join(home, "install-count"))
	if err != nil || string(count) != "install\n" {
		t.Fatalf("duplicate installation: %q %v", count, err)
	}
}

// The child PATH is deliberately minimal. macOS installs flock outside /usr/bin;
// retain the real lock implementation so concurrent installer tests stay real.
func linkInstallTestFlock(t *testing.T, directory string) {
	t.Helper()
	path, err := exec.LookPath("flock")
	if err != nil {
		t.Skip("cloud installer test requires flock")
	}
	if err := os.Symlink(path, filepath.Join(directory, "flock")); err != nil {
		t.Fatal(err)
	}
}
