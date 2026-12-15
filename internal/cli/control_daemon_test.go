package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/control"
	"os"
	"os/exec"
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

func TestDaemonShutdownDoesNotStopLocalCoreOrSessions(t *testing.T) {
	home := t.TempDir()
	ops, pidFile, program := filepath.Join(home, "ops"), filepath.Join(home, "server.pid"), filepath.Join(home, "hc")
	script := `#!/bin/sh
if [ "$1" = server ]; then echo "server $2" >> ` + strconv.Quote(ops) + `; exit 0; fi
sleep 60 </dev/null >/dev/null 2>&1 &
echo $! > ` + strconv.Quote(pidFile) + `
while IFS= read -r line; do
  case "$line" in *terminal.kill*) echo "kill" >> ` + strconv.Quote(ops) + `;; esac
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
  printf '{"jsonrpc":"2.0","id":%s,"result":{"terminals":[{"address":"t1","state":"live","labels":{"fennec.session":"s1"}}]}}\n' "$id"
done
`
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core := &boardLocalCore{lifetime: ctx, program: program, session: "fen-stop"}
	if _, err := core.call(ctx, "terminal.list", map[string]any{}); err != nil {
		t.Fatalf("terminal.list: %v", err)
	}
	rawPID, err := os.ReadFile(pidFile)
	serverPID, convErr := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if err != nil || convErr != nil || serverPID <= 0 {
		t.Fatalf("invalid server pid %q (%v, %v)", string(rawPID), err, convErr)
	}
	t.Cleanup(func() { _ = syscall.Kill(serverPID, syscall.SIGKILL) })
	core.mu.Lock()
	replies := core.replies
	core.mu.Unlock()
	services := newDaemonServices(home, account.New(ctx, serviceCredentials{}, ""))
	services.chatgpt, services.boardCore = newChatGPTBridge(home, services), core
	svcCtx, svcCancel := context.WithCancel(context.Background())
	defer svcCancel()
	services.ctx, services.cancel = svcCtx, svcCancel
	stopRunner := startLocalThreadRunner(ctx, services, core, filepath.Join(home, "fen"), services.verifiedBoard(), nil)
	services.relayLinkStopping()
	services.chatgpt.drain(time.Second)
	services.drainRelay(time.Second)
	cancel()
	services.close()
	stopRunner()
	if svcCtx.Err() == nil {
		t.Fatal("services.close() did not cancel daemon services")
	}
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for open := true; open; {
		select {
		case _, open = <-replies:
		case <-deadline.C:
			t.Fatal("hc connect did not exit on daemon shutdown")
		}
	}
	if err := syscall.Kill(serverPID, 0); err != nil {
		t.Fatalf("local hc server died on daemon shutdown: %v", err)
	}
	if data, err := os.ReadFile(ops); err == nil && len(bytes.TrimSpace(data)) > 0 {
		t.Fatalf("daemon shutdown stopped local core or sessions: %s", string(data))
	}
}

func TestStopStandaloneControlStopsOnlyDaemon(t *testing.T) {
	home := shortTempDir(t, "fen-stop-")
	servePing := func(socket string, pid int) context.CancelFunc {
		sCtx, sCancel := context.WithCancel(context.Background())
		ready, done := make(chan struct{}), make(chan error, 1)
		go func() {
			done <- control.Serve(sCtx, socket, map[string]control.Handler{
				"daemon.ping": func(context.Context, json.RawMessage) (any, error) { return map[string]int{"pid": pid}, nil },
			}, func() { close(ready) })
		}()
		t.Cleanup(func() { sCancel(); <-done })
		select {
		case <-ready:
		case err := <-done:
			t.Fatal(err)
		case <-time.After(3 * time.Second):
			t.Fatal("control socket start timeout")
		}
		return sCancel
	}
	startSleep := func() *exec.Cmd {
		cmd := exec.Command("sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return cmd
	}
	sessionCmd, daemonCmd := startSleep(), startSleep()
	t.Cleanup(func() { _ = sessionCmd.Process.Kill(); _ = sessionCmd.Wait() })
	socket := filepath.Join(home, "control.sock")
	stopServer := servePing(socket, daemonCmd.Process.Pid)
	daemonExited := make(chan struct{})
	go func() { _ = daemonCmd.Wait(); close(daemonExited); stopServer() }()
	t.Cleanup(func() { _ = daemonCmd.Process.Kill(); <-daemonExited })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := stopStandaloneControl(ctx, socket); err != nil {
		t.Fatalf("stopStandaloneControl: %v", err)
	}
	select {
	case <-daemonExited:
	default:
		t.Fatal("daemon process did not exit")
	}
	if err := syscall.Kill(sessionCmd.Process.Pid, 0); err != nil {
		t.Fatalf("local session died during daemon stop: %v", err)
	}
	badSocket := filepath.Join(home, "bad.sock")
	servePing(badSocket, 0)
	if err := stopStandaloneControl(ctx, badSocket); err == nil || !strings.Contains(err.Error(), "daemon PID") {
		t.Fatalf("expected daemon PID error, got %v", err)
	}
	if err := syscall.Kill(sessionCmd.Process.Pid, 0); err != nil {
		t.Fatalf("local session died on invalid PID: %v", err)
	}
}
