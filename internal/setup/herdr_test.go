package setup

import (
	"encoding/json"
	"errors"
	"fennec/internal/toolpath"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestHerdrCompatibilityPreservesInstalledAndRunningCore(t *testing.T) {
	for _, test := range []struct {
		name, pinned, installed, running, verified string
		wantExit                                   int
	}{
		{"newer-reviewed", "0.1.18", "0.1.21", "0.1.21", "", 0},
		{"intermediate-reviewed", "0.1.18", "0.1.19", "0.1.19", "", 0},
		{"draft-wait-reviewed", "0.1.18", "0.1.20", "0.1.20", "", 0},
		{"unknown-newer", HerdrCoreVersion, "0.1.22", "0.1.22", "", 78},
		{"unknown-major", HerdrCoreVersion, "1.0.0", "1.0.0", "", 78},
		{"prerelease", HerdrCoreVersion, "0.1.22-dev", "", "", 78},
		{"newer-running-than-disk", HerdrCoreVersion, HerdrCoreVersion, "1.0.0", "", 78},
		{"verified-newer", HerdrCoreVersion, "0.1.22", "0.1.22", "0.1.22", 0},
		{"changed-after-probe", HerdrCoreVersion, "0.1.23", "0.1.23", "0.1.22", 78},
		{"verified-running-newer-than-disk", HerdrCoreVersion, HerdrCoreVersion, "0.1.22", "0.1.22", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := t.TempDir()
			bin := filepath.Join(home, ".local/bin")
			os.MkdirAll(bin, 0700)
			path := filepath.Join(bin, "herdr-core")
			fake := `#!/bin/sh
case "$1 $2" in
 '--version ') echo 'hc ` + test.installed + `';;
 'server status') echo '{"version":"` + test.running + `"}';;
 'ls --json') echo '{"terminals":[]}';;
 *) echo unexpected-mutation >&2; exit 97;;
esac
`
			os.WriteFile(path, []byte(fake), 0700)
			cmd := exec.Command("sh", "-s")
			cmd.Env = append(os.Environ(), "HOME="+home)
			cmd.Stdin = strings.NewReader(herdrSetupScriptWithVerifiedVersion(test.pinned, test.verified))
			out, err := cmd.CombinedOutput()
			if test.wantExit == 0 && err != nil {
				t.Fatalf("compatible core rejected: %v: %s", err, out)
			}
			if test.wantExit != 0 {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != test.wantExit || !strings.Contains(string(out), HerdrUpdateRequiredStatus) {
					t.Fatalf("expected update required exit %d, got %v: %s", test.wantExit, err, out)
				}
			}
			if after, _ := os.ReadFile(path); string(after) != fake {
				t.Fatal("installed core was replaced")
			}
		})
	}
}

func TestHerdrHelloCompatibility(t *testing.T) {
	const hello = `{"jsonrpc":"2.0","id":1,"result":{"generation":1,"version":"0.1.22","methods":["server.status","server.restart","terminal.run","terminal.list","terminal.get","terminal.read","terminal.send","terminal.keys","terminal.put","terminal.kill","terminal.label","terminal.keep","terminal.attach","doc.get","doc.set","events.subscribe"],"features":["framed","attach","events","status","shell","resize_notifications","automatic_input"]}}`
	for _, test := range []struct{ name, raw, want string }{
		{"compatible", hello, "0.1.22"},
		{"new-generation", strings.Replace(hello, `"generation":1`, `"generation":2`, 1), ""},
		{"missing-method", strings.Replace(hello, `"terminal.send",`, "", 1), ""},
		{"missing-feature", strings.Replace(hello, `"automatic_input"`, `"other"`, 1), ""},
		{"prerelease", strings.Replace(hello, "0.1.22", "0.1.22-dev", 1), ""},
		{"wrong-reply", strings.Replace(hello, `"id":1`, `"id":2`, 1), ""},
		{"rpc-error", strings.Replace(hello, `"id":1`, `"id":1,"error":{"code":-32000}`, 1), ""},
		{"invalid-json", "truncated", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := compatibleHerdrVersion([]byte(test.raw)); got != test.want {
				t.Fatalf("got %q, want %q", got, test.want)
			}
		})
	}
	var additive map[string]any
	if err := json.Unmarshal([]byte(hello), &additive); err != nil {
		t.Fatal(err)
	}
	additive["result"].(map[string]any)["new_metadata"] = true
	raw, _ := json.Marshal(additive)
	if got := compatibleHerdrVersion(raw); got != "0.1.22" {
		t.Fatal("additive response fields rejected")
	}
}

func TestHerdrReconcileStartsStoppedCoreOnce(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	os.MkdirAll(bin, 0700)
	fake := `#!/bin/sh
case "$1 $2" in
 '--version ') echo 'hc ` + HerdrCoreVersion + `';;
 'server status') test -f "$HOME/core-running";;
 'server start') echo start >> "$HOME/starts"; touch "$HOME/core-running";;
 'ls --json') test -f "$HOME/core-running";;
 *) exit 97;;
esac
`
	os.WriteFile(filepath.Join(bin, "herdr-core"), []byte(fake), 0700)
	for i := 0; i < 2; i++ {
		cmd := exec.Command("sh", "-s")
		cmd.Env = append(os.Environ(), "HOME="+home)
		cmd.Stdin = strings.NewReader(HerdrSetupScript)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, output)
		}
	}
	data, _ := os.ReadFile(filepath.Join(home, "starts"))
	if string(data) != "start\n" {
		t.Fatalf("unexpected starts: %q", data)
	}
}
func TestHerdrReconcilePreservesUnrecognizedVersion(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	os.MkdirAll(bin, 0700)
	path := filepath.Join(bin, "herdr-core")
	original := []byte("#!/bin/sh\necho 'hc 9.0.0'\n")
	os.WriteFile(path, original, 0700)
	cmd := exec.Command("sh", "-s")
	cmd.Env = append(os.Environ(), "HOME="+home)
	cmd.Stdin = strings.NewReader(HerdrSetupScript)
	if cmd.Run() == nil {
		t.Fatal("unknown version replaced or accepted")
	}
	after, _ := os.ReadFile(path)
	if string(after) != string(original) {
		t.Fatal("replaced user binary")
	}
}

// The Herdr server's environment is inherited by what it starts, so its PATH
// must carry Fennec's bins and the Go and Rust toolchain directories.
func TestHerdrSetupScriptUsesSharedSessionPath(t *testing.T) {
	if got := strings.Count(HerdrSetupScript, toolpath.ShellExport); got != 2 {
		t.Fatalf("shared PATH export appears %d times", got)
	}
	if strings.Contains(HerdrSetupScript, `/agents/bin:$HOME/.local/bin:$PATH"`) {
		t.Fatal("legacy PATH export remains")
	}
}

func TestHerdrSelfHealsStaleSocketAndLock(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	stateDir := filepath.Join(home, ".local/state/herdr-core/default")
	os.MkdirAll(bin, 0700)
	os.MkdirAll(stateDir, 0700)
	// Seed stale socket and lock files left behind by a crashed server.
	os.WriteFile(filepath.Join(stateDir, "default.sock"), []byte("stale"), 0600)
	os.WriteFile(filepath.Join(stateDir, "core.lock"), []byte("stale"), 0600)
	fake := `#!/bin/sh
state="$HOME/.local/state/herdr-core/default"
case "$1 $2" in
 '--version ') echo 'hc ` + HerdrCoreVersion + `';;
 'server status') test -f "$HOME/core-running";;
 'server start')
  if [ -e "$state/default.sock" ] || [ -e "$state/core.lock" ]; then
   echo 'address already in use' >&2
   exit 1
  fi
  touch "$HOME/core-running"
  ;;
 'ls --json') test -f "$HOME/core-running";;
 *) exit 97;;
esac
`
	os.WriteFile(filepath.Join(bin, "herdr-core"), []byte(fake), 0700)
	cmd := exec.Command("sh", "-s")
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+filepath.Join(home, ".local/state"))
	cmd.Stdin = strings.NewReader(HerdrSetupScript)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("expected stale socket/lock to self-heal: %v\n%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "default.sock")); !os.IsNotExist(err) {
		t.Fatalf("stale socket was not cleaned")
	}
}

func TestHerdrSelfHealsTruncatedBinaryBeforeDownload(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local/bin")
	stateDir := filepath.Join(home, ".local/state/herdr-core/default")
	os.MkdirAll(bin, 0700)
	os.MkdirAll(stateDir, 0700)
	// Truncated binary and stale socket from an interrupted install.
	corruptPath := filepath.Join(bin, "herdr-core")
	os.WriteFile(corruptPath, []byte("\x7fELFtruncated"), 0700)
	os.WriteFile(filepath.Join(stateDir, "default.sock"), []byte("stale"), 0600)
	// Stub curl to fail immediately so we verify cleanup without hitting network.
	stubBin := filepath.Join(home, "stub-bin")
	os.MkdirAll(stubBin, 0700)
	os.WriteFile(filepath.Join(stubBin, "curl"), []byte("#!/bin/sh\necho 'stub-curl-invoked' >&2\nexit 42\n"), 0700)
	cmd := exec.Command("sh", "-s")
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_STATE_HOME="+filepath.Join(home, ".local/state"), "PATH="+stubBin+":"+os.Getenv("PATH"))
	cmd.Stdin = strings.NewReader(HerdrSetupScript)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected stub curl to fail")
	}
	if !strings.Contains(string(out), "stub-curl-invoked") {
		t.Fatalf("expected script to clean corrupted binary and attempt reinstall, got: %s", out)
	}
	if _, err := os.Stat(corruptPath); !os.IsNotExist(err) {
		t.Fatalf("corrupted herdr-core was not removed before reinstall")
	}
	if _, err := os.Stat(filepath.Join(stateDir, "default.sock")); !os.IsNotExist(err) {
		t.Fatalf("stale socket was not removed before reinstall")
	}
}
