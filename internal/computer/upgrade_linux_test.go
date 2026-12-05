package computer

import (
	"context"
	"encoding/json"
	"fennec/internal/board"
	"fennec/internal/terminalstream"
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
