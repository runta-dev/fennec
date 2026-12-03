package monitorutil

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
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// BrowserTab is a background tab in the resident shared cloud browser
// (FEN-647), driven over loopback CDP. Monitors use it for services whose
// login lives in that browser (Gmail, Discord Web): the person signs in
// once in a channel login screen, and browser-keepalive keeps it alive.
type BrowserTab struct {
	conn     *websocket.Conn
	closeURL string
	nextID   atomic.Int64
}

type sharedBrowserInfo struct {
	Port  int    `json:"port"`
	WSURL string `json:"ws_url"`
}

// sharedBrowserInfoFunc is replaced in tests.
var sharedBrowserInfoFunc = querySharedBrowser

func querySharedBrowser(ctx context.Context, home string) (sharedBrowserInfo, error) {
	sock := filepath.Join(home, ".fen", "computer", "service.sock")
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
		DisableKeepAlives: true,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second}
	var info sharedBrowserInfo
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://computer.fennec/cdp", nil)
	if resp, err := client.Do(req); err == nil {
		err = json.NewDecoder(resp.Body).Decode(&info)
		resp.Body.Close()
		if err == nil && resp.StatusCode == http.StatusOK && info.Port > 0 && info.WSURL != "" {
			return info, nil
		}
	}
	// The computer service is not running yet: this starts it.
	bin := filepath.Join(home, ".local", "fennec", "bin", "fennec-terminal")
	if _, err := os.Stat(bin); err != nil {
		bin = "fennec-terminal"
	}
	out, err := exec.CommandContext(ctx, bin, "computer", "cdp").Output()
	if err != nil {
		return info, fmt.Errorf("shared browser: %w", err)
	}
	if err := json.Unmarshal(out, &info); err != nil || info.Port <= 0 || info.WSURL == "" {
		return info, errors.New("shared browser: no CDP endpoint")
	}
	return info, nil
}

// OpenSharedTab opens url in a new background tab of the shared browser.
// Close it when done.
func OpenSharedTab(ctx context.Context, home, url string) (*BrowserTab, error) {
	info, err := sharedBrowserInfoFunc(ctx, home)
	if err != nil {
		return nil, err
	}
	bconn, _, err := websocket.DefaultDialer.DialContext(ctx, info.WSURL, nil)
	if err != nil {
		return nil, fmt.Errorf("shared browser: %w", err)
	}
	browser := &BrowserTab{conn: bconn}
	raw, err := browser.Call(ctx, "Target.createTarget", map[string]any{"url": url, "background": true})
	_ = bconn.Close()
	if err != nil {
		return nil, fmt.Errorf("shared browser: open tab: %w", err)
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if json.Unmarshal(raw, &created) != nil || created.TargetID == "" {
		return nil, errors.New("shared browser: no tab")
	}
	closeURL := fmt.Sprintf("http://127.0.0.1:%d/json/close/%s", info.Port, created.TargetID)
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", info.Port, created.TargetID), nil)
	if err != nil {
		closeTarget(closeURL)
		return nil, fmt.Errorf("shared browser: attach tab: %w", err)
	}
	conn.SetReadLimit(96 << 20)
	tab := &BrowserTab{conn: conn, closeURL: closeURL}
	_, _ = tab.Call(ctx, "Page.enable", nil)
	_, _ = tab.Call(ctx, "Runtime.enable", nil)
	return tab, nil
}

func closeTarget(url string) {
	client := &http.Client{Timeout: 3 * time.Second}
	if resp, err := client.Get(url); err == nil {
		resp.Body.Close()
	}
}

// Close closes the tab.
func (t *BrowserTab) Close() {
	if t == nil {
		return
	}
	if t.conn != nil {
		_ = t.conn.Close()
	}
	if t.closeURL != "" {
		closeTarget(t.closeURL)
	}
}

// Call sends one CDP command and waits for its result, skipping events.
func (t *BrowserTab) Call(ctx context.Context, method string, params map[string]any) (json.RawMessage, error) {
	id := t.nextID.Add(1)
	req := map[string]any{"id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(60 * time.Second)
	}
	_ = t.conn.SetWriteDeadline(deadline)
	_ = t.conn.SetReadDeadline(deadline)
	if err := t.conn.WriteJSON(req); err != nil {
		return nil, err
	}
	for {
		var msg struct {
			ID     int64           `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := t.conn.ReadJSON(&msg); err != nil {
			return nil, err
		}
		if msg.ID != id {
			continue
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("cdp %s: %s", method, msg.Error.Message)
		}
		return msg.Result, nil
	}
}

// Navigate loads url in the tab.
func (t *BrowserTab) Navigate(ctx context.Context, url string) error {
	_, err := t.Call(ctx, "Page.navigate", map[string]any{"url": url})
	return err
}

// Eval runs expr (awaiting a promise) and decodes its JSON value into out.
func (t *BrowserTab) Eval(ctx context.Context, expr string, out any) error {
	raw, err := t.Call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true})
	if err != nil {
		return err
	}
	var env struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	if e := env.ExceptionDetails; e != nil {
		text := e.Text
		if e.Exception != nil && e.Exception.Description != "" {
			text = e.Exception.Description
		}
		return fmt.Errorf("page script: %s", OneLine(text, 300))
	}
	if out == nil || len(env.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(env.Result.Value, out)
}

// InsertText types text at the focused element, as a paste would.
func (t *BrowserTab) InsertText(ctx context.Context, text string) error {
	_, err := t.Call(ctx, "Input.insertText", map[string]any{"text": text})
	return err
}

// Screenshot writes a PNG of the tab.
func (t *BrowserTab) Screenshot(ctx context.Context, path string) error {
	raw, err := t.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "png"})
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
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, png, 0o600)
}

// WaitFor polls expr until it returns true or ctx/timeout ends.
func (t *BrowserTab) WaitFor(ctx context.Context, expr string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && ctx.Err() == nil {
		var ok bool
		if err := t.Eval(ctx, "Boolean("+expr+")", &ok); err == nil && ok {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(300 * time.Millisecond):
		}
	}
	return false
}
