package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestServiceReplacementWaitsForRetiringRegistration(t *testing.T) {
	calls := 0
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := waitServiceRemoval(ctx, func() bool { calls++; return calls < 3 }); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatal("accepted stale registration", calls)
	}
}
func TestServiceReplacementStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitServiceRemoval(ctx, func() bool { return true }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDaemonReuseRequiresInstalledLocationAndRegistration(t *testing.T) {
	for _, tt := range []struct {
		name, actual, running string
		registered, want      bool
	}{
		{"same build and path", "build", "/Applications/Fennec.app/Contents/MacOS/fen", true, true},
		{"same build moved app", "build", "/Users/test/Downloads/Fennec.app/Contents/MacOS/fen", true, false},
		{"same path missing registration", "build", "/Applications/Fennec.app/Contents/MacOS/fen", false, false},
		{"new build", "older", "/Applications/Fennec.app/Contents/MacOS/fen", true, false},
		{"legacy daemon without location", "build", "", true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := reusableDaemon("build", tt.actual, "/Applications/Fennec.app/Contents/MacOS/fen", tt.running, tt.registered); got != tt.want {
				t.Fatalf("reusable=%v want %v", got, tt.want)
			}
		})
	}
}
func TestDaemonReuseRecognizesCompatibilitySymlink(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "fen")
	alias := filepath.Join(root, "fennec-daemon")
	if err := os.WriteFile(binary, []byte("fixture"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(binary, alias); err != nil {
		t.Fatal(err)
	}
	if !reusableDaemon("same", "same", binary, alias, true) {
		t.Fatal("compatibility symlink restarted a healthy daemon")
	}
}
func TestMovedApplicationRegistrationUsesNewEscapedPath(t *testing.T) {
	old := daemonPlist("/Volumes/Fennec/Fennec.app/Contents/MacOS/fen", "/tmp/log")
	current := daemonPlist("/Users/test/Applications/Work & AI/Fennec.app/Contents/MacOS/fen", "/tmp/log")
	if bytes.Equal(old, current) || !bytes.Contains(current, []byte("Work &amp; AI")) {
		t.Fatal("move did not update the registration safely")
	}
}

func TestRegistrationFromOlderShimDoesNotRestartSameBuild(t *testing.T) {
	current := daemonPlist("/Applications/Fennec.app/Contents/MacOS/fen", "/fixture/log")
	older := bytes.Replace(current, []byte("<key>ExitTimeOut</key><integer>60</integer>"), nil, 1)
	if bytes.Equal(older, current) || !equivalentRegistration(older, current) || !equivalentRegistration(current, older) {
		t.Fatal("shutdown tuning written by an older shim forces a restart loop")
	}
	moved := daemonPlist("/Users/test/Applications/Fennec.app/Contents/MacOS/fen", "/fixture/log")
	if equivalentRegistration(moved, current) {
		t.Fatal("registration for another program was accepted")
	}
	keepAlive := bytes.Replace(current, []byte("<key>SuccessfulExit</key><false/>"), nil, 1)
	if equivalentRegistration(keepAlive, current) {
		t.Fatal("launch policy change was ignored")
	}
}

func TestDaemonRegistrationDoesNotBypassLoginPreference(t *testing.T) {
	plist := daemonPlist("/Applications/Fennec.app/Contents/MacOS/fen", "/fixture/log")
	if !bytes.Contains(plist, []byte("<key>ExitTimeOut</key><integer>60</integer>")) {
		t.Fatal("daemon exit timeout does not cover the drain")
	}
	if !bytes.Contains(plist, []byte("<key>RunAtLoad</key><false/>")) || !bytes.Contains(plist, []byte("<key>AfterInitialDemand</key><true/>")) {
		t.Fatal("daemon implicitly starts at login")
	}
}

func TestEnsureStandaloneControlNeverAutostartsTestBinary(t *testing.T) {
	home := shortTempDir(t, "fen-no-test-exec-")
	socket := filepath.Join(home, ".config/fennec/ipc/control.sock")
	marker := filepath.Join(home, "spawned")
	fakeTestBin := filepath.Join(home, "cli.test")
	script := "#!/bin/sh\necho spawned > " + strconv.Quote(marker) + "\n"
	if err := os.WriteFile(fakeTestBin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	err := ensureStandaloneControl(context.Background(), fakeTestBin, socket, 0, func() (string, error) {
		return "", errors.New("unavailable")
	})
	if err == nil {
		t.Fatal("expected error when binary is a Go test binary")
	}
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("ensureStandaloneControl executed test binary: stat err=%v", statErr)
	}
}

func TestEnsureStandaloneControlStopsUnreadyChildOnTimeout(t *testing.T) {
	home := shortTempDir(t, "fen-timeout-kill-")
	socket := filepath.Join(home, ".config/fennec/ipc/control.sock")
	pidFile := filepath.Join(home, "child.pid")
	fakeBin := filepath.Join(home, "fen")
	script := "#!/bin/sh\necho $$ > " + strconv.Quote(pidFile) + "\nexec sleep 30\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := ensureStandaloneControl(ctx, fakeBin, socket, 0, func() (string, error) {
		return "", errors.New("unavailable")
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline exceeded, got %v", err)
	}
	raw, readErr := os.ReadFile(pidFile)
	if readErr != nil {
		t.Fatalf("child did not start before timeout: %v", readErr)
	}
	pid, convErr := strconv.Atoi(strings.TrimSpace(string(raw)))
	if convErr != nil || pid <= 0 {
		t.Fatalf("invalid child pid %q: %v", string(raw), convErr)
	}
	if killErr := syscall.Kill(pid, 0); !errors.Is(killErr, syscall.ESRCH) {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		t.Fatalf("child process %d survived timeout (kill 0 err=%v)", pid, killErr)
	}
}
