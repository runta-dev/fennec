package builddispatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// Exercise the actual worker preamble against OS locks, including the race
// where placement sampled an idle worker before its installer took the lease.
func TestMacInstallAdmission(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl unavailable")
	}
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	cache := filepath.Join(home, ".cache", "fennec")
	for _, dir := range []string{bin, cache} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "uname"), []byte("#!/bin/sh\necho Darwin\n"), 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(cache, "build-install.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	script := remoteScript("unused", source{}, 1, false, []string{"true"})
	script = script[:strings.Index(script, "base=\"$HOME\"/")] + "echo admitted\n"
	run := func(want int) {
		t.Helper()
		cmd := exec.Command("sh", "-c", script)
		cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				code = exit.ExitCode()
			} else {
				t.Fatal(err)
			}
		}
		if code != want || (want == 0) != strings.Contains(string(out), "admitted") {
			t.Fatalf("code=%d want=%d output=%s", code, want, out)
		}
	}
	run(0)
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	run(0) // Existing builds can coexist.
	pending := filepath.Join(cache, "build-install.pending")
	if err := os.WriteFile(pending, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	run(75) // Pending writer prevents new readers even before exclusive lock.
	if err := os.Remove(pending); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	run(75) // Stale metrics or missing marker cannot bypass the exclusive lease.
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	run(0)
	if err := os.WriteFile(pending, []byte("2147483647"), 0600); err != nil {
		t.Fatal(err)
	}
	run(0) // A dead installer must not strand the worker.
}

// Source only the installer's admission function: no app, daemon or real
// install/build locks are touched by this regression.
func TestInstallerDefersWhileBuildLeaseIsHeld(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl unavailable")
	}
	data, err := os.ReadFile("../../scripts/dev-install-mac.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	start := strings.Index(script, "wait_builds_idle() {")
	end := strings.Index(script, "wait_relay_idle() {")
	if start < 0 || end < start {
		t.Fatal("installer admission function missing")
	}
	home := t.TempDir()
	cache := filepath.Join(home, ".cache", "fennec")
	if err := os.MkdirAll(cache, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(cache, "build-install.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	body := "set -eu\nstate_dir=\"$HOME\"\nstep() { echo \"$*\"; }\n" + script[start:end] + "\nwait_builds_idle\necho install-admitted\n"
	run := func(want int) {
		t.Helper()
		cmd := exec.Command("sh", "-c", body)
		cmd.Env = append(os.Environ(), "HOME="+home, "FENNEC_DEV_BUILD_WAIT_SECONDS=0")
		out, err := cmd.CombinedOutput()
		code := 0
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				code = exit.ExitCode()
			} else {
				t.Fatal(err)
			}
		}
		if code != want || (want == 0) != strings.Contains(string(out), "install-admitted") {
			t.Fatalf("code=%d want=%d output=%s", code, want, out)
		}
	}
	run(75)
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	run(0)
}
