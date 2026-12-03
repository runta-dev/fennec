package discord

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

// cdpSession is a minimal Chrome DevTools Protocol client over WebSocket.
// It uses only gorilla/websocket and stdlib, with no external browser drivers.
type cdpSession struct {
	cmd            *exec.Cmd
	conn           *websocket.Conn
	closeTargetURL string
	// discardURL closes a kept tab (see attachPersistentTab); Close leaves it.
	discardURL string
	nextID     atomic.Int64
	onEvent    func(string, json.RawMessage)
}

func findChrome() (string, error) {
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("discord web: chromium/google-chrome not found on PATH")
}

// launchChrome starts a headless Chrome instance with a persistent user-data-dir
// and connects to its first page target over CDP.
func launchChrome(ctx context.Context, profileDir, startURL string) (*cdpSession, error) {
	chrome, err := findChrome()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(profileDir, 0700); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	args := []string{
		"--headless=new",
		"--no-sandbox",
		"--disable-gpu",
		"--disable-dev-shm-usage",
		"--no-first-run",
		"--no-default-browser-check",
		"--password-store=basic",
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-sync",
		"--disable-blink-features=AutomationControlled",
		"--user-agent=Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
		"--window-size=1280,900",
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--remote-debugging-address=127.0.0.1",
		"--user-data-dir=" + profileDir,
		startURL,
	}
	cmd := exec.CommandContext(ctx, chrome, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("discord web: start chrome: %w", err)
	}

	wsURL, err := waitForCDPTarget(ctx, port)
	if err != nil {
		killProcessGroup(cmd)
		return nil, err
	}
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		killProcessGroup(cmd)
		return nil, fmt.Errorf("discord web: dial cdp: %w", err)
	}
	conn.SetReadLimit(16 << 20)
	s := &cdpSession{cmd: cmd, conn: conn}
	_, _ = s.call(ctx, "Page.enable", nil)
	_, _ = s.call(ctx, "Runtime.enable", nil)
	return s, nil
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
}

func (s *cdpSession) Close() {
	if s.conn != nil {
		_ = s.conn.Close()
	}
	if s.closeTargetURL != "" {
		client := &http.Client{Timeout: 3 * time.Second}
		if resp, err := client.Get(s.closeTargetURL); err == nil {
			_ = resp.Body.Close()
		}
	}
	killProcessGroup(s.cmd)
}

type sharedCDPInfo struct {
	Port  int    `json:"port"`
	WSURL string `json:"ws_url"`
}

func querySharedBrowserCDP(ctx context.Context, home string) (sharedCDPInfo, error) {
	sockPath := filepath.Join(home, ".fen", "computer", "service.sock")
	if info, err := queryCDPUnixSocket(ctx, sockPath); err == nil && info.Port > 0 && info.WSURL != "" {
		return info, nil
	}
	// Fallback: invoke fennec-terminal computer cdp to auto-start computer serve.
	bin := filepath.Join(home, ".local", "fennec", "bin", "fennec-terminal")
	if _, err := os.Stat(bin); err != nil {
		bin = "fennec-terminal"
	}
	out, err := exec.CommandContext(ctx, bin, "computer", "cdp").Output()
	if err != nil {
		return sharedCDPInfo{}, fmt.Errorf("discord web: query shared browser cdp: %w", err)
	}
	var info sharedCDPInfo
	if err := json.Unmarshal(out, &info); err != nil || info.Port <= 0 || info.WSURL == "" {
		return sharedCDPInfo{}, fmt.Errorf("discord web: invalid computer cdp response")
	}
	return info, nil
}

func queryCDPUnixSocket(ctx context.Context, sockPath string) (sharedCDPInfo, error) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://computer.fennec/cdp", nil)
	if err != nil {
		return sharedCDPInfo{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return sharedCDPInfo{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return sharedCDPInfo{}, fmt.Errorf("cdp socket status %d", resp.StatusCode)
	}
	var info sharedCDPInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return sharedCDPInfo{}, err
	}
	return info, nil
}

// attachPersistentTab attaches to the shared-browser tab whose target ID is
// saved at idPath when it still exists on startURL's host, so a Discord Web
// that is already loaded and connected is reused instead of booting the app
// and reconnecting its gateway every run (FEN-779: under heavy load the boot
// is what fails). Otherwise, or with fresh set, it discards the saved tab,
// opens a new background tab and saves its ID. Close detaches and keeps the
// tab; discard closes it. reused reports whether the saved tab was used.
func attachPersistentTab(ctx context.Context, home, idPath, startURL string, fresh bool) (s *cdpSession, reused bool, err error) {
	info, err := querySharedBrowserCDP(ctx, home)
	if err != nil {
		return nil, false, err
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", info.Port)
	saved := ""
	if data, err := os.ReadFile(idPath); err == nil {
		saved = strings.TrimSpace(string(data))
	}
	client := &http.Client{Timeout: 5 * time.Second}
	// Only tabs this monitor created are ever reused or closed: their IDs
	// are written to the ledger the moment they are created, so a tab left
	// by a killed run (or a close that timed out under load) is still known
	// as ours. Any other page, even on the same Discord URL, may be the
	// user's or the send tool's and is never touched (FEN-779).
	ledger := idPath + ".created"
	created := map[string]bool{}
	if data, err := os.ReadFile(ledger); err == nil {
		for _, id := range strings.Fields(string(data)) {
			created[id] = true
		}
	}
	alive := map[string]bool{}
	listed := false
	if resp, err := client.Get(base + "/json/list"); err == nil {
		var targets []struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		}
		if json.NewDecoder(resp.Body).Decode(&targets) == nil {
			listed = true
			for _, t := range targets {
				if t.Type == "page" {
					alive[t.ID] = true
				}
			}
		}
		_ = resp.Body.Close()
	}
	closeTab := func(id string) {
		if resp, err := client.Get(base + "/json/close/" + id); err == nil {
			_ = resp.Body.Close()
		}
	}
	keep := ""
	if !fresh && saved != "" && alive[saved] {
		keep = saved
	}
	var still []string
	for id := range created {
		switch {
		case id == keep:
			still = append(still, id)
		case alive[id]:
			closeTab(id)
		case !listed:
			still = append(still, id) // couldn't check; keep the evidence
		}
	}
	writeLedger := func(ids []string) {
		_ = os.MkdirAll(filepath.Dir(ledger), 0700)
		_ = os.WriteFile(ledger, []byte(strings.Join(ids, "\n")+"\n"), 0600)
	}
	writeLedger(still)
	if keep != "" {
		conn, _, err := websocket.DefaultDialer.DialContext(ctx, fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", info.Port, keep), nil)
		if err == nil {
			conn.SetReadLimit(16 << 20)
			s := &cdpSession{conn: conn, discardURL: base + "/json/close/" + keep}
			_, _ = s.call(ctx, "Page.enable", nil)
			_, _ = s.call(ctx, "Runtime.enable", nil)
			return s, true, nil
		}
		closeTab(keep)
		still = slices.DeleteFunc(still, func(id string) bool { return id == keep })
		writeLedger(still)
	}
	s, err = attachSharedBrowser(ctx, home, startURL)
	if err != nil {
		return nil, false, err
	}
	s.discardURL, s.closeTargetURL = s.closeTargetURL, ""
	id := s.discardURL[strings.LastIndex(s.discardURL, "/")+1:]
	writeLedger(append(still, id))
	_ = os.MkdirAll(filepath.Dir(idPath), 0700)
	_ = os.WriteFile(idPath, []byte(id+"\n"), 0600)
	return s, false, nil
}

// discard closes a tab kept by attachPersistentTab and detaches.
func (s *cdpSession) discard() {
	if s.discardURL != "" {
		client := &http.Client{Timeout: 3 * time.Second}
		if resp, err := client.Get(s.discardURL); err == nil {
			_ = resp.Body.Close()
		}
		s.discardURL = ""
	}
	s.Close()
}

// attachSharedBrowser opens a temporary background tab in the resident FEN-647
// shared persistent Chrome browser over loopback CDP, avoiding SingletonLock
// conflicts and profile duplication.
func attachSharedBrowser(ctx context.Context, home, startURL string) (*cdpSession, error) {
	info, err := querySharedBrowserCDP(ctx, home)
	if err != nil {
		return nil, err
	}
	bconn, _, err := websocket.DefaultDialer.DialContext(ctx, info.WSURL, nil)
	if err != nil {
		return nil, fmt.Errorf("discord web: dial browser cdp: %w", err)
	}
	browserSess := &cdpSession{conn: bconn}
	raw, err := browserSess.call(ctx, "Target.createTarget", map[string]any{
		"url":        startURL,
		"background": true,
	})
	_ = bconn.Close()
	if err != nil {
		return nil, fmt.Errorf("discord web: create background tab: %w", err)
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.TargetID == "" {
		return nil, errors.New("discord web: empty targetId from shared browser")
	}
	closeURL := fmt.Sprintf("http://127.0.0.1:%d/json/close/%s", info.Port, created.TargetID)
	pageWS := fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", info.Port, created.TargetID)
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, pageWS, nil)
	if err != nil {
		client := &http.Client{Timeout: 3 * time.Second}
		if resp, gerr := client.Get(closeURL); gerr == nil {
			_ = resp.Body.Close()
		}
		return nil, fmt.Errorf("discord web: dial page cdp: %w", err)
	}
	conn.SetReadLimit(16 << 20)
	s := &cdpSession{conn: conn, closeTargetURL: closeURL}
	_, _ = s.call(ctx, "Page.enable", nil)
	_, _ = s.call(ctx, "Runtime.enable", nil)
	return s, nil
}

func waitForCDPTarget(ctx context.Context, port int) (string, error) {
	endpoint := fmt.Sprintf("http://127.0.0.1:%d/json/list", port)
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		resp, err := client.Do(req)
		if err == nil {
			var targets []struct {
				Type                 string `json:"type"`
				WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&targets)
			resp.Body.Close()
			for _, t := range targets {
				if t.Type == "page" && t.WebSocketDebuggerURL != "" {
					return t.WebSocketDebuggerURL, nil
				}
			}
		}
		if !sleep(ctx, 250*time.Millisecond) {
			return "", ctx.Err()
		}
	}
	return "", errors.New("discord web: timed out waiting for chrome devtools target")
}

func (s *cdpSession) call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	id := s.nextID.Add(1)
	req := map[string]any{"id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = s.conn.SetWriteDeadline(deadline)
		_ = s.conn.SetReadDeadline(deadline)
	} else {
		_ = s.conn.SetWriteDeadline(time.Now().Add(30 * time.Second))
		_ = s.conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	}
	if err := s.conn.WriteJSON(req); err != nil {
		return nil, err
	}
	for {
		var msg struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := s.conn.ReadJSON(&msg); err != nil {
			return nil, err
		}
		if msg.ID != id {
			if msg.Method != "" && s.onEvent != nil {
				s.onEvent(msg.Method, msg.Params)
			}
			continue
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("cdp %s: %s", method, msg.Error.Message)
		}
		return msg.Result, nil
	}
}

func (s *cdpSession) navigate(ctx context.Context, targetURL string) error {
	_, err := s.call(ctx, "Page.navigate", map[string]any{"url": targetURL})
	return err
}

func (s *cdpSession) evalJSON(ctx context.Context, expr string, out any) error {
	raw, err := s.call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  true,
	})
	if err != nil {
		return err
	}
	var env struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if env.ExceptionDetails != nil {
		return fmt.Errorf("js exception: %s", env.ExceptionDetails.Text)
	}
	if out == nil {
		return nil
	}
	if len(env.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(env.Result.Value, out)
}

func (s *cdpSession) screenshotPNG(ctx context.Context, path string) error {
	raw, err := s.call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
	if err != nil {
		return err
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	png, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return os.WriteFile(path, png, 0600)
}

// lockProfile acquires an exclusive flock on <profileDir>.lock so concurrent
// web-login / web-poll invocations never corrupt the Chrome profile.
func lockProfile(profileDir string) (func(), error) {
	return acquireProfileLock(context.Background(), profileDir, false)
}

func lockProfileContext(ctx context.Context, profileDir string) (func(), error) {
	return acquireProfileLock(ctx, profileDir, true)
}

func acquireProfileLock(ctx context.Context, profileDir string, wait bool) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(profileDir), 0700); err != nil {
		return nil, err
	}
	lockPath := strings.TrimRight(profileDir, "/") + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			f.Close()
			return nil, fmt.Errorf("discord web: waiting for profile: %w", err)
		}
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			f.Close()
			return nil, err
		}
		if !wait {
			f.Close()
			return nil, errors.New("discord web: profile is currently in use by another process")
		}
		if !sleep(ctx, 100*time.Millisecond) {
			f.Close()
			return nil, fmt.Errorf("discord web: waiting for profile: %w", ctx.Err())
		}
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
