package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func fixture(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../scripts/fennec-build-cache-sweep.sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FENNEC_DEV_STATE_DIR", root)
	t.Setenv("FENNEC_DEV_LOCK_DIR", root)
	t.Setenv("FENNEC_DEV_BUILD_DIR", filepath.Join(root, "build"))
	t.Setenv("FENNEC_DEV_SLOTS", "3")
	return root, script
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0700); err != nil {
		t.Fatal(err)
	}
}

func tryLock(t *testing.T, path string) (*os.File, bool) {
	t.Helper()
	handle, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { handle.Close() })
	err = syscall.Flock(int(handle.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil && err != syscall.EWOULDBLOCK {
		t.Fatal(err)
	}
	return handle, err == nil
}

func TestDeadlineReleasesOnlyHeldSlotAndKillsDescendants(t *testing.T) {
	root, script := fixture(t)
	if err := os.MkdirAll(filepath.Join(root, "build/desktop/target/debug/deps"), 0700); err != nil {
		t.Fatal(err)
	}
	ready := filepath.Join(root, "ready")
	writeFile(t, filepath.Join(root, "find"), "#!/bin/sh\ntrap '' TERM\necho ready > '"+ready+"'\nsleep 30 &\nwait\n")
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	unrelated := exec.Command("sleep", "30")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { unrelated.Process.Kill(); unrelated.Wait() }()
	done := make(chan int, 1)
	started := time.Now()
	go func() { done <- run(context.Background(), 2*time.Second, []string{"sh", script, "--worker"}) }()
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Since(started) > time.Second {
			t.Fatal("worker did not reach the blocking find")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, available := tryLock(t, filepath.Join(root, "build.lock")); available {
		t.Fatal("active cleanup did not exclude a build")
	}
	for _, name := range []string{"build-2.lock", "build-3.lock"} {
		handle, available := tryLock(t, filepath.Join(root, name))
		if !available {
			t.Fatalf("cleanup occupied unrelated slot %s", name)
		}
		handle.Close()
	}
	if code := <-done; code != 124 || time.Since(started) > 5*time.Second {
		t.Fatalf("deadline code=%d elapsed=%s", code, time.Since(started))
	}
	deadline := time.Now().Add(time.Second)
	for {
		handle, available := tryLock(t, filepath.Join(root, "build.lock"))
		handle.Close()
		if available {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("descendant retained the cleanup lock after timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := unrelated.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatal("unrelated process was stopped:", err)
	}
}

func TestBusySlotIsSkipped(t *testing.T) {
	root, script := fixture(t)
	if _, available := tryLock(t, filepath.Join(root, "build.lock")); !available {
		t.Fatal("fixture lock unavailable")
	}
	output, err := exec.Command("sh", script, "--worker").CombinedOutput()
	if err != nil || !strings.Contains(string(output), "slot=1 skipped: lock busy") || !strings.Contains(string(output), "slot=2 acquired") {
		t.Fatalf("busy slot blocked other slots: %v %s", err, output)
	}
}

func TestSymlinkAncestorAndExternalRootsAreSkipped(t *testing.T) {
	root, script := fixture(t)
	outside := filepath.Join(root, "outside")
	if err := os.Mkdir(outside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "build")); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("sh", script, "--worker").CombinedOutput()
	if err != nil || !strings.Contains(string(output), "slot=1 skipped: external or symlink") {
		t.Fatalf("symlink root was followed: %v %s", err, output)
	}
	t.Setenv("FENNEC_DEV_BUILD_DIR", "/Volumes/JarvisData/do-not-open")
	output, err = exec.Command("sh", script, "--worker").CombinedOutput()
	if err != nil || strings.Contains(string(output), "acquired") {
		t.Fatalf("external volume was accessed: %v %s", err, output)
	}
}

func TestExitAndCancellation(t *testing.T) {
	if code := run(context.Background(), time.Second, []string{"sh", "-c", "exit 7"}); code != 7 {
		t.Fatalf("exit status=%d", code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := run(ctx, time.Minute, []string{"sleep", "30"}); code != 124 {
		t.Fatalf("cancellation status=%d", code)
	}
}

func TestPrunesOldFilesWithoutFollowingLinks(t *testing.T) {
	root, script := fixture(t)
	directory := filepath.Join(root, "build/desktop/target/debug/deps")
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatal(err)
	}
	old := filepath.Join(directory, "old")
	fresh := filepath.Join(directory, "fresh")
	outside := filepath.Join(root, "outside")
	for _, path := range []string{old, fresh, outside} {
		writeFile(t, path, "keep or prune")
	}
	for _, path := range []string{old, outside} {
		past := time.Now().Add(-5 * 24 * time.Hour)
		if err := os.Chtimes(path, past, past); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(directory, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(filepath.Dir(directory), "incremental")); err != nil {
		t.Fatal(err)
	}
	if code := run(context.Background(), 5*time.Second, []string{"sh", script, "--worker"}); code != 0 {
		t.Fatalf("sweep status=%d", code)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old file survived: %v", err)
	}
	for _, path := range []string{fresh, outside, link} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("protected file %s: %v", path, err)
		}
	}
}
