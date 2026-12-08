package computer

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

type Session struct {
	Display    string
	Root       string
	Profile    string
	mu         sync.Mutex
	commands   []*exec.Cmd
	done       []chan struct{}
	vncPID     int
	wmPID      int
	browserPID int
	adopted    bool
	closed     bool
}

type persistedSession struct {
	Display    string `json:"display"`
	Root       string `json:"root"`
	Profile    string `json:"profile"`
	VNCPID     int    `json:"vnc_pid"`
	WMPID      int    `json:"wm_pid,omitempty"`
	BrowserPID int    `json:"browser_pid"`
}

func sessionStatePath(home string) string {
	return filepath.Join(home, ".fen", "computer", "session.json")
}

func saveSessionState(home string, session *Session) error {
	if session == nil {
		return nil
	}
	state := persistedSession{
		Display:    session.Display,
		Root:       session.Root,
		Profile:    session.profileDir(),
		VNCPID:     session.vncPID,
		WMPID:      session.wmPID,
		BrowserPID: session.browserPID,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	path := sessionStatePath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, os.Getpid())
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func loadSessionState(home string) (persistedSession, error) {
	data, err := os.ReadFile(sessionStatePath(home))
	if err != nil {
		return persistedSession{}, err
	}
	var state persistedSession
	if err := json.Unmarshal(data, &state); err != nil {
		return persistedSession{}, err
	}
	return state, nil
}

func removeSessionState(home string) {
	_ = os.Remove(sessionStatePath(home))
}

func hasPersistedProfile(profileDir string) bool {
	if profileDir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(profileDir, "Default"))
	return err == nil && info.IsDir()
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func processMatches(pid int, needle string) bool {
	if !processAlive(pid) {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	return strings.Contains(strings.ToLower(string(data)), strings.ToLower(needle))
}

func cleanupStalePersistedSession(state persistedSession) {
	for _, entry := range []struct {
		pid    int
		needle string
	}{
		{state.BrowserPID, "chrom"},
		{state.WMPID, "openbox"},
		{state.VNCPID, "vnc"},
	} {
		if entry.pid > 0 && processMatches(entry.pid, entry.needle) {
			_ = syscall.Kill(-entry.pid, syscall.SIGTERM)
			time.Sleep(200 * time.Millisecond)
			if processMatches(entry.pid, entry.needle) {
				_ = syscall.Kill(-entry.pid, syscall.SIGKILL)
			}
		}
	}
	if state.Root != "" && state.Root != state.Profile && strings.HasPrefix(filepath.Base(state.Root), "runtime-") {
		_ = os.RemoveAll(state.Root)
	}
	if state.Profile != "" {
		cleanStaleProfileLocks(state.Profile)
	}
}

func adoptSession(ctx context.Context, home string) (*Session, bool, error) {
	state, err := loadSessionState(home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		removeSessionState(home)
		return nil, false, err
	}
	if expected, err := DefaultProfileDir(); err == nil && expected != "" && state.Profile != expected {
		return nil, false, nil
	}
	if !processMatches(state.BrowserPID, "chrom") || !processMatches(state.VNCPID, "vnc") {
		cleanupStalePersistedSession(state)
		removeSessionState(home)
		return nil, true, nil
	}
	session := &Session{
		Display:    state.Display,
		Root:       state.Root,
		Profile:    state.Profile,
		vncPID:     state.VNCPID,
		wmPID:      state.WMPID,
		browserPID: state.BrowserPID,
		adopted:    true,
	}
	vncSock := filepath.Join(state.Root, "vnc.sock")
	probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Second)
	probeErr := probeRFB(probeCtx, vncSock)
	probeCancel()
	if probeErr != nil || !session.cdpAlive(ctx) {
		_ = session.Close()
		cleanStaleProfileLocks(state.Profile)
		removeSessionState(home)
		return nil, true, nil
	}
	disableSendPrimary(ctx, session)
	return session, true, nil
}

// disableSendPrimary applies -SendPrimary=0 (FEN-1199) to an Xtigervnc that
// was started before the flag existed, without restarting it, so a screen a
// person is signing in on stays up. Best effort: an older server keeps
// sending text selections, which only means a selection also copies.
func disableSendPrimary(ctx context.Context, session *Session) {
	if session.Display == "" || session.Root == "" {
		return
	}
	path, err := exec.LookPath("vncconfig")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, path, "-display", session.Display, "-set", "SendPrimary=0")
	command.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "XAUTHORITY=" + filepath.Join(session.Root, "Xauthority")}
	_ = command.Run()
}

// CDPEndpoint describes the loopback DevTools endpoint of the shared browser.
type CDPEndpoint struct {
	Profile      string `json:"profile"`
	HTTPURL      string `json:"http_url"`
	WebSocketURL string `json:"ws_url"`
	Port         int    `json:"port"`
	Running      bool   `json:"running"`
	VNCSock      string `json:"vnc_sock,omitempty"`
	Display      string `json:"display,omitempty"`
}

func ValidateURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.User != nil {
		return errors.New("a valid HTTP or HTTPS URL without credentials is required")
	}
	return nil
}

func browserAccount() (*user.User, int, int, error) {
	account, err := user.Current()
	if err != nil {
		return nil, 0, 0, err
	}
	if os.Geteuid() == 0 {
		account, err = user.Lookup("fennec-browser")
		if err != nil {
			account, err = user.Lookup("runta")
		}
		if err != nil {
			return nil, 0, 0, errors.New("run deploy/computer/setup.sh first")
		}
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return nil, 0, 0, err
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return nil, 0, 0, err
	}
	return account, uid, gid, nil
}

// DefaultProfileDir returns the fixed persistent Chromium user-data-dir.
// FENNEC_COMPUTER_PROFILE overrides it for isolated tests.
func DefaultProfileDir() (string, error) {
	if override := strings.TrimSpace(os.Getenv("FENNEC_COMPUTER_PROFILE")); override != "" {
		return filepath.Clean(override), nil
	}
	account, _, _, err := browserAccount()
	if err != nil {
		return "", err
	}
	return filepath.Join(account.HomeDir, ".fennec-computer", "profile"), nil
}

// cleanStaleProfileLocks removes Chromium Singleton* files left behind after a
// crash or reboot when the recorded process is no longer alive on this host.
func cleanStaleProfileLocks(profileDir string) {
	lockPath := filepath.Join(profileDir, "SingletonLock")
	target, err := os.Readlink(lockPath)
	if err == nil {
		stale := true
		if idx := strings.LastIndex(target, "-"); idx > 0 {
			host := target[:idx]
			pid, parseErr := strconv.Atoi(target[idx+1:])
			localHost, _ := os.Hostname()
			if parseErr == nil && pid > 0 && host == localHost {
				if err := syscall.Kill(pid, 0); err == nil || errors.Is(err, syscall.EPERM) {
					stale = false
				}
			}
		}
		if !stale {
			return
		}
		os.Remove(lockPath)
		os.Remove(filepath.Join(profileDir, "SingletonSocket"))
		os.Remove(filepath.Join(profileDir, "SingletonCookie"))
	} else if !errors.Is(err, os.ErrNotExist) {
		os.Remove(lockPath)
		os.Remove(filepath.Join(profileDir, "SingletonSocket"))
		os.Remove(filepath.Join(profileDir, "SingletonCookie"))
	}
	os.Remove(filepath.Join(profileDir, "DevToolsActivePort"))
}

func Start(ctx context.Context, address string) (_ *Session, resultErr error) {
	if address != "about:blank" {
		if err := ValidateURL(address); err != nil {
			return nil, err
		}
	}
	account, uid, gid, err := browserAccount()
	if err != nil {
		return nil, err
	}
	base := filepath.Join(account.HomeDir, ".fennec-computer")
	if err := os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(base, uid, gid); err != nil {
			return nil, err
		}
	}
	profileDir, err := DefaultProfileDir()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(profileDir, 0700); err != nil {
		return nil, err
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(profileDir, uid, gid); err != nil {
			return nil, err
		}
	}
	cleanStaleProfileLocks(profileDir)
	root, err := os.MkdirTemp(base, "runtime-")
	if err != nil {
		return nil, err
	}
	session := &Session{Root: root, Profile: profileDir}
	defer func() {
		if resultErr != nil {
			session.Close()
			os.RemoveAll(root)
		}
	}()
	if err = os.Chmod(root, 0700); err != nil {
		return nil, err
	}
	if os.Geteuid() == 0 {
		if err = os.Chown(root, uid, gid); err != nil {
			return nil, err
		}
	}
	cookie := make([]byte, 16)
	if _, err = rand.Read(cookie); err != nil {
		return nil, err
	}
	auth := []byte{0xff, 0xff}
	for _, field := range [][]byte{nil, nil, []byte("MIT-MAGIC-COOKIE-1"), cookie} {
		auth = binary.BigEndian.AppendUint16(auth, uint16(len(field)))
		auth = append(auth, field...)
	}
	authPath := filepath.Join(root, "Xauthority")
	if err = os.WriteFile(authPath, auth, 0600); err != nil {
		return nil, err
	}
	if os.Geteuid() == 0 {
		if err = os.Chown(authPath, uid, gid); err != nil {
			return nil, err
		}
	}
	env := []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + account.HomeDir, "USER=" + account.Username, "LANG=C.UTF-8", "XAUTHORITY=" + authPath}
	newCommand := func(name string, args ...string) *exec.Cmd {
		command := exec.Command(name, args...)
		command.Env = env
		command.Dir = root
		command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if os.Geteuid() == 0 {
			command.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
		}
		return command
	}
	if err := syncBrowserCA(account.HomeDir, newCommand); err != nil {
		return nil, err
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	defer writer.Close()
	server := newCommand("Xtigervnc", "-displayfd", "3", "-geometry", "1280x720", "-depth", "24", "-nolisten", "tcp", "-auth", authPath,
		"-rfbport", "-1", "-rfbunixpath", filepath.Join(root, "vnc.sock"), "-rfbunixmode", "0600", "-SecurityTypes", "None", "-UseBlacklist=0", "-AlwaysShared", "-FrameRate", "20", "-desktop", "Browser",
		// FEN-1199: only an explicit copy (CLIPBOARD) reaches the Mac
		// pasteboard; merely selecting text (PRIMARY) must not replace it.
		"-SendPrimary=0")
	server.ExtraFiles = []*os.File{writer}
	if err = session.start(server); err != nil {
		return nil, err
	}
	session.vncPID = server.Process.Pid
	writer.Close()
	ready := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(reader).ReadString('\n'); ready <- strings.TrimSpace(line) }()
	select {
	case display := <-ready:
		if _, err = strconv.Atoi(display); err != nil {
			return nil, errors.New("virtual screen failed to start")
		}
		session.Display = ":" + display
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(10 * time.Second):
		return nil, errors.New("virtual screen startup timed out")
	}
	env = append(env, "DISPLAY="+session.Display)
	if _, lookupErr := exec.LookPath("openbox"); lookupErr == nil {
		wm := newCommand("openbox", "--sm-disable")
		if err = session.start(wm); err != nil {
			return nil, err
		}
		session.wmPID = wm.Process.Pid
	}
	browser := ""
	for _, candidate := range []string{"chromium", "chromium-browser", "google-chrome-stable"} {
		if path, lookupErr := exec.LookPath(candidate); lookupErr == nil {
			browser = path
			break
		}
	}
	if browser == "" {
		return nil, errors.New("run deploy/computer/setup.sh first")
	}
	browserArgs := []string{
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-dev-shm-usage",
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows",
		"--remote-debugging-port=0",
		"--password-store=basic",
		"--user-data-dir=" + profileDir,
		"--window-size=1280,720",
		"--window-position=0,0",
		"--start-maximized",
	}
	if address == "about:blank" && hasPersistedProfile(profileDir) {
		browserArgs = append(browserArgs, "--restore-last-session", "--hide-crash-restore-bubble")
	}
	browserArgs = append(browserArgs, address)
	browserCmd := newCommand(browser, browserArgs...)
	if err = session.start(browserCmd); err != nil {
		return nil, err
	}
	session.browserPID = browserCmd.Process.Pid
	return session, nil
}

func (session *Session) profileDir() string {
	if session.Profile != "" {
		return session.Profile
	}
	return filepath.Join(session.Root, "profile")
}

func (session *Session) cdpPort() (int, bool) {
	data, err := os.ReadFile(filepath.Join(session.profileDir(), "DevToolsActivePort"))
	if err != nil {
		return 0, false
	}
	port, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0]))
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}
	return port, true
}

// WaitCDP waits until Chromium's loopback DevTools endpoint is reachable.
func (session *Session) WaitCDP(ctx context.Context) (CDPEndpoint, error) {
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	for {
		if !session.Running() {
			return CDPEndpoint{}, errors.New("browser exited before DevTools became ready")
		}
		if port, ok := session.cdpPort(); ok {
			httpURL := fmt.Sprintf("http://127.0.0.1:%d", port)
			req, err := http.NewRequestWithContext(ctx, "GET", httpURL+"/json/version", nil)
			if err == nil {
				resp, err := client.Do(req)
				if err == nil {
					var info struct {
						WebSocket string `json:"webSocketDebuggerUrl"`
					}
					decErr := json.NewDecoder(resp.Body).Decode(&info)
					resp.Body.Close()
					if decErr == nil && info.WebSocket != "" {
						return CDPEndpoint{
							Profile:      session.profileDir(),
							HTTPURL:      httpURL,
							WebSocketURL: info.WebSocket,
							Port:         port,
							Running:      true,
							VNCSock:      filepath.Join(session.Root, "vnc.sock"),
							Display:      session.Display,
						}, nil
					}
				}
			}
		}
		if time.Now().After(deadline) {
			return CDPEndpoint{}, errors.New("timed out waiting for browser DevTools")
		}
		select {
		case <-ctx.Done():
			return CDPEndpoint{}, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (session *Session) cdpCall(ctx context.Context, wsURL, method string, params map[string]any) (json.RawMessage, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 3 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	deadline := time.Now().Add(5 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn.SetReadDeadline(deadline)
	conn.SetWriteDeadline(deadline)
	req := map[string]any{"id": 1, "method": method}
	if params != nil {
		req["params"] = params
	}
	if err := conn.WriteJSON(req); err != nil {
		return nil, err
	}
	for {
		var reply struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := conn.ReadJSON(&reply); err != nil {
			return nil, err
		}
		if reply.ID != 1 {
			continue
		}
		if reply.Error != nil {
			return nil, errors.New(reply.Error.Message)
		}
		return reply.Result, nil
	}
}

// OpenTab opens a new tab in the running shared browser via CDP.
func (session *Session) OpenTab(ctx context.Context, address string, activate bool) (string, error) {
	if address != "about:blank" {
		if err := ValidateURL(address); err != nil {
			return "", err
		}
	}
	ep, err := session.WaitCDP(ctx)
	if err != nil {
		return "", err
	}
	result, err := session.cdpCall(ctx, ep.WebSocketURL, "Target.createTarget", map[string]any{
		"url":        address,
		"background": !activate,
	})
	if err != nil {
		return "", err
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(result, &created); err != nil || created.TargetID == "" {
		return "", errors.New("browser did not return a tab ID")
	}
	if activate {
		_, _ = session.cdpCall(ctx, ep.WebSocketURL, "Target.activateTarget", map[string]any{"targetId": created.TargetID})
	}
	return created.TargetID, nil
}

// CloseTab closes a tab without terminating the shared browser process.
func (session *Session) CloseTab(ctx context.Context, targetID string) error {
	if targetID == "" || !session.Running() {
		return nil
	}
	ep, err := session.WaitCDP(ctx)
	if err != nil {
		return err
	}
	pages := session.pages(ctx)
	if len(pages) <= 1 {
		_, _ = session.cdpCall(ctx, ep.WebSocketURL, "Target.createTarget", map[string]any{
			"url":        "about:blank",
			"background": true,
		})
	}
	_, err = session.cdpCall(ctx, ep.WebSocketURL, "Target.closeTarget", map[string]any{"targetId": targetID})
	return err
}

// surplusBlankTabs picks the about:blank pages to close so that at most one
// blank tab stays open. A blank tab listed in keep is never closed and counts
// as the one kept; otherwise the first blank tab is kept. Non-blank tabs are
// never returned, so the browser always keeps at least one page.
func surplusBlankTabs(pages []devtoolsPage, keep map[string]bool) []string {
	kept := false
	for _, page := range pages {
		if page.URL == "about:blank" && keep[page.ID] {
			kept = true
			break
		}
	}
	var surplus []string
	for _, page := range pages {
		if page.URL != "about:blank" || keep[page.ID] {
			continue
		}
		if !kept {
			kept = true
			continue
		}
		surplus = append(surplus, page.ID)
	}
	return surplus
}

// PruneBlankTabs closes extra about:blank tabs in the shared browser, leaving
// at most one (plus any blank tab listed in keep). Chrome restarted with
// --restore-last-session reopens the previous keep-alive blank tab and also
// opens the about:blank launch URL, so blank tabs pile up across relaunches.
func (session *Session) PruneBlankTabs(ctx context.Context, keep map[string]bool) {
	if !session.Running() {
		return
	}
	surplus := surplusBlankTabs(session.pages(ctx), keep)
	if len(surplus) == 0 {
		return
	}
	ep, err := session.WaitCDP(ctx)
	if err != nil {
		return
	}
	for _, id := range surplus {
		_, _ = session.cdpCall(ctx, ep.WebSocketURL, "Target.closeTarget", map[string]any{"targetId": id})
	}
}

func (session *Session) URLs(ctx context.Context) []string {
	return session.URLsForTarget(ctx, "")
}

func (session *Session) URLsForTarget(ctx context.Context, targetID string) []string {
	pages := session.pages(ctx)
	var urls []string
	if targetID != "" {
		for _, page := range pages {
			if page.ID == targetID {
				urls = append(urls, page.URL)
				break
			}
		}
	}
	for _, page := range pages {
		if targetID != "" && page.ID == targetID {
			continue
		}
		if len(urls) > 0 && page.URL == "about:blank" {
			continue
		}
		urls = append(urls, page.URL)
	}
	return urls
}

// devtoolsPage is a browser tab as Chromium's DevTools endpoint lists it.
type devtoolsPage struct {
	ID        string `json:"id"`
	Type      string `json:"type"`
	URL       string `json:"url"`
	WebSocket string `json:"webSocketDebuggerUrl"`
}

func (session *Session) pages(ctx context.Context) []devtoolsPage {
	port, ok := session.cdpPort()
	if !ok {
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d/json/list", port), nil)
	if err != nil {
		return nil
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		return nil
	}
	defer response.Body.Close()
	var pages []devtoolsPage
	if json.NewDecoder(response.Body).Decode(&pages) != nil {
		return nil
	}
	var result []devtoolsPage
	for _, page := range pages {
		if page.Type == "page" {
			result = append(result, page)
		}
	}
	return result
}

func (session *Session) start(command *exec.Cmd) error {
	if err := command.Start(); err != nil {
		return err
	}
	ended := make(chan struct{})
	session.commands = append(session.commands, command)
	session.done = append(session.done, ended)
	go func() { command.Wait(); close(ended) }()
	return nil
}

func (session *Session) Dial(ctx context.Context) (net.Conn, error) {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return nil, net.ErrClosed
	}
	return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(session.Root, "vnc.sock"))
}

func (session *Session) BrowserPID() int {
	if session == nil {
		return 0
	}
	return session.browserPID
}

func (session *Session) cdpAlive(ctx context.Context) bool {
	port, ok := session.cdpPort()
	if !ok {
		return false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/version", port), nil)
	if err != nil {
		return false
	}
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var info struct {
		WebSocket string `json:"webSocketDebuggerUrl"`
	}
	return json.NewDecoder(resp.Body).Decode(&info) == nil && info.WebSocket != ""
}

func (session *Session) Running() bool {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return false
	}
	if session.adopted {
		return processMatches(session.browserPID, "chrom") && processMatches(session.vncPID, "vnc")
	}
	for _, done := range session.done {
		select {
		case <-done:
			return false
		default:
		}
	}
	return true
}

func terminateDetachedPID(pid int, needle string, waitGrace time.Duration) {
	if pid <= 0 || !processMatches(pid, needle) {
		return
	}
	if waitGrace > 0 {
		deadline := time.Now().Add(waitGrace)
		for time.Now().Before(deadline) {
			if !processAlive(pid) {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

func (session *Session) Close() error {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return nil
	}
	session.closed = true
	// Ask Chromium to shut down cleanly via CDP first so NetworkService flushes
	// newly written cookies and storage to the persistent profile on disk.
	cdpClosed := false
	if port, ok := session.cdpPort(); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		client := &http.Client{Timeout: time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
		if req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("http://127.0.0.1:%d/json/version", port), nil); err == nil {
			if resp, err := client.Do(req); err == nil {
				var info struct {
					WebSocket string `json:"webSocketDebuggerUrl"`
				}
				if json.NewDecoder(resp.Body).Decode(&info) == nil && info.WebSocket != "" {
					if _, err := session.cdpCall(ctx, info.WebSocket, "Browser.close", nil); err == nil {
						cdpClosed = true
					}
				}
				resp.Body.Close()
			}
		}
		cancel()
	}
	if session.adopted {
		grace := time.Duration(0)
		if cdpClosed {
			grace = 5 * time.Second
		}
		terminateDetachedPID(session.browserPID, "chrom", grace)
		terminateDetachedPID(session.wmPID, "openbox", 0)
		terminateDetachedPID(session.vncPID, "vnc", 0)
	} else {
		for index := len(session.commands) - 1; index >= 0; index-- {
			command := session.commands[index]
			select {
			case <-session.done[index]:
				continue
			default:
			}
			// After Browser.close, give the browser process time to flush cookies
			// and exit on its own before sending SIGTERM.
			if cdpClosed && index == len(session.commands)-1 {
				select {
				case <-session.done[index]:
					syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
					continue
				case <-time.After(5 * time.Second):
				}
			}
			// Signal the leader process first so Chromium can flush cookies cleanly
			// before we terminate the rest of its process group.
			syscall.Kill(command.Process.Pid, syscall.SIGTERM)
			select {
			case <-session.done[index]:
			case <-time.After(4 * time.Second):
				syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
				select {
				case <-session.done[index]:
				case <-time.After(2 * time.Second):
					syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
					<-session.done[index]
				}
			}
			// Reap any remaining children in the process group.
			syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
	}
	_ = os.Remove(filepath.Join(session.profileDir(), "DevToolsActivePort"))
	if session.Profile != "" && session.Root != "" && session.Root != session.Profile {
		os.RemoveAll(session.Root)
	}
	return nil
}

func (session *Session) String() string { return fmt.Sprintf("browser on %s", session.Display) }
