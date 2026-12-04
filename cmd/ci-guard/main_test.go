package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func recordFile(dir string, sid int) string {
	return filepath.Join(dir, "guard-test-"+strconv.Itoa(sid)+".json")
}

func build(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), "ci-guard")
	if output, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, output)
	}
	return binary
}

func running(pid int) bool {
	for _, p := range processes() {
		if p.pid == pid {
			return true
		}
	}
	return false
}

func waitFor(t *testing.T, what string, timeout time.Duration, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func readPIDs(t *testing.T, path string, count int) []int {
	t.Helper()
	var pids []int
	waitFor(t, "step to start its processes", 10*time.Second, func() bool {
		data, _ := os.ReadFile(path)
		pids = nil
		for _, field := range strings.Fields(string(data)) {
			if pid, err := strconv.Atoi(field); err == nil {
				pids = append(pids, pid)
			}
		}
		return len(pids) >= count
	})
	return pids
}

// The step shape that leaked on Jarvis: a process in its own process group
// (cmd/long-verify uses Setpgid), one already reparented away from the step,
// and one that ignores SIGTERM. A process outside the step must survive.
const stepScript = `
set -m
sleep 301 & echo $! >> "$PIDS"
set +m
(sleep 302 & echo $! >> "$PIDS")
sh -c 'trap "" TERM; sleep 303' & echo $! >> "$PIDS"
printf '%s\n' dev-1 >> "$FENNEC_CI_GUARD_SIMULATORS"
wait
`

func fakeXcrun(t *testing.T) (pathEnv, log string) {
	t.Helper()
	bin := t.TempDir()
	log = filepath.Join(bin, "xcrun.log")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\n"
	if err := os.WriteFile(filepath.Join(bin, "xcrun"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + bin + ":" + os.Getenv("PATH"), log
}

func TestCancelStopsEverythingTheStepStarted(t *testing.T) {
	binary := build(t)
	dir := t.TempDir()
	pids := filepath.Join(t.TempDir(), "pids")
	pathEnv, xcrunLog := fakeXcrun(t)
	bystander := exec.Command("sleep", "304")
	if err := bystander.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bystander.Process.Kill(); _ = bystander.Wait() }()

	guard := exec.Command(binary, "--label", "test", "--grace", "1s", "--", "sh", "-c", stepScript)
	guard.Env = append(os.Environ(), "FENNEC_CI_GUARD_DIR="+dir, "PIDS="+pids, pathEnv)
	if err := guard.Start(); err != nil {
		t.Fatal(err)
	}
	owned := readPIDs(t, pids, 3)
	started := time.Now()
	_ = guard.Process.Signal(syscall.SIGINT)
	err := guard.Wait()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 130 {
		t.Fatalf("guard exit = %v, want 130", err)
	}
	// The runner sends SIGTERM 7.5 s after SIGINT and kills at 10 s.
	if elapsed := time.Since(started); elapsed > 7*time.Second {
		t.Fatalf("cleanup took %s", elapsed)
	}
	for _, pid := range owned {
		if running(pid) {
			t.Errorf("step process %d still running", pid)
		}
	}
	if !running(bystander.Process.Pid) {
		t.Fatal("stopped a process the step did not start")
	}
	if log, _ := os.ReadFile(xcrunLog); !strings.Contains(string(log), "simctl shutdown dev-1") {
		t.Fatalf("simulator not shut down: %q", log)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.json")); len(left) != 0 {
		t.Fatalf("records left behind: %v", left)
	}
}

func TestParentExitStopsStep(t *testing.T) {
	binary := build(t)
	dir := t.TempDir()
	pids := filepath.Join(t.TempDir(), "pids")
	pathEnv, _ := fakeXcrun(t)
	// Like the runner killing the step shell without the guard being exec'd.
	shell := exec.Command("sh", "-c", `"$GUARD" --grace 1s -- sh -c "$STEP" & echo $! > "$PIDS.guard"; wait`)
	shell.Env = append(os.Environ(), "GUARD="+binary, "STEP="+stepScript, "FENNEC_CI_GUARD_DIR="+dir, "PIDS="+pids, pathEnv)
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	owned := readPIDs(t, pids, 3)
	_ = shell.Process.Kill()
	_ = shell.Wait()
	waitFor(t, "step processes to stop", 10*time.Second, func() bool {
		for _, pid := range owned {
			if running(pid) {
				return false
			}
		}
		return true
	})
}

func TestReaperCleansUpAfterGuardIsKilled(t *testing.T) {
	binary := build(t)
	dir := t.TempDir()
	pids := filepath.Join(t.TempDir(), "pids")
	pathEnv, xcrunLog := fakeXcrun(t)
	guard := exec.Command(binary, "--grace", "1s", "--", "sh", "-c", stepScript)
	guard.Env = append(os.Environ(), "FENNEC_CI_GUARD_DIR="+dir, "PIDS="+pids, pathEnv)
	if err := guard.Start(); err != nil {
		t.Fatal(err)
	}
	owned := readPIDs(t, pids, 3)
	_ = guard.Process.Kill()
	_ = guard.Wait()
	defer func() {
		if t.Failed() {
			log, _ := os.ReadFile(filepath.Join(dir, "reaper.log"))
			t.Logf("reaper.log:\n%s", log)
		}
	}()
	waitFor(t, "reaper to stop the step", 10*time.Second, func() bool {
		for _, pid := range owned {
			if running(pid) {
				return false
			}
		}
		left, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		return len(left) == 0
	})
	if log, _ := os.ReadFile(xcrunLog); !strings.Contains(string(log), "simctl shutdown dev-1") {
		t.Fatalf("simulator not shut down: %q", log)
	}
}

func TestSweepOnlyCleansSessionsOfDeadGuards(t *testing.T) {
	binary := build(t)
	dir := t.TempDir()
	start := func() *exec.Cmd {
		command := exec.Command("sleep", "305")
		command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		go func() { _ = command.Wait() }()
		t.Cleanup(func() { _ = command.Process.Kill() })
		return command
	}
	write := func(r record) {
		data, _ := json.Marshal(r)
		if err := os.WriteFile(recordFile(dir, r.SID), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Leftover of a guard that was killed: swept.
	orphan := start()
	write(record{SID: orphan.Process.Pid, LeaderStarted: startedAt(orphan.Process.Pid), GuardPID: 999999, GuardStarted: "gone", UID: os.Getuid()})
	// Guard still running (this test process): left alone.
	live := start()
	write(record{SID: live.Process.Pid, LeaderStarted: startedAt(live.Process.Pid), GuardPID: os.Getpid(), GuardStarted: startedAt(os.Getpid()), UID: os.Getuid()})
	// Session ended and its PID now belongs to someone else: left alone.
	reused := start()
	write(record{SID: reused.Process.Pid, LeaderStarted: "Thu Jan  1 00:00:00 1970", GuardPID: 999999, GuardStarted: "gone", UID: os.Getuid()})

	sweep := exec.Command(binary, "sweep")
	sweep.Env = append(os.Environ(), "FENNEC_CI_GUARD_DIR="+dir)
	if output, err := sweep.CombinedOutput(); err != nil {
		t.Fatalf("sweep: %v %s", err, output)
	}
	waitFor(t, "orphaned session to stop", 5*time.Second, func() bool { return !running(orphan.Process.Pid) })
	if !running(live.Process.Pid) || !running(reused.Process.Pid) {
		t.Fatal("sweep stopped a session it does not own")
	}
	if _, err := os.Stat(recordFile(dir, live.Process.Pid)); err != nil {
		t.Fatal("live guard's record removed")
	}
	for _, pid := range []int{orphan.Process.Pid, reused.Process.Pid} {
		if _, err := os.Stat(recordFile(dir, pid)); err == nil {
			t.Fatalf("record %d kept", pid)
		}
	}
}

func TestExitCodeIsPreserved(t *testing.T) {
	binary := build(t)
	guard := exec.Command(binary, "--", "sh", "-c", "exit 9")
	guard.Env = append(os.Environ(), "FENNEC_CI_GUARD_DIR="+t.TempDir())
	err := guard.Run()
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 9 {
		t.Fatalf("exit = %v, want 9", err)
	}
}
