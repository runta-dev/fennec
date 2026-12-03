package main

// Tests for scripts/qa/test-slot.sh (fennec-test-slot) stale-holder reclaim
// and perf-guard priority (FEN-681). The script's functions run under bash
// with tart and ssh replaced by mocks, in a temporary HOME.

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const tartMock = `#!/bin/bash
case "$1" in
list) echo fennec-base ;;
clone|stop|delete) ;;
run) echo 'vnc://:private-test-password@127.0.0.1:5901'; exec sleep 60 ;;
ip) echo 127.0.0.1 ;;
*) exit 99 ;;
esac
`

// slotEnv prepares a HOME with mocked tart/ssh and returns it.
func slotEnv(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{"tart": tartMock, "ssh": "#!/bin/sh\nexit 0\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, ".local/state/fennec-test-slots"), 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// hold writes a lease for slot as if acquired age ago, with a heartbeat beatAge
// ago (negative: none), and a live fake VM process. legacy omits ACQUIRED_EPOCH
// (leases written before FEN-681) and dates meta.env instead.
func hold(t *testing.T, home, slot, holder string, age, beatAge time.Duration, legacy bool) {
	t.Helper()
	vm := exec.Command("sleep", "120")
	if err := vm.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vm.Process.Kill(); _, _ = vm.Process.Wait() })
	ld := filepath.Join(home, ".local/state/fennec-test-slots", slot+".lock")
	if err := os.MkdirAll(ld, 0700); err != nil {
		t.Fatal(err)
	}
	acquired := time.Now().Add(-age)
	meta := fmt.Sprintf("SLOT=%s\nHOLDER=%s\nACQUIRED_AT=\"%s\"\n", slot, holder,
		acquired.In(time.FixedZone("UTC+8", 8*3600)).Format("2006-01-02 15:04:05 (UTC+8)"))
	if !legacy {
		meta += fmt.Sprintf("ACQUIRED_EPOCH=%d\n", acquired.Unix())
	}
	if slot != "jarvis" {
		meta += fmt.Sprintf("TART_PID=%d\nVM_NAME=fennec-%s\nVM_IP=127.0.0.1\n", vm.Process.Pid, slot)
	}
	mf := filepath.Join(ld, "meta.env")
	if err := os.WriteFile(mf, []byte(meta), 0600); err != nil {
		t.Fatal(err)
	}
	if legacy {
		if err := os.Chtimes(mf, acquired, acquired); err != nil {
			t.Fatal(err)
		}
	}
	if beatAge >= 0 {
		beat := fmt.Sprintf("%d\n", time.Now().Add(-beatAge).Unix())
		if err := os.WriteFile(filepath.Join(ld, "heartbeat"), []byte(beat), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// slotScript runs the given bash after test-slot.sh's functions are defined.
func slotScript(t *testing.T, home, script string) (string, error) {
	t.Helper()
	raw, err := os.ReadFile("../test-slot.sh")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Split(string(raw), "case \"${1:-}\" in")[0]
	body += "\nexport PATH=\"$QA_DIR:$PATH\"\n" + script
	cmd := exec.Command("bash", "-c", body)
	cmd.Env = append(os.Environ(), "HOME="+home, "QA_DIR="+home)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func readLog(t *testing.T, home string) string {
	raw, _ := os.ReadFile(filepath.Join(home, ".local/state/fennec-test-slots/reclaim.log"))
	return string(raw)
}

// FEN-672 held vm2 from 06:49 without any heartbeat: the next acquire takes it
// back and logs who held it and for how long. A holder whose lease is just as
// old but has a recent heartbeat keeps its slot.
func TestAcquireReclaimsHolderWithoutHeartbeat(t *testing.T) {
	home := slotEnv(t)
	hold(t, home, "vm1", "FEN-686", 3*time.Hour, 10*time.Minute, false)
	hold(t, home, "vm2", "FEN-672", 4*time.Hour+51*time.Minute, -1, true)
	out, err := slotScript(t, home, `
cmd_acquire --holder FEN-700 --slot vm --timeout 0 > "$QA_DIR/acquire.out"
grep -qx 'SLOT=vm2' "$QA_DIR/acquire.out"
grep -qx 'HOLDER=FEN-700' "$STATE_DIR/vm2.lock/meta.env"
grep -qx 'HOLDER=FEN-686' "$STATE_DIR/vm1.lock/meta.env"
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	log := readLog(t, home)
	if strings.Count(log, "\n") != 1 || !strings.Contains(log, "reclaimed vm2 from FEN-672: no heartbeat for 4h5") ||
		!strings.Contains(log, "held 4h5") || !strings.Contains(log, "limit 2h00m") {
		t.Fatalf("reclaim.log = %q", log)
	}
	if !strings.Contains(out, "reclaimed vm2 from FEN-672") {
		t.Fatalf("reclaim was not reported: %s", out)
	}
}

func TestLiveHoldersAreNeverReclaimed(t *testing.T) {
	home := slotEnv(t)
	hold(t, home, "vm1", "FEN-686", 5*time.Hour, time.Minute, false)
	hold(t, home, "vm2", "FEN-678", 20*time.Minute, -1, false)
	out, err := slotScript(t, home, `
if (cmd_acquire --holder FEN-700 --slot vm --timeout 0); then exit 90; fi
cmd_reclaim_stale
test -d "$STATE_DIR/vm1.lock" && test -d "$STATE_DIR/vm2.lock"
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if log := readLog(t, home); log != "" {
		t.Fatalf("live holder reclaimed: %s", log)
	}
}

// Using a slot renews its heartbeat; a holder whose slot was reclaimed learns
// so from heartbeat.
func TestHeartbeat(t *testing.T) {
	home := slotEnv(t)
	hold(t, home, "vm1", "FEN-1", 3*time.Hour, -1, false)
	out, err := slotScript(t, home, `
stale_reason vm1 >/dev/null
cmd_info vm1 >/dev/null
if stale_reason vm1; then exit 91; fi
cmd_heartbeat vm1 --holder FEN-1
if (cmd_heartbeat vm1 --holder FEN-2 2>/dev/null); then exit 92; fi
if (cmd_heartbeat vm2 --holder FEN-1 2>/dev/null); then exit 93; fi
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// The cloud sweeper reclaims a lease whose thread's session has ended, but
// only that exact lease: a re-acquired slot is left alone.
func TestReclaimEndedSessionOnlyMatchingLease(t *testing.T) {
	home := slotEnv(t)
	hold(t, home, "vm2", "FEN-672", 30*time.Minute, time.Minute, false)
	out, err := slotScript(t, home, `
IFS=$'\t' read -r _ holder acq _ _ <<<"$(cmd_holders | grep '^vm2')"
if (cmd_reclaim vm2 --holder FEN-672 --acquired $((acq - 1)) --reason x 2>/dev/null); then exit 90; fi
if (cmd_reclaim vm2 --holder FEN-999 --acquired "$acq" --reason x 2>/dev/null); then exit 91; fi
test -d "$STATE_DIR/vm2.lock"
cmd_reclaim vm2 --holder "$holder" --acquired "$acq" --reason 'its thread has no running session (last run stopped)'
test ! -d "$STATE_DIR/vm2.lock"
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if log := readLog(t, home); !strings.Contains(log, "reclaimed vm2 from FEN-672: its thread has no running session (last run stopped); held 30m") {
		t.Fatalf("reclaim.log = %q", log)
	}
}

// While perf-guard waits with --priority, an agent cannot take a slot that
// frees up; the jarvis host slot is not blocked.
func TestPriorityWaiterBlocksAgents(t *testing.T) {
	home := slotEnv(t)
	hold(t, home, "vm1", "FEN-686", time.Hour, time.Minute, false)
	out, err := slotScript(t, home, `
sleep 60 & waiter=$!
mkdir -p "$PRIORITY_DIR"
printf 'PRIO_PID=%s\nPRIO_HOLDER=perf-input-1\nPRIO_SLOTS="vm1 vm2"\nPRIO_SINCE=now\n' "$waiter" > "$PRIORITY_DIR/$waiter.env"
if (cmd_acquire --holder FEN-700 --slot vm --timeout 0 2> "$QA_DIR/agent.err"); then exit 90; fi
grep -q 'a priority request (nightly perf-guard) is waiting' "$QA_DIR/agent.err"
test ! -d "$STATE_DIR/vm2.lock"
cmd_acquire --holder FEN-701 --slot any --timeout 0 | grep -qx 'SLOT=jarvis'
kill "$waiter"
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// perf-guard gets the next VM that frees up and stops blocking others once it
// has one. The 1 h timeout stays its fallback.
func TestPriorityWaiterGetsNextFreeSlot(t *testing.T) {
	home := slotEnv(t)
	hold(t, home, "vm1", "FEN-686", time.Hour, time.Minute, false)
	hold(t, home, "vm2", "FEN-678", time.Hour, time.Minute, false)
	out, err := slotScript(t, home, `
(cmd_acquire --holder perf-input-1 --slot vm --priority --timeout 30 > "$QA_DIR/prio.out" 2>&1) &
prio=$!
for _ in $(seq 1 50); do ls "$PRIORITY_DIR"/*.env >/dev/null 2>&1 && break; sleep 0.1; done
cmd_status > "$QA_DIR/status.out" 2>/dev/null || true  # df has no /System/Volumes/Data on Linux
grep -q 'priority: perf-input-1 waiting for vm1 vm2' "$QA_DIR/status.out"
cmd_release vm2 --holder FEN-678
if (cmd_acquire --holder FEN-700 --slot vm --timeout 0 2>/dev/null); then exit 90; fi
wait "$prio" || { cat "$QA_DIR/prio.out"; exit 77; }
grep -qx 'SLOT=vm2' "$QA_DIR/prio.out"
grep -qx 'HOLDER=perf-input-1' "$STATE_DIR/vm2.lock/meta.env"
test -z "$(ls "$PRIORITY_DIR")"
cmd_release vm2 --holder perf-input-1
cmd_acquire --holder FEN-700 --slot vm --timeout 0 | grep -qx 'SLOT=vm2'
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// A priority acquire that times out unregisters, so agents are unblocked.
func TestPriorityTimeoutUnregisters(t *testing.T) {
	home := slotEnv(t)
	hold(t, home, "vm1", "FEN-686", time.Hour, time.Minute, false)
	hold(t, home, "vm2", "FEN-678", time.Hour, time.Minute, false)
	out, err := slotScript(t, home, `
if (cmd_acquire --holder perf-input-1 --slot vm --priority --timeout 0 >/dev/null 2>&1); then exit 90; fi
test -z "$(ls "$PRIORITY_DIR")"
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// A priority waiter that died without cleaning up (kill -9) blocks nobody.
func TestDeadPriorityWaiterDoesNotBlock(t *testing.T) {
	home := slotEnv(t)
	out, err := slotScript(t, home, `
mkdir -p "$PRIORITY_DIR"
sleep 0 & dead=$!; wait "$dead"
printf 'PRIO_PID=%s\nPRIO_HOLDER=perf\nPRIO_SLOTS="vm1 vm2"\n' "$dead" > "$PRIORITY_DIR/$dead.env"
cmd_acquire --holder FEN-700 --slot vm --timeout 0 | grep -qx 'SLOT=vm1'
test ! -e "$PRIORITY_DIR/$dead.env"
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

// A lease still booting (no meta.env yet) is neither stale nor reclaimed; a
// lease whose VM process exited is.
func TestStatusBootingAndDeadVM(t *testing.T) {
	home := slotEnv(t)
	out, err := slotScript(t, home, `
mkdir "$STATE_DIR/vm1.lock"
sleep 0 & dead=$!; wait "$dead"
mkdir "$STATE_DIR/vm2.lock"
printf 'SLOT=vm2\nHOLDER=FEN-9\nACQUIRED_EPOCH=%s\nTART_PID=%s\n' "$(date +%s)" "$dead" > "$STATE_DIR/vm2.lock/meta.env"
cmd_status > "$QA_DIR/status.out" 2>/dev/null || true
grep -Eq '^vm1 +booting .*acquire in progress' "$QA_DIR/status.out"
grep -Eq '^vm2 +stale +FEN-9 .*reclaimable: its VM process [0-9]+ exited' "$QA_DIR/status.out"
cmd_reclaim_stale 2>/dev/null
test -d "$STATE_DIR/vm1.lock" && test ! -d "$STATE_DIR/vm2.lock"
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if log := readLog(t, home); !strings.Contains(log, "reclaimed vm2 from FEN-9: its VM process") {
		t.Fatalf("reclaim.log = %q", log)
	}
}

// vm-input.sh needs the VNC password, which acquire leaves out of its output
// (FEN-686) and info provides.
func TestInfoProvidesVNCPasswordForPerfGuard(t *testing.T) {
	home := slotEnv(t)
	out, err := slotScript(t, home, `
cmd_acquire --holder perf-input-1 --slot vm1 --timeout 0 > "$QA_DIR/acquire.out"
if grep -q '^VNC_PASS=' "$QA_DIR/acquire.out"; then exit 90; fi
cmd_info vm1 | grep -qx 'VNC_PASS=private-test-password'
cmd_release vm1 --holder perf-input-1
`)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	raw, err := os.ReadFile("../../perf-guard/vm-input.sh")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"$slot_tool" info "$slot" >"$work/slot.env"`) {
		t.Fatal("vm-input.sh must read VNC_PASS from fennec-test-slot info")
	}
}
