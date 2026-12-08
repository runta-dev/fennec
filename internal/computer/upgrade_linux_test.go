package computer

import (
	"context"
	"encoding/json"
	"fennec/internal/board"
	"fennec/internal/terminalstream"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFakeTerminalBinary(t *testing.T, dir, name, version string) (string, string) {
	t.Helper()
	path := filepath.Join(dir, name)
	content := "#!/bin/sh\nprintf '{\"version\":\"" + version + "\"}\\n'\n"
	if err := os.WriteFile(path, []byte(content), 0700); err != nil {
		t.Fatal(err)
	}
	sha, err := fileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	return path, sha
}

func swapSymlink(t *testing.T, linkPath, target string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(linkPath), 0700); err != nil {
		t.Fatal(err)
	}
	tmp := linkPath + ".tmp"
	_ = os.Remove(tmp)
	if err := os.Symlink(target, tmp); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, linkPath); err != nil {
		t.Fatal(err)
	}
}

func TestWatchUpgradeRestartsImmediatelyWhenIdle(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, "bins")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	v1Path, v1SHA := writeFakeTerminalBinary(t, binDir, "v1", "0.5.10-dev")
	v2Path, v2SHA := writeFakeTerminalBinary(t, binDir, "v2", "0.5.11-dev")
	linkPath := installedTerminalLink(home)
	swapSymlink(t, linkPath, v1Path)

	upgraded := make(chan struct{}, 1)
	service := &Service{
		Home:         home,
		records:      make(map[string]*Record),
		screenEnded:  make(chan struct{}, 1),
		runningBuild: terminalstream.BuildInfo{Version: "0.5.10-dev", SHA256: v1SHA},
		binaryLink:   linkPath,
		onUpgrade: func() {
			select {
			case upgraded <- struct{}{}:
			default:
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go service.watchUpgrade(ctx, 200*time.Millisecond, 50*time.Millisecond)

	select {
	case <-upgraded:
		t.Fatal("upgraded while installed binary matched running binary")
	case <-time.After(120 * time.Millisecond):
	}

	swapSymlink(t, linkPath, v2Path)

	select {
	case <-upgraded:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for idle upgrade")
	}

	service.mu.Lock()
	plan := service.upgrade
	service.mu.Unlock()
	if plan == nil {
		t.Fatal("expected upgrade plan to be recorded")
	}
	if plan.Binary != v2Path {
		t.Fatalf("upgrade binary = %q, want %q", plan.Binary, v2Path)
	}
	if plan.Reason != "binary changed while idle" {
		t.Fatalf("upgrade reason = %q, want idle reason", plan.Reason)
	}
	if plan.From.SHA256 != v1SHA || plan.To.SHA256 != v2SHA {
		t.Fatalf("unexpected sha transition: from=%q to=%q", plan.From.SHA256, plan.To.SHA256)
	}
	if plan.To.Version != "0.5.11-dev" {
		t.Fatalf("upgrade target version = %q, want 0.5.11-dev", plan.To.Version)
	}
}

func TestWatchUpgradeDefersWhileScreenActiveAndRestartsAfterDone(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, "bins")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	v1Path, v1SHA := writeFakeTerminalBinary(t, binDir, "v1", "0.5.10-dev")
	v2Path, v2SHA := writeFakeTerminalBinary(t, binDir, "v2", "0.5.11-dev")
	linkPath := installedTerminalLink(home)
	swapSymlink(t, linkPath, v1Path)

	store := board.Store{Home: home, Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Upgrade test"})
	if err != nil {
		t.Fatal(err)
	}
	screenID := strings.Repeat("a", 32)
	message, err := store.PostComputer(project.ID, "Sign in", screenID)
	if err != nil {
		t.Fatal(err)
	}

	upgraded := make(chan struct{}, 1)
	service := &Service{
		Home: home,
		records: map[string]*Record{
			screenID: {ID: screenID, Project: project.ID, Message: message.ID, State: "active"},
		},
		screenEnded:  make(chan struct{}, 1),
		runningBuild: terminalstream.BuildInfo{Version: "0.5.10-dev", SHA256: v1SHA},
		binaryLink:   linkPath,
		onUpgrade: func() {
			select {
			case upgraded <- struct{}{}:
			default:
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go service.watchUpgrade(ctx, 200*time.Millisecond, 50*time.Millisecond)

	swapSymlink(t, linkPath, v2Path)

	// Must not restart while the screen is still active on the board.
	select {
	case <-upgraded:
		t.Fatal("upgraded while an active screen was in progress")
	case <-time.After(250 * time.Millisecond):
	}

	if err := store.FinishComputer(project.ID, screenID, "done"); err != nil {
		t.Fatal(err)
	}

	select {
	case <-upgraded:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for deferred upgrade after screen ended")
	}

	service.mu.Lock()
	plan := service.upgrade
	service.mu.Unlock()
	if plan == nil {
		t.Fatal("expected deferred upgrade plan")
	}
	if plan.Reason != "binary changed, deferred until active screens ended" {
		t.Fatalf("upgrade reason = %q, want deferred reason", plan.Reason)
	}
	if plan.To.SHA256 != v2SHA {
		t.Fatalf("target sha = %q, want %q", plan.To.SHA256, v2SHA)
	}
}

func TestWatchUpgradeDefersWhileStreamOpen(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, "bins")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	v1Path, v1SHA := writeFakeTerminalBinary(t, binDir, "v1", "0.5.10-dev")
	v2Path, _ := writeFakeTerminalBinary(t, binDir, "v2", "0.5.11-dev")
	linkPath := installedTerminalLink(home)
	swapSymlink(t, linkPath, v1Path)

	upgraded := make(chan struct{}, 1)
	service := &Service{
		Home:          home,
		records:       make(map[string]*Record),
		activeStreams: 1,
		screenEnded:   make(chan struct{}, 1),
		runningBuild:  terminalstream.BuildInfo{Version: "0.5.10-dev", SHA256: v1SHA},
		binaryLink:    linkPath,
		onUpgrade: func() {
			select {
			case upgraded <- struct{}{}:
			default:
			}
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go service.watchUpgrade(ctx, 200*time.Millisecond, 50*time.Millisecond)

	swapSymlink(t, linkPath, v2Path)

	select {
	case <-upgraded:
		t.Fatal("upgraded while a VNC stream was still open")
	case <-time.After(200 * time.Millisecond):
	}

	service.mu.Lock()
	service.activeStreams = 0
	service.mu.Unlock()
	service.notifyScreenEnded()

	select {
	case <-upgraded:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for upgrade after stream closed")
	}
}

func TestVersionAndUpgradeEndpoints(t *testing.T) {
	home := t.TempDir()
	binDir := filepath.Join(home, "bins")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	_, v1SHA := writeFakeTerminalBinary(t, binDir, "v1", "0.5.10-dev")
	v2Path, _ := writeFakeTerminalBinary(t, binDir, "v2", "0.5.11-dev")
	linkPath := installedTerminalLink(home)
	swapSymlink(t, linkPath, v2Path)

	store := board.Store{Home: home, Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Endpoint test"})
	if err != nil {
		t.Fatal(err)
	}
	screenID := strings.Repeat("b", 32)
	message, err := store.PostComputer(project.ID, "Sign in", screenID)
	if err != nil {
		t.Fatal(err)
	}

	upgraded := false
	service := &Service{
		Home: home,
		records: map[string]*Record{
			screenID: {ID: screenID, Project: project.ID, Message: message.ID, State: "active"},
		},
		screenEnded:  make(chan struct{}, 1),
		runningBuild: terminalstream.BuildInfo{Version: "0.5.10-dev", SHA256: v1SHA},
		binaryLink:   linkPath,
		onUpgrade:    func() { upgraded = true },
	}

	// GET /version reports active_screens == 1.
	req := httptest.NewRequest(http.MethodGet, "http://computer.fennec/version", nil)
	rec := httptest.NewRecorder()
	service.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /version status = %d, want 200", rec.Code)
	}
	var info serviceVersionInfo
	if err := json.NewDecoder(rec.Body).Decode(&info); err != nil {
		t.Fatal(err)
	}
	if info.ActiveScreens != 1 || info.SHA256 != v1SHA || info.Version != "0.5.10-dev" {
		t.Fatalf("unexpected version info: %+v", info)
	}

	// POST /upgrade returns 409 Conflict while active screen exists.
	req = httptest.NewRequest(http.MethodPost, "http://computer.fennec/upgrade", nil)
	rec = httptest.NewRecorder()
	service.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST /upgrade while active status = %d, want 409", rec.Code)
	}
	if upgraded {
		t.Fatal("upgrade triggered while screen was active")
	}

	// Finish screen -> POST /upgrade returns 202 Accepted and triggers upgrade.
	if err := store.FinishComputer(project.ID, screenID, "done"); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "http://computer.fennec/upgrade", nil)
	rec = httptest.NewRecorder()
	service.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("POST /upgrade when idle status = %d, want 202", rec.Code)
	}
	if !upgraded {
		t.Fatal("expected upgrade to be triggered when idle")
	}
}

func TestLogUpgradeWritesReasonAndVersions(t *testing.T) {
	home := t.TempDir()
	logUpgrade(home, "binary changed while idle",
		terminalstream.BuildInfo{Version: "0.5.10-dev", SHA256: "111111111111aaaa"},
		terminalstream.BuildInfo{Version: "0.5.11-dev", SHA256: "222222222222bbbb"},
	)
	data, err := os.ReadFile(serviceLogPath(home))
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(data))
	for _, want := range []string{
		"restarting for binary upgrade",
		"reason=binary changed while idle",
		"from=0.5.10-dev@111111111111",
		"to=0.5.11-dev@222222222222",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("log line %q missing %q", line, want)
		}
	}
}

func TestAdoptSessionCleansUpDeadState(t *testing.T) {
	home := t.TempDir()
	profile := filepath.Join(home, "profile")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FENNEC_COMPUTER_PROFILE", profile)
	if err := os.WriteFile(filepath.Join(profile, "DevToolsActivePort"), []byte("12345\n/devtools/browser/stale\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dead := &Session{
		Display:    ":99",
		Root:       filepath.Join(home, "runtime-dead"),
		Profile:    profile,
		vncPID:     999998,
		browserPID: 999999,
	}
	if err := saveSessionState(home, dead); err != nil {
		t.Fatal(err)
	}

	adopted, hadState, err := adoptSession(context.Background(), home)
	if err != nil {
		t.Fatal(err)
	}
	if !hadState {
		t.Fatal("expected hadState=true when stale session.json existed")
	}
	if adopted != nil {
		t.Fatal("expected nil adopted session for dead PIDs")
	}
	if _, err := os.Stat(sessionStatePath(home)); !os.IsNotExist(err) {
		t.Fatalf("expected stale session.json to be removed, err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(profile, "DevToolsActivePort")); !os.IsNotExist(err) {
		t.Fatalf("expected stale DevToolsActivePort to be removed, err=%v", err)
	}
}

func TestWatchSharedAutomaticallyRelaunchesOnUnexpectedExit(t *testing.T) {
	home := t.TempDir()
	profile := filepath.Join(home, "profile")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	firstDone := make(chan struct{})
	first := &Session{
		Display:    ":71",
		Root:       filepath.Join(home, "runtime-1"),
		Profile:    profile,
		done:       []chan struct{}{firstDone},
		browserPID: 1001,
	}
	relaunched := make(chan *Session, 1)
	service := &Service{
		Home:           home,
		shared:         first,
		records:        make(map[string]*Record),
		ctx:            ctx,
		screenEnded:    make(chan struct{}, 1),
		recoveryDelays: []time.Duration{20 * time.Millisecond},
		startSession: func(_ context.Context, initialURL string) (*Session, error) {
			if initialURL != "about:blank" {
				t.Errorf("recovery initialURL = %q, want about:blank", initialURL)
			}
			second := &Session{
				Display:    ":72",
				Root:       filepath.Join(home, "runtime-2"),
				Profile:    profile,
				done:       []chan struct{}{make(chan struct{})},
				browserPID: 1002,
			}
			relaunched <- second
			return second, nil
		},
	}

	go service.watchShared(first)
	close(firstDone)

	select {
	case second := <-relaunched:
		if second.BrowserPID() != 1002 {
			t.Fatalf("relaunched browser pid = %d, want 1002", second.BrowserPID())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for automatic browser relaunch")
	}
	// The recovery goroutine still saves the session state and logs under
	// Home after startSession returns; let it finish before TempDir cleanup.
	deadline := time.Now().Add(3 * time.Second)
	for {
		service.mu.Lock()
		busy := service.relaunching
		service.mu.Unlock()
		if !busy {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("automatic relaunch did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestProbeRFBAcceptsValidNoneHandshake(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "vnc.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		if _, err := conn.Write([]byte("RFB 003.008\n")); err != nil {
			done <- err
			return
		}
		ver := make([]byte, 12)
		if _, err := io.ReadFull(conn, ver); err != nil {
			done <- err
			return
		}
		// Offer 1 security type: None (1).
		if _, err := conn.Write([]byte{1, 1}); err != nil {
			done <- err
			return
		}
		sel := make([]byte, 1)
		if _, err := io.ReadFull(conn, sel); err != nil {
			done <- err
			return
		}
		// SecurityResult: OK (0).
		if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
			done <- err
			return
		}
		// ClientInit (shared=1).
		clientInit := make([]byte, 1)
		if _, err := io.ReadFull(conn, clientInit); err != nil {
			done <- err
			return
		}
		// ServerInit header (24 bytes, nameLen=0).
		_, err = conn.Write(make([]byte, 24))
		done <- err
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := probeRFB(ctx, sock); err != nil {
		t.Fatalf("probeRFB returned unexpected error: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("fake rfb server error: %v", err)
	}
}

func TestProbeRFBRejectsBlacklistedServer(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "vnc.sock")
	listener, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = conn.Write([]byte("RFB 003.003\n\x00\x00\x00\x00\x00\x00\x00\x1aToo many security failures"))
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := probeRFB(ctx, sock); err == nil {
		t.Fatal("expected probeRFB to reject blacklisted Xtigervnc server")
	}
}
