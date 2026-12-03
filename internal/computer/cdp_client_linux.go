package computer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// CDPEvent is an asynchronous event pushed by Chromium over DevTools WebSocket.
type CDPEvent struct {
	Method string
	Params json.RawMessage
}

// CDPClient is a persistent, multiplexed Chrome DevTools Protocol client over
// a single WebSocket connection. It avoids dialing a new connection per call
// and delivers asynchronous domain events (Network, Page, Browser) to listeners.
type CDPClient struct {
	conn   *websocket.Conn
	wmu    sync.Mutex
	mu     sync.Mutex
	nextID atomic.Int64
	wait   map[int64]chan cdpReply
	subs   map[string][]chan CDPEvent
	closed chan struct{}
	err    error
}

type cdpReply struct {
	result json.RawMessage
	err    error
}

// DialCDP connects to a Chrome DevTools WebSocket endpoint (browser or page).
func DialCDP(ctx context.Context, wsURL string) (*CDPClient, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, _, err := dialer.DialContext(ctx, wsURL, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(32 << 20)
	c := &CDPClient{
		conn:   conn,
		wait:   make(map[int64]chan cdpReply),
		subs:   make(map[string][]chan CDPEvent),
		closed: make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *CDPClient) readLoop() {
	defer close(c.closed)
	for {
		var raw struct {
			ID     int64           `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := c.conn.ReadJSON(&raw); err != nil {
			c.mu.Lock()
			c.err = err
			for id, ch := range c.wait {
				ch <- cdpReply{err: err}
				delete(c.wait, id)
			}
			c.mu.Unlock()
			return
		}
		if raw.ID != 0 {
			c.mu.Lock()
			ch := c.wait[raw.ID]
			delete(c.wait, raw.ID)
			c.mu.Unlock()
			if ch != nil {
				if raw.Error != nil {
					ch <- cdpReply{err: fmt.Errorf("cdp error %d: %s", raw.Error.Code, raw.Error.Message)}
				} else {
					ch <- cdpReply{result: raw.Result}
				}
			}
			continue
		}
		if raw.Method != "" {
			ev := CDPEvent{Method: raw.Method, Params: raw.Params}
			c.mu.Lock()
			list := append([]chan CDPEvent(nil), c.subs[raw.Method]...)
			list = append(list, c.subs["*"]...)
			c.mu.Unlock()
			for _, ch := range list {
				select {
				case ch <- ev:
				default:
				}
			}
		}
	}
}

// Subscribe registers a buffered channel for a CDP event method (or "*" for all).
// Call the returned unsubscribe function when done.
func (c *CDPClient) Subscribe(method string, bufSize int) (<-chan CDPEvent, func()) {
	if bufSize <= 0 {
		bufSize = 64
	}
	ch := make(chan CDPEvent, bufSize)
	c.mu.Lock()
	c.subs[method] = append(c.subs[method], ch)
	c.mu.Unlock()
	return ch, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		list := c.subs[method]
		for i, item := range list {
			if item == ch {
				c.subs[method] = append(list[:i], list[i+1:]...)
				break
			}
		}
	}
}

// Call invokes a CDP method and waits for its response or ctx cancellation.
func (c *CDPClient) Call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	ch := make(chan cdpReply, 1)
	c.mu.Lock()
	select {
	case <-c.closed:
		err := c.err
		c.mu.Unlock()
		if err == nil {
			err = net.ErrClosed
		}
		return nil, err
	default:
		c.wait[id] = ch
	}
	c.mu.Unlock()

	req := map[string]any{"id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	c.wmu.Lock()
	if d, ok := ctx.Deadline(); ok {
		_ = c.conn.SetWriteDeadline(d)
	} else {
		_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	}
	err := c.conn.WriteJSON(req)
	c.wmu.Unlock()
	if err != nil {
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case reply := <-ch:
		return reply.result, reply.err
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.closed:
		c.mu.Lock()
		cerr := c.err
		c.mu.Unlock()
		if cerr == nil {
			cerr = net.ErrClosed
		}
		return nil, cerr
	}
}

// Close closes the underlying WebSocket connection.
func (c *CDPClient) Close() error {
	return c.conn.Close()
}

// TabInfo describes a single browser page target.
type TabInfo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	URL       string `json:"url"`
	WebSocket string `json:"ws_url,omitempty"`
}

// QueryCDP queries the local computer service for the shared browser's CDP endpoint.
func QueryCDP(ctx context.Context, home string) (CDPEndpoint, error) {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return DialService(ctx, home)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://computer.fennec/cdp", nil)
	if err != nil {
		return CDPEndpoint{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return CDPEndpoint{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return CDPEndpoint{}, fmt.Errorf("computer cdp failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var ep CDPEndpoint
	if err := json.NewDecoder(resp.Body).Decode(&ep); err != nil {
		return CDPEndpoint{}, err
	}
	return ep, nil
}

// ListTabs returns all open page tabs in the shared browser.
func ListTabs(ctx context.Context, ep CDPEndpoint) ([]TabInfo, error) {
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/json/list", ep.Port), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var raw []struct {
		ID        string `json:"id"`
		Type      string `json:"type"`
		Title     string `json:"title"`
		URL       string `json:"url"`
		WebSocket string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, err
	}
	tabs := make([]TabInfo, 0, len(raw))
	for _, item := range raw {
		if item.Type == "page" {
			tabs = append(tabs, TabInfo{
				ID:        item.ID,
				Title:     item.Title,
				URL:       item.URL,
				WebSocket: item.WebSocket,
			})
		}
	}
	return tabs, nil
}

// OpenTabCDP opens a new tab in the shared browser via CDP without stealing
// focus when background is true.
func OpenTabCDP(ctx context.Context, ep CDPEndpoint, address string, background bool) (string, error) {
	if address == "" {
		address = "about:blank"
	} else if address != "about:blank" {
		if err := ValidateURL(address); err != nil {
			return "", err
		}
	}
	bc, err := DialCDP(ctx, ep.WebSocketURL)
	if err != nil {
		return "", err
	}
	defer bc.Close()
	res, err := bc.Call(ctx, "Target.createTarget", map[string]any{
		"url":        address,
		"background": background,
	})
	if err != nil {
		return "", err
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(res, &created); err != nil || created.TargetID == "" {
		return "", errors.New("browser did not return a tab ID")
	}
	if !background {
		_, _ = bc.Call(ctx, "Target.activateTarget", map[string]any{"targetId": created.TargetID})
	}
	return created.TargetID, nil
}

// CloseTabCDP closes a tab by target ID, preserving an about:blank tab if it
// was the last page so the shared resident browser stays alive.
func CloseTabCDP(ctx context.Context, ep CDPEndpoint, targetID string) error {
	if targetID == "" {
		return errors.New("tab id is required")
	}
	tabs, err := ListTabs(ctx, ep)
	if err != nil {
		return err
	}
	bc, err := DialCDP(ctx, ep.WebSocketURL)
	if err != nil {
		return err
	}
	defer bc.Close()
	if len(tabs) <= 1 {
		_, _ = bc.Call(ctx, "Target.createTarget", map[string]any{
			"url":        "about:blank",
			"background": true,
		})
	}
	_, err = bc.Call(ctx, "Target.closeTarget", map[string]any{"targetId": targetID})
	return err
}

// ResolveTab returns the target TabInfo for targetID (or the first non-blank
// tab if targetID is empty).
func ResolveTab(ctx context.Context, ep CDPEndpoint, targetID string) (TabInfo, error) {
	tabs, err := ListTabs(ctx, ep)
	if err != nil {
		return TabInfo{}, err
	}
	if len(tabs) == 0 {
		return TabInfo{}, errors.New("no open browser tabs")
	}
	if targetID != "" {
		for _, t := range tabs {
			if t.ID == targetID || strings.HasPrefix(t.ID, targetID) {
				return t, nil
			}
		}
		return TabInfo{}, fmt.Errorf("tab %q not found", targetID)
	}
	for _, t := range tabs {
		if t.URL != "about:blank" {
			return t, nil
		}
	}
	return tabs[0], nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func transfersBaseDir(profileDir string) (string, int, int, error) {
	_, uid, gid, err := browserAccount()
	if err != nil {
		return "", 0, 0, err
	}
	base := filepath.Join(filepath.Dir(profileDir), "transfers")
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", 0, 0, err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(base, uid, gid)
	}
	return base, uid, gid, nil
}

func sweepStaleTransfers(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
	}
}

// StageUploadFiles copies files from any agent-readable path (including /root
// mode 0700 workspaces) into a private directory owned by the browser user so
// Chromium's DOM.setFileInputFiles can read them without ERR_ACCESS_DENIED.
func StageUploadFiles(profileDir string, paths []string) ([]string, func(), error) {
	if len(paths) == 0 {
		return nil, func() {}, errors.New("at least one file path is required")
	}
	base, uid, gid, err := transfersBaseDir(profileDir)
	if err != nil {
		return nil, func() {}, err
	}
	uploadsRoot := filepath.Join(base, "uploads")
	if err := os.MkdirAll(uploadsRoot, 0700); err != nil {
		return nil, func() {}, err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(uploadsRoot, uid, gid)
	}
	sweepStaleTransfers(uploadsRoot, time.Hour)

	stageDir := filepath.Join(uploadsRoot, randomHex(8))
	if err := os.MkdirAll(stageDir, 0700); err != nil {
		return nil, func() {}, err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(stageDir, uid, gid)
	}
	cleanup := func() { _ = os.RemoveAll(stageDir) }
	staged := make([]string, 0, len(paths))
	for i, src := range paths {
		abs, err := filepath.Abs(src)
		if err != nil {
			cleanup()
			return nil, func() {}, err
		}
		in, err := os.Open(abs)
		if err != nil {
			cleanup()
			return nil, func() {}, fmt.Errorf("open upload file %s: %w", src, err)
		}
		name := filepath.Base(abs)
		dst := filepath.Join(stageDir, name)
		if _, statErr := os.Stat(dst); statErr == nil {
			dst = filepath.Join(stageDir, fmt.Sprintf("%d-%s", i, name))
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
		if err != nil {
			in.Close()
			cleanup()
			return nil, func() {}, err
		}
		_, copyErr := io.Copy(out, in)
		in.Close()
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil {
			cleanup()
			if copyErr != nil {
				return nil, func() {}, copyErr
			}
			return nil, func() {}, closeErr
		}
		if os.Geteuid() == 0 {
			_ = os.Chown(dst, uid, gid)
		}
		staged = append(staged, dst)
	}
	return staged, cleanup, nil
}

// PrepareDownloadDir creates a private per-download directory owned by the
// browser user for Browser.setDownloadBehavior.
func PrepareDownloadDir(profileDir string) (string, func(), error) {
	base, uid, gid, err := transfersBaseDir(profileDir)
	if err != nil {
		return "", func() {}, err
	}
	dlRoot := filepath.Join(base, "downloads")
	if err := os.MkdirAll(dlRoot, 0700); err != nil {
		return "", func() {}, err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(dlRoot, uid, gid)
	}
	sweepStaleTransfers(dlRoot, time.Hour)

	dir := filepath.Join(dlRoot, randomHex(8))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", func() {}, err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(dir, uid, gid)
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}
