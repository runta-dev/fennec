//go:build unix

package stackdump

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// SIGUSR1 writes the stacks and leaves the process running.
func TestSignalWritesGoroutineDump(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	Install(ctx, dir)
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		files, _ := filepath.Glob(filepath.Join(dir, "goroutines-*.txt"))
		if len(files) == 1 {
			data, err := os.ReadFile(files[0])
			info, _ := os.Stat(files[0])
			if err == nil && strings.Contains(string(data), "TestSignalWritesGoroutineDump") && info.Mode().Perm() == 0o600 {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no goroutine dump was written")
}

// SIGUSR2 records a CPU profile that ends at the next SIGUSR2.
func TestSignalWritesCPUProfile(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	Install(ctx, dir)
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if files, _ := filepath.Glob(filepath.Join(dir, "cpu-*.pprof")); len(files) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no profile was started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		files, _ := filepath.Glob(filepath.Join(dir, "cpu-*.pprof"))
		if info, err := os.Stat(files[0]); err == nil && info.Size() > 0 && info.Mode().Perm() == 0o600 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the profile was not written")
}

// The CPU profile comes with a short execution trace, which a second SIGUSR2
// ends with the profile.
func TestSignalWritesTrace(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	Install(ctx, dir)
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if files, _ := filepath.Glob(filepath.Join(dir, "trace-*.trace")); len(files) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no trace was started")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if err := syscall.Kill(os.Getpid(), syscall.SIGUSR2); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		files, _ := filepath.Glob(filepath.Join(dir, "trace-*.trace"))
		if info, err := os.Stat(files[0]); err == nil && info.Size() > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the trace was not written")
}
