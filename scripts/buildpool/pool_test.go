package buildpool

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func poolCommand(t *testing.T, state, body string) *exec.Cmd {
	t.Helper()
	script, err := filepath.Abs("../macos-build-pool.sh")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	command := exec.CommandContext(ctx, "sh", "-c", `. "$1"; pool_has_room() { return 0; }; `+body, "pool-test", script)
	command.Env = append(os.Environ(), "FENNEC_DEV_STATE_DIR="+state, "FENNEC_DEV_SLOTS=2", "FENNEC_DEV_LOCK_TIMEOUT=0")
	return command
}

func startHolder(t *testing.T, state, name string) *exec.Cmd {
	t.Helper()
	ready := filepath.Join(state, name)
	command := poolCommand(t, state, `pool_acquire || exit $?; echo "$pool_slot $build_dir" > "$pool_dir/`+name+`"; read answer < "$pool_dir/`+name+`.fifo"`)
	if output, err := exec.Command("mkfifo", ready+".fifo").CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, output)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(ready); err == nil {
			return command
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("slot holder did not become ready")
	return nil
}

func TestSlotsExcludePeersAndRecoverAfterExit(t *testing.T) {
	state := t.TempDir()
	first := startHolder(t, state, "first")
	startHolder(t, state, "second")
	firstSlot, _ := os.ReadFile(filepath.Join(state, "first"))
	secondSlot, _ := os.ReadFile(filepath.Join(state, "second"))
	if !strings.HasPrefix(string(firstSlot), "1 ") || !strings.HasPrefix(string(secondSlot), "2 ") || !strings.Contains(string(secondSlot), "fennec-build-2") {
		t.Fatalf("slots did not isolate directories: %q %q", firstSlot, secondSlot)
	}
	output, err := poolCommand(t, state, `pool_acquire`).CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
		t.Fatalf("third build must defer, got %v %s", err, output)
	}
	if err := first.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = first.Wait()
	output, err = poolCommand(t, state, `pool_acquire; test "$pool_slot" = 1`).CombinedOutput()
	if err != nil {
		t.Fatalf("exited process retained its lease: %v %s", err, output)
	}
}

func TestInstallLockOrderDoesNotDeadlock(t *testing.T) {
	state := t.TempDir()
	first := startHolder(t, state, "first")
	second := poolCommand(t, state, `pool_acquire; touch "$pool_dir/second-ready"; pool_install_lock; echo installed`)
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(state, "second-ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("second slot did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	output, err := poolCommand(t, state, `pool_init; exec 8>>"$pool_dir/install.lock"; perl -MFcntl=:flock -e 'open(my $handle, ">&=", 8) or die; flock($handle, LOCK_EX | LOCK_NB) or exit 1'`).CombinedOutput()
	if err != nil {
		t.Fatalf("waiting for the legacy build must not hold install.lock: %v %s", err, output)
	}
	_ = first.Process.Kill()
	_ = first.Wait()
	if err := second.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestResourcePressureDefersBeforeTakingSlot(t *testing.T) {
	state := t.TempDir()
	output, err := poolCommand(t, state, `pool_has_room() { return 1; }; pool_acquire`).CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
		t.Fatalf("pressure should defer: %v %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(state, "build.lock")); !os.IsNotExist(err) {
		t.Fatalf("pressure acquired a lock: %v", err)
	}
}

func TestExternalStorageFallbackAndFiveSlotConfiguration(t *testing.T) {
	state := t.TempDir()
	external := filepath.Join(t.TempDir(), "fennec-build")
	if err := os.Mkdir(external, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "external-build-root"), []byte(external), 0600); err != nil {
		t.Fatal(err)
	}
	command := poolCommand(t, state, `FENNEC_DEV_SLOTS=5; pool_init; printf '%s|%s|%s' "$pool_base" "$pool_slots" "$pool_storage_dir"`)
	output, err := command.CombinedOutput()
	if err != nil || string(output) != external+"|5|"+external {
		t.Fatalf("external storage: %v %s", err, output)
	}
	if err := os.Remove(external); err != nil {
		t.Fatal(err)
	}
	command = poolCommand(t, state, `FENNEC_DEV_SLOTS=5; pool_init; test "$pool_slots" = 1 && test "$pool_base" = "$HOME/repos/runta-dev/fennec-build-internal" && test "$pool_storage_dir" = "$pool_dir"`)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("offline storage did not fall back: %v %s", err, output)
	}
}

func TestCancelledRunnerDoesNotAcquireSlot(t *testing.T) {

	state := t.TempDir()
	output, err := poolCommand(t, state, `pool_owner_alive() { return 1; }; pool_acquire`).CombinedOutput()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 75 {
		t.Fatalf("orphaned CI must defer, got %v %s", err, output)
	}
	if _, err := os.Stat(filepath.Join(state, "build.lock")); !os.IsNotExist(err) {
		t.Fatalf("orphaned CI acquired a lock: %v", err)
	}
	ledger, err := os.ReadFile(filepath.Join(state, "pool.tsv"))
	if err != nil || !strings.Contains(string(ledger), "\torphaned\t") {
		t.Fatalf("missing orphaned request event: %v %s", err, ledger)
	}
}

func TestDiskBudgetsKeepSmallChecksRunnable(t *testing.T) {
	script, err := filepath.Abs("../macos-build-pool.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		tag      string
		freeKiB  string
		wantRoom bool
	}{
		{"ci-platform", "15728640", true},
		{"ci-package", "15728640", false},
		{"ci-package", "26214400", true},
		{"ci-desktop", "26214400", false},
		{"FEN-794", "26214400", false},
		{"ci-platform", "9437184", false},
	} {
		t.Run(check.tag+"-"+check.freeKiB, func(t *testing.T) {
			command := exec.Command("sh", "-c", `. "$1"; unset FENNEC_DEV_MIN_FREE_KIB FENNEC_DEV_PERSONAL_MAC FENNEC_DEV_MIN_MEMORY_PERCENT; tag=$2; free_kib=$3; pool_dir=/tmp; df() { printf 'header\ndisk 99999999 0 %s\n' "$free_kib"; }; memory_pressure() { echo 'System-wide memory free percentage: 90%'; }; pool_has_room`, "disk-budget-test", script, check.tag, check.freeKiB)
			output, err := command.CombinedOutput()
			if (err == nil) != check.wantRoom {
				t.Fatalf("room=%v, want %v: %v %s", err == nil, check.wantRoom, err, output)
			}
		})
	}
}
