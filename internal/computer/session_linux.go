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
)

type Session struct {
	Display  string
	Root     string
	mu       sync.Mutex
	commands []*exec.Cmd
	done     []chan struct{}
	closed   bool
}

func ValidateURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.User != nil {
		return errors.New("a valid HTTP or HTTPS URL without credentials is required")
	}
	return nil
}

func Start(ctx context.Context, address string) (_ *Session, resultErr error) {
	if err := ValidateURL(address); err != nil {
		return nil, err
	}
	account, err := user.Current()
	if err != nil {
		return nil, err
	}
	if os.Geteuid() == 0 {
		account, err = user.Lookup("fennec-browser")
		if err != nil {
			account, err = user.Lookup("runta")
		}
		if err != nil {
			return nil, errors.New("run deploy/computer/setup.sh first")
		}
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return nil, err
	}
	gid, err := strconv.Atoi(account.Gid)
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
	root, err := os.MkdirTemp(base, "screen-")
	if err != nil {
		return nil, err
	}
	session := &Session{Root: root}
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
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
		"-rfbport", "-1", "-rfbunixpath", filepath.Join(root, "vnc.sock"), "-rfbunixmode", "0600", "-SecurityTypes", "None", "-AlwaysShared", "-FrameRate", "20", "-desktop", "Browser")
	server.ExtraFiles = []*os.File{writer}
	if err = session.start(server); err != nil {
		return nil, err
	}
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
		if err = session.start(newCommand("openbox", "--sm-disable")); err != nil {
			return nil, err
		}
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
	if err = session.start(newCommand(browser, "--no-first-run", "--no-default-browser-check", "--disable-dev-shm-usage", "--remote-debugging-port=0", "--password-store=basic", "--user-data-dir="+filepath.Join(root, "profile"), "--window-size=1280,720", "--window-position=0,0", "--start-maximized", address)); err != nil {
		return nil, err
	}
	return session, nil
}

func (session *Session) URLs(ctx context.Context) []string {
	var urls []string
	for _, page := range session.pages(ctx) {
		urls = append(urls, page.URL)
	}
	return urls
}

// devtoolsPage is a browser tab as Chromium's DevTools endpoint lists it.
type devtoolsPage struct {
	Type      string `json:"type"`
	URL       string `json:"url"`
	WebSocket string `json:"webSocketDebuggerUrl"`
}

func (session *Session) pages(ctx context.Context) []devtoolsPage {
	data, err := os.ReadFile(filepath.Join(session.Root, "profile", "DevToolsActivePort"))
	if err != nil {
		return nil
	}
	port, err := strconv.Atoi(strings.SplitN(string(data), "\n", 2)[0])
	if err != nil || port < 1 || port > 65535 {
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

func (session *Session) Running() bool {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return false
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

func (session *Session) Close() error {
	session.mu.Lock()
	defer session.mu.Unlock()
	if session.closed {
		return nil
	}
	session.closed = true
	for index := len(session.commands) - 1; index >= 0; index-- {
		command := session.commands[index]
		select {
		case <-session.done[index]:
			continue
		default:
		}
		syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
		select {
		case <-session.done[index]:
		case <-time.After(3 * time.Second):
			syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
			<-session.done[index]
		}
	}
	return nil
}

func (session *Session) String() string { return fmt.Sprintf("browser on %s", session.Display) }
