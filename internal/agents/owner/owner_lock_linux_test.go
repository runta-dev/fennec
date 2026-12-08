//go:build linux

package owner

import (
	"os"
	"os/exec"
	"testing"
)

// FEN-1238: independent services must share the lock, not just goroutines.
func TestOwnerProjectLockAcrossProcesses(t *testing.T) {
	if dir := os.Getenv("FENNEC_OWNER_LOCK_TEST_DIR"); dir != "" {
		release, locked, err := lockProjectOwner(dir)
		if err != nil {
			t.Fatal(err)
		}
		if locked {
			release()
			t.Fatal("child acquired parent's project lock")
		}
		return
	}
	dir := t.TempDir()
	release, locked, err := lockProjectOwner(dir)
	if err != nil || !locked {
		t.Fatalf("parent lock: %v, %v", locked, err)
	}
	defer release()
	cmd := exec.Command(os.Args[0], "-test.run=^TestOwnerProjectLockAcrossProcesses$")
	cmd.Env = append(os.Environ(), "FENNEC_OWNER_LOCK_TEST_DIR="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child: %v\n%s", err, out)
	}
}
