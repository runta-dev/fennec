package setup

import (
	"fennec/internal/toolpath"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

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
