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
 '--version ') echo 'hc 0.1.18';;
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
