package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/account"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/terminalstream"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const bridgeTestToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestReadUpgradeRewritesAuthorizedPath(t *testing.T) {
	request := "GET /fennec/" + bridgeTestToken + "?x=1 HTTP/1.1\r\nHost: 127.0.0.1:47631\r\nUpgrade: websocket\r\n\r\nrest"
	head, err := readUpgrade(bufio.NewReader(strings.NewReader(request)), bridgeTestToken)
	if err != nil {
		t.Fatal(err)
	}
	if string(head) != "GET /rpc HTTP/1.1\r\nHost: 127.0.0.1:47631\r\nUpgrade: websocket\r\n\r\n" {
		t.Fatalf("%q", head)
	}
}

func TestReadUpgradeRejectsWrongToken(t *testing.T) {
	for _, line := range []string{
		"GET /fennec/" + strings.Repeat("f", 64) + " HTTP/1.1\r\n\r\n",
		"GET /rpc HTTP/1.1\r\n\r\n",
		"POST /fennec/" + bridgeTestToken + " HTTP/1.1\r\n\r\n",
	} {
		if _, err := readUpgrade(bufio.NewReader(strings.NewReader(line)), bridgeTestToken); !errors.Is(err, errForbidden) {
			t.Fatal(line, err)
		}
	}
}

func TestChatGPTBridgeTogglesLaunchdEnvironment(t *testing.T) {
	home := t.TempDir()
	var calls []string
	bridge := newChatGPTBridge(home, &daemonServices{})
	bridge.launchctl = func(_ context.Context, arguments ...string) error {
		calls = append(calls, strings.Join(arguments, " "))
		return nil
	}
	if err := bridge.bind("user-a", "rt-1"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go bridge.run(ctx)
	set := bridge.handlers()["chatgpt.set"]
	var result any
	var err error
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if result, err = set(ctx, json.RawMessage(`{"enabled":true}`)); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	state := result.(map[string]any)
	url, _ := state["url"].(string)
	if state["listening"] != true || !strings.HasPrefix(url, "ws://127.0.0.1:") || len(calls) != 1 || calls[0] != "setenv "+chatgptEnvironment+" "+url {
		t.Fatal(state, calls)
	}
	info, err := os.Stat(chatgptStatePath(home, "user-a"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if _, err = set(ctx, json.RawMessage(`{"enabled":false}`)); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[1] != "unsetenv "+chatgptEnvironment {
		t.Fatal(calls)
	}
}

func TestChatGPTBridgeRelaysWebSocketThroughResidentChannel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	serverInput, clientInput := io.Pipe()
	serverOutput, clientOutput := io.Pipe()
	defer clientInput.Close()
	defer serverOutput.Close()
	go terminalstream.ServeWithSockets(ctx, serverInput, clientOutput, nil, nil, nil, nil, func(ctx context.Context, target string) (net.Conn, error) {
		local, remote := net.Pipe()
		go func() {
			defer remote.Close()
			reader := bufio.NewReader(remote)
			line, _ := reader.ReadString('\n')
			if line != "GET /rpc HTTP/1.1\r\n" {
				return
			}
			for {
				header, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if header == "\r\n" {
					break
				}
			}
			io.WriteString(remote, "HTTP/1.1 101 Switching Protocols\r\n\r\n")
			io.Copy(remote, reader)
		}()
		return local, nil
	})
	transport, err := startTestTransport(ctx, clientInput, serverOutput)
	if err != nil {
		t.Fatal(err)
	}
	services := &daemonServices{channel: &terminalChannel{ctx: ctx, transport: transport}}
	bridge := newChatGPTBridge(t.TempDir(), services)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	bridge.pref.Token = bridgeTestToken
	go bridge.accept(ctx, listener)
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET /fennec/"+bridgeTestToken+" HTTP/1.1\r\nHost: x\r\n\r\nping")
	reader := bufio.NewReader(conn)
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if status, err := reader.ReadString('\n'); err != nil || status != "HTTP/1.1 101 Switching Protocols\r\n" {
		t.Fatal(status, err)
	}
	reader.ReadString('\n')
	echo := make([]byte, 4)
	if _, err := io.ReadFull(reader, echo); err != nil || string(echo) != "ping" {
		t.Fatal(string(echo), err)
	}
}

func startTestTransport(ctx context.Context, input io.WriteCloser, output io.ReadCloser) (*terminalstream.Transport, error) {
	transport := terminalstream.StartPipes(input, output)
	return transport, transport.Ready(ctx)
}

func TestCodexDesktopTakeoverRestartsChatGPTWithSelectedLocation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home := t.TempDir()
	services := newDaemonServices(home, account.New(ctx, serviceCredentials{}, ""))
	bridge := newChatGPTBridge(home, services)
	services.chatgpt = bridge
	bridge.launchctl = func(context.Context, ...string) error { return nil }
	restarts := make(chan string, 2)
	bridge.restartApplication = func(_ context.Context, url string) (bool, error) { restarts <- url; return true, nil }
	if err := bridge.bind("user-a", "rt-1"); err != nil {
		t.Fatal(err)
	}
	go bridge.run(ctx)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, enabled := bridge.location(); !enabled && func() bool { bridge.mu.Lock(); defer bridge.mu.Unlock(); return bridge.ctx != nil }() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("bridge did not start")
		}
	}
	if _, handled, _ := services.setCodexDesktop(json.RawMessage(`{"agent":"codex","enabled":true}`)); handled {
		t.Fatal("CLI agent routed to Codex Desktop")
	}
	state, handled, err := services.setCodexDesktop(json.RawMessage(`{"agent":"codex-desktop","enabled":true}`))
	if !handled || err != nil {
		t.Fatal(handled, err)
	}
	selected, _ := state.(map[string]any)["selected"].([]string)
	if len(selected) != 1 || selected[0] != "codex-desktop" {
		t.Fatal(state)
	}
	if url := <-restarts; !strings.HasPrefix(url, "ws://127.0.0.1:") {
		t.Fatal(url)
	}
	if _, _, err := services.setCodexDesktop(json.RawMessage(`{"agent":"codex-desktop","enabled":false}`)); err != nil {
		t.Fatal(err)
	}
	if url := <-restarts; url != "" {
		t.Fatal("local switch kept the bridge URL", url)
	}
}

func TestChatGPTBridgeDropsConnectionsFromTheOtherAgentMode(t *testing.T) {
	bridge := newChatGPTBridge(t.TempDir(), &daemonServices{})
	gatewayLocal, gatewayRemote := net.Pipe()
	nativeLocal, nativeRemote := net.Pipe()
	defer gatewayRemote.Close()
	defer nativeRemote.Close()
	bridge.track(gatewayLocal, "gateway")
	bridge.track(nativeLocal, "native")
	if closed := bridge.reconcileMode(true); closed != 1 {
		t.Fatal("closed", closed)
	}
	if _, err := nativeLocal.Write([]byte("x")); err == nil {
		t.Fatal("native connection survived a switch to Magpie")
	}
	go gatewayRemote.Read(make([]byte, 1))
	if _, err := gatewayLocal.Write([]byte("x")); err != nil {
		t.Fatal("gateway connection was closed", err)
	}
	if closed := bridge.reconcileMode(true); closed != 0 {
		t.Fatal("reconcile is not idempotent", closed)
	}
}

func waitBridgeRunning(t *testing.T, bridge *chatgptBridge) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		bridge.mu.Lock()
		ready := bridge.ctx != nil
		bridge.mu.Unlock()
		if ready {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("bridge did not start")
		}
	}
}

func TestChatGPTBridgeScopedPerAccountAndRuntime(t *testing.T) {
	home := t.TempDir()
	// Legacy global chatgpt.json must not carry into any account or runtime.
	legacyPath := filepath.Join(home, ".config/fennec/chatgpt.json")
	legacy := chatgptPreference{Enabled: true, Port: chatgptDefaultPort, Token: bridgeTestToken}
	if err := writePrivateJSON(legacyPath, legacy); err != nil {
		t.Fatal(err)
	}

	var unsetCount int
	bridge := newChatGPTBridge(home, &daemonServices{})
	bridge.launchctl = func(_ context.Context, args ...string) error {
		if len(args) >= 2 && args[0] == "unsetenv" && args[1] == chatgptEnvironment {
			unsetCount++
		}
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go bridge.run(ctx)
	waitBridgeRunning(t, bridge)

	if unsetCount != 1 {
		t.Fatalf("legacy cleanup unsetenv calls = %d, want 1", unsetCount)
	}
	if _, err := os.Stat(legacyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("legacy file still present after cleanup: err=%v", err)
	}
	if enabled, listening := bridge.location(); enabled || listening {
		t.Fatalf("unbound bridge location = (%v, %v), want (false, false)", enabled, listening)
	}
	_, err := bridge.handlers()["chatgpt.set"](ctx, json.RawMessage(`{"enabled":true}`))
	var fault *control.Fault
	if !errors.As(err, &fault) || fault.Code != "not_ready" {
		t.Fatalf("unbound chatgpt.set err = %v, want not_ready fault", err)
	}

	if err := bridge.bind("user-a", "rt-1"); err != nil {
		t.Fatal(err)
	}
	if unsetCount != 1 {
		t.Fatalf("unsetenv calls after bind = %d, want 1", unsetCount)
	}
	if enabled, listening := bridge.location(); enabled || listening {
		t.Fatalf("new account location = (%v, %v), want (false, false)", enabled, listening)
	}
	if _, err := bridge.handlers()["chatgpt.set"](ctx, json.RawMessage(`{"enabled":true}`)); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("user-a"))
	wantPath := filepath.Join(home, ".config/fennec/users", hex.EncodeToString(sum[:]), "chatgpt.json")
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("per-user state missing: %v", err)
	}
	var saved struct {
		RuntimeID string `json:"runtime_id"`
		Enabled   bool   `json:"enabled"`
	}
	if err := json.Unmarshal(data, &saved); err != nil || saved.RuntimeID != "rt-1" || !saved.Enabled {
		t.Fatalf("saved state = (runtime=%q, enabled=%v, err=%v), want (rt-1, true)", saved.RuntimeID, saved.Enabled, err)
	}
	cancel()
	waitStoppedListening(t, bridge)

	// Daemon restart on the same account and runtime restores enabled state.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	restarted := newChatGPTBridge(home, &daemonServices{})
	restarted.launchctl = bridge.launchctl
	go restarted.run(ctx2)
	waitBridgeRunning(t, restarted)
	if err := restarted.bind("user-a", "rt-1"); err != nil {
		t.Fatal(err)
	}
	if unsetCount != 1 {
		t.Fatalf("unsetenv calls after restart = %d, want 1", unsetCount)
	}
	if enabled, listening := restarted.location(); !enabled || !listening {
		t.Fatalf("restarted same-runtime location = (%v, %v), want (true, true)", enabled, listening)
	}

	// Switching to a replacement runtime disables the old bridge and starts disabled.
	if err := restarted.bind("user-a", "rt-2"); err != nil {
		t.Fatal(err)
	}
	if enabled, listening := restarted.location(); enabled || listening {
		t.Fatalf("new runtime location = (%v, %v), want (false, false)", enabled, listening)
	}
	if unsetCount != 2 {
		t.Fatalf("unsetenv calls after runtime switch = %d, want 2", unsetCount)
	}

	t.Run("no legacy file", func(t *testing.T) {
		freshHome := t.TempDir()
		var freshUnsets int
		freshBridge := newChatGPTBridge(freshHome, &daemonServices{})
		freshBridge.launchctl = func(_ context.Context, args ...string) error {
			if len(args) >= 2 && args[0] == "unsetenv" && args[1] == chatgptEnvironment {
				freshUnsets++
			}
			return nil
		}
		freshCtx, freshCancel := context.WithCancel(context.Background())
		defer freshCancel()
		go freshBridge.run(freshCtx)
		waitBridgeRunning(t, freshBridge)
		if err := freshBridge.bind("user-a", "rt-1"); err != nil {
			t.Fatal(err)
		}
		if freshUnsets != 0 {
			t.Fatalf("unsetenv calls without legacy file = %d, want 0", freshUnsets)
		}
	})
}

func TestChatGPTBridgeDisablesOnLogoutAndAccountSwitch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	home := t.TempDir()
	manager := account.New(ctx, serviceCredentials{}, "")
	if err := manager.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	lifecycle, _, epoch, _ := manager.Session()
	services := newDaemonServices(home, manager)
	t.Cleanup(services.close)
	bridge := newChatGPTBridge(home, services)
	services.chatgpt = bridge
	var unsets int
	var failUnset bool
	bridge.launchctl = func(_ context.Context, args ...string) error {
		if len(args) >= 2 && args[0] == "unsetenv" && args[1] == chatgptEnvironment {
			unsets++
			if failUnset {
				return errors.New("launchctl unavailable")
			}
		}
		return nil
	}
	bridge.restartApplication = func(context.Context, string) (bool, error) { return false, nil }
	go bridge.run(ctx)
	waitBridgeRunning(t, bridge)

	// Account A enables Codex Desktop on rt-1.
	services.mu.Lock()
	services.ctx, services.epoch, services.user = lifecycle, epoch, "user-a"
	services.config = brokerConfiguration{RuntimeID: "rt-1"}
	services.mu.Unlock()
	if err := bridge.bind("user-a", "rt-1"); err != nil {
		t.Fatal(err)
	}
	state, handled, err := services.setCodexDesktop(json.RawMessage(`{"agent":"codex-desktop","enabled":true}`))
	if !handled || err != nil {
		t.Fatalf("enable for user-a: handled=%v err=%v", handled, err)
	}
	if selected, _ := state.(map[string]any)["selected"].([]string); !slices.Contains(selected, "codex-desktop") {
		t.Fatalf("user-a selected = %v, want codex-desktop", selected)
	}

	// Account switch to Account B (new runtime rt-2) disables Account A's bridge
	// and starts Account B disabled in both bridge and UI snapshot.
	if err := services.initialize(lifecycle, runtaComputer{token: "fake"}, epoch+1, "user-b"); err != nil {
		t.Fatal(err)
	}
	services.mu.Lock()
	services.epoch = epoch
	services.config.RuntimeID = "rt-2"
	services.mu.Unlock()
	if err := bridge.bind("user-b", "rt-2"); err != nil {
		t.Fatal(err)
	}
	if unsets < 1 {
		t.Fatal("account switch did not call launchctl unsetenv")
	}
	if enabled, listening := bridge.location(); enabled || listening {
		t.Fatalf("user-b location after switch = (%v, %v), want (false, false)", enabled, listening)
	}
	snap := services.snapshot().(map[string]any)
	if selected, _ := snap["selected"].([]string); slices.Contains(selected, "codex-desktop") {
		t.Fatalf("user-b selected carried over codex-desktop: %v", selected)
	}
	got, err := bridge.handlers()["chatgpt.get"](ctx, nil)
	if err != nil || got.(map[string]any)["enabled"] != false {
		t.Fatalf("user-b chatgpt.get enabled = %v err = %v, want false", got.(map[string]any)["enabled"], err)
	}

	// Account B enables Codex Desktop, then logs out (even if launchctl unsetenv fails).
	if _, handled, err := services.setCodexDesktop(json.RawMessage(`{"agent":"codex-desktop","enabled":true}`)); !handled || err != nil {
		t.Fatalf("enable for user-b: handled=%v err=%v", handled, err)
	}
	if enabled, listening := bridge.location(); !enabled || !listening {
		t.Fatalf("user-b enabled location = (%v, %v), want (true, true)", enabled, listening)
	}
	unsetsBeforeLogout := unsets
	failUnset = true
	controller := &controlplane.Controller{Account: manager, Additional: map[string]control.Handler{}}
	if _, err := services.handlers(controller)["account.logout"](ctx, nil); err != nil {
		t.Fatalf("account.logout failed: %v", err)
	}
	if unsets != unsetsBeforeLogout+1 {
		t.Fatalf("logout unsetenv calls = %d, want 1", unsets-unsetsBeforeLogout)
	}
	if enabled, listening := bridge.location(); enabled || listening {
		t.Fatalf("location after logout = (%v, %v), want (false, false)", enabled, listening)
	}
	data, err := os.ReadFile(chatgptStatePath(home, "user-b"))
	if err != nil {
		t.Fatalf("read user-b state after logout: %v", err)
	}
	var afterLogout struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.Unmarshal(data, &afterLogout); err != nil || afterLogout.Enabled {
		t.Fatalf("user-b saved enabled after logout = %v (err=%v), want false", afterLogout.Enabled, err)
	}
}
