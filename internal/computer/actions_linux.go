package computer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// PageAgent automates a single browser tab over a persistent CDP connection.
type PageAgent struct {
	EP       CDPEndpoint
	TargetID string
	Client   *CDPClient
}

// AttachPage connects to an existing browser tab and enables Page/Runtime/Network domains.
func AttachPage(ctx context.Context, ep CDPEndpoint, targetID string) (*PageAgent, error) {
	tab, err := ResolveTab(ctx, ep, targetID)
	if err != nil {
		return nil, err
	}
	wsURL := tab.WebSocket
	if wsURL == "" {
		wsURL = fmt.Sprintf("ws://127.0.0.1:%d/devtools/page/%s", ep.Port, tab.ID)
	}
	client, err := DialCDP(ctx, wsURL)
	if err != nil {
		return nil, err
	}
	if _, err := client.Call(ctx, "Page.enable", nil); err != nil {
		client.Close()
		return nil, err
	}
	_, _ = client.Call(ctx, "Runtime.enable", nil)
	return &PageAgent{EP: ep, TargetID: tab.ID, Client: client}, nil
}

// Close closes the page CDP WebSocket without closing the browser tab.
func (p *PageAgent) Close() error {
	if p == nil || p.Client == nil {
		return nil
	}
	return p.Client.Close()
}

// WaitOptions controls event-driven page readiness waiting.
type WaitOptions struct {
	Timeout     time.Duration
	IdleMs      int
	Selector    string
	Text        string
	URLContains string
}

// Navigate loads a URL in the tab and waits for page readiness.
func (p *PageAgent) Navigate(ctx context.Context, address string, opts WaitOptions) error {
	if address != "about:blank" {
		if err := ValidateURL(address); err != nil {
			return err
		}
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Second
	}
	if opts.IdleMs == 0 {
		opts.IdleMs = 150
	}
	// Enable Network before navigation so in-flight requests are tracked accurately.
	_, _ = p.Client.Call(ctx, "Network.enable", nil)
	evCh, unsub := p.Client.Subscribe("*", 256)
	defer unsub()

	if _, err := p.Client.Call(ctx, "Page.navigate", map[string]any{"url": address}); err != nil {
		return err
	}
	return p.waitReadyWithStream(ctx, opts, evCh)
}

// WaitReady waits for document load, network idle, and optional selector/text/URL conditions.
func (p *PageAgent) WaitReady(ctx context.Context, opts WaitOptions) error {
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	_, _ = p.Client.Call(ctx, "Network.enable", nil)
	evCh, unsub := p.Client.Subscribe("*", 256)
	defer unsub()
	return p.waitReadyWithStream(ctx, opts, evCh)
}

func (p *PageAgent) waitReadyWithStream(ctx context.Context, opts WaitOptions, evCh <-chan CDPEvent) error {
	wctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	inflight := map[string]struct{}{}
	var inflightMu sync.Mutex
	lastActivity := time.Now()
	loadFired := false

	// Drain network & page events concurrently.
	doneDrain := make(chan struct{})
	defer close(doneDrain)
	go func() {
		for {
			select {
			case ev := <-evCh:
				var payload struct {
					RequestID string `json:"requestId"`
				}
				switch ev.Method {
				case "Network.requestWillBeSent":
					if json.Unmarshal(ev.Params, &payload) == nil && payload.RequestID != "" {
						inflightMu.Lock()
						inflight[payload.RequestID] = struct{}{}
						lastActivity = time.Now()
						inflightMu.Unlock()
					}
				case "Network.loadingFinished", "Network.loadingFailed":
					if json.Unmarshal(ev.Params, &payload) == nil && payload.RequestID != "" {
						inflightMu.Lock()
						delete(inflight, payload.RequestID)
						lastActivity = time.Now()
						inflightMu.Unlock()
					}
				case "Page.loadEventFired":
					inflightMu.Lock()
					loadFired = true
					lastActivity = time.Now()
					inflightMu.Unlock()
				}
			case <-doneDrain:
				return
			case <-wctx.Done():
				return
			}
		}
	}()

	cssSelector := resolveSelector(opts.Selector)
	idleWindow := time.Duration(opts.IdleMs) * time.Millisecond
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()

	for {
		// Check DOM readyState + optional selector/text/URL in a single round-trip.
		checkJS := fmt.Sprintf(`(function(){
			var rs = document.readyState;
			if (rs !== 'complete') return {ready:false, why:'readyState='+rs};
			var urlWant = %s;
			if (urlWant && !location.href.includes(urlWant)) return {ready:false, why:'url'};
			var sel = %s;
			if (sel) {
				var el = document.querySelector(sel);
				if (!el) return {ready:false, why:'selector'};
				var r = el.getBoundingClientRect();
				if (r.width === 0 && r.height === 0) return {ready:false, why:'hidden'};
			}
			var txt = %s;
			if (txt && !(document.body && document.body.innerText.includes(txt))) return {ready:false, why:'text'};
			return {ready:true};
		})()`, jsString(opts.URLContains), jsString(cssSelector), jsString(opts.Text))

		var res struct {
			Ready bool   `json:"ready"`
			Why   string `json:"why"`
		}
		if err := p.evalJSON(wctx, checkJS, &res); err == nil && res.Ready {
			if idleWindow <= 0 {
				return nil
			}
			inflightMu.Lock()
			pending := len(inflight)
			quietFor := time.Since(lastActivity)
			loaded := loadFired
			inflightMu.Unlock()
			// If no requests are in flight and quiet window elapsed (or load already settled), done.
			if pending == 0 && (quietFor >= idleWindow || (!loaded && quietFor >= idleWindow)) {
				return nil
			}
		}

		select {
		case <-wctx.Done():
			return fmt.Errorf("wait ready timed out (%s): %w", opts.Timeout, wctx.Err())
		case <-ticker.C:
		}
	}
}

// SnapshotElement describes one visible interactive element on the page.
type SnapshotElement struct {
	Ref      string  `json:"ref"`
	Tag      string  `json:"tag"`
	Role     string  `json:"role,omitempty"`
	Type     string  `json:"type,omitempty"`
	Text     string  `json:"text,omitempty"`
	Name     string  `json:"name,omitempty"`
	Value    string  `json:"value,omitempty"`
	Selector string  `json:"selector"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	W        float64 `json:"w"`
	H        float64 `json:"h"`
	Disabled bool    `json:"disabled,omitempty"`
}

// PageSnapshot is a compact, token-efficient summary of a page's interactive DOM.
type PageSnapshot struct {
	URL      string            `json:"url"`
	Title    string            `json:"title"`
	Elements []SnapshotElement `json:"elements"`
}

// Snapshot extracts visible interactive elements and stamps data-fennec-ref
// attributes so subsequent actions can target @e1, @e2, etc. directly.
func (p *PageAgent) Snapshot(ctx context.Context) (PageSnapshot, error) {
	const script = `(function(){
		var nodes = document.querySelectorAll('a[href],button,input,textarea,select,[role="button"],[role="link"],[role="textbox"],[role="checkbox"],[role="tab"],[contenteditable="true"]');
		var out = [];
		var idx = 0;
		for (var i = 0; i < nodes.length && out.length < 120; i++) {
			var el = nodes[i];
			var st = window.getComputedStyle(el);
			if (st.display === 'none' || st.visibility === 'hidden' || st.opacity === '0') continue;
			var r = el.getBoundingClientRect();
			if (r.width < 1 || r.height < 1) continue;
			idx++;
			var ref = 'e' + idx;
			el.setAttribute('data-fennec-ref', ref);
			var txt = (el.innerText || el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('title') || '').trim().replace(/\s+/g, ' ').slice(0, 80);
			var val = '';
			if ('value' in el && el.type !== 'password') val = String(el.value || '').slice(0, 80);
			var sel = el.id ? ('#' + CSS.escape(el.id)) : ('[data-fennec-ref="' + ref + '"]');
			out.push({
				ref: '@' + ref,
				tag: el.tagName.toLowerCase(),
				role: el.getAttribute('role') || '',
				type: el.type || '',
				text: txt,
				name: el.getAttribute('name') || '',
				value: val,
				selector: sel,
				x: Math.round(r.left + r.width/2),
				y: Math.round(r.top + r.height/2),
				w: Math.round(r.width),
				h: Math.round(r.height),
				disabled: !!el.disabled
			});
		}
		return {url: location.href, title: document.title, elements: out};
	})()`
	var snap PageSnapshot
	if err := p.evalJSON(ctx, script, &snap); err != nil {
		return PageSnapshot{}, err
	}
	return snap, nil
}

func resolveSelector(selector string) string {
	s := strings.TrimSpace(selector)
	if strings.HasPrefix(s, "@e") && len(s) > 2 {
		return fmt.Sprintf(`[data-fennec-ref="%s"]`, s[1:])
	}
	return s
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Eval evaluates a JS expression (supporting promises) and returns its JSON value.
func (p *PageAgent) Eval(ctx context.Context, expr string) (any, error) {
	res, err := p.Client.Call(ctx, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"awaitPromise":  true,
		"returnByValue": true,
	})
	if err != nil {
		return nil, err
	}
	var out struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	if out.ExceptionDetails != nil {
		msg := out.ExceptionDetails.Text
		if out.ExceptionDetails.Exception != nil && out.ExceptionDetails.Exception.Description != "" {
			msg = out.ExceptionDetails.Exception.Description
		}
		return nil, errors.New(msg)
	}
	return out.Result.Value, nil
}

func (p *PageAgent) evalJSON(ctx context.Context, expr string, dst any) error {
	val, err := p.Eval(ctx, expr)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

// waitElementBox auto-waits for an element to exist, be visible, and enabled,
// scrolls it into view, and returns its viewport center coordinates and whether
// the tab is currently in the background (hidden).
func (p *PageAgent) waitElementBox(ctx context.Context, selector string, timeout time.Duration, requireEnabled bool) (float64, float64, bool, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	css := resolveSelector(selector)
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	js := fmt.Sprintf(`(function(){
		var el = document.querySelector(%s);
		if (!el) return {ok:false, why:'not found'};
		var st = window.getComputedStyle(el);
		if (st.display === 'none' || st.visibility === 'hidden') return {ok:false, why:'hidden'};
		if (%t && (el.disabled || el.getAttribute('aria-disabled') === 'true')) return {ok:false, why:'disabled'};
		el.scrollIntoView({block:'center', inline:'center', behavior:'instant'});
		var r = el.getBoundingClientRect();
		if (r.width === 0 || r.height === 0) return {ok:false, why:'zero-size'};
		return {ok:true, x: r.left + r.width/2, y: r.top + r.height/2, hidden: document.visibilityState === 'hidden'};
	})()`, jsString(css), requireEnabled)

	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	var lastWhy string
	for {
		var res struct {
			OK     bool    `json:"ok"`
			Why    string  `json:"why"`
			X      float64 `json:"x"`
			Y      float64 `json:"y"`
			Hidden bool    `json:"hidden"`
		}
		if err := p.evalJSON(wctx, js, &res); err == nil && res.OK {
			return res.X, res.Y, res.Hidden, nil
		} else if err == nil {
			lastWhy = res.Why
		} else {
			lastWhy = err.Error()
		}
		select {
		case <-wctx.Done():
			return 0, 0, false, fmt.Errorf("element %q not actionable (%s): %w", selector, lastWhy, wctx.Err())
		case <-ticker.C:
		}
	}
}

// Click auto-waits for the element, scrolls it into view, and dispatches real
// CDP mouse events (or DOM click when running in a background tab so it works
// reliably without stealing human VNC focus).
func (p *PageAgent) Click(ctx context.Context, selector string, timeout time.Duration) error {
	x, y, hidden, err := p.waitElementBox(ctx, selector, timeout, true)
	if err != nil {
		return err
	}
	if hidden {
		css := resolveSelector(selector)
		js := fmt.Sprintf(`(function(){
			var el = document.querySelector(%s);
			if (!el) return {ok:false, why:'detached'};
			if (el.focus) el.focus();
			el.click();
			return {ok:true};
		})()`, jsString(css))
		var res struct {
			OK  bool   `json:"ok"`
			Why string `json:"why"`
		}
		if err := p.evalJSON(ctx, js, &res); err != nil {
			return err
		}
		if !res.OK {
			return fmt.Errorf("background click %q failed: %s", selector, res.Why)
		}
		return nil
	}
	if _, err := p.Client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x, "y": y,
	}); err != nil {
		return err
	}
	if _, err := p.Client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": 1,
	}); err != nil {
		return err
	}
	_, err = p.Client.Call(ctx, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": 1,
	})
	return err
}

// Fill auto-waits for an input/textarea, focuses it, sets its value using the
// native HTMLInputElement/HTMLTextAreaElement setter (React/Vue compatible),
// and dispatches input + change events.
func (p *PageAgent) Fill(ctx context.Context, selector, value string, timeout time.Duration) error {
	if _, _, _, err := p.waitElementBox(ctx, selector, timeout, true); err != nil {
		return err
	}
	css := resolveSelector(selector)
	js := fmt.Sprintf(`(function(){
		var el = document.querySelector(%s);
		if (!el) return {ok:false, why:'detached'};
		el.focus();
		if (el.isContentEditable) {
			el.textContent = %s;
			el.dispatchEvent(new InputEvent('input', {bubbles:true, data:%s}));
			return {ok:true};
		}
		var proto = el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
		var desc = Object.getOwnPropertyDescriptor(proto, 'value');
		if (desc && desc.set) desc.set.call(el, %s);
		else el.value = %s;
		el.dispatchEvent(new Event('input', {bubbles:true}));
		el.dispatchEvent(new Event('change', {bubbles:true}));
		return {ok:true};
	})()`, jsString(css), jsString(value), jsString(value), jsString(value), jsString(value))
	var res struct {
		OK  bool   `json:"ok"`
		Why string `json:"why"`
	}
	if err := p.evalJSON(ctx, js, &res); err != nil {
		return err
	}
	if !res.OK {
		return fmt.Errorf("fill %q failed: %s", selector, res.Why)
	}
	return nil
}

// Select chooses an option by value or visible label on a <select> element.
func (p *PageAgent) Select(ctx context.Context, selector, value string, timeout time.Duration) error {
	if _, _, _, err := p.waitElementBox(ctx, selector, timeout, true); err != nil {
		return err
	}
	css := resolveSelector(selector)
	js := fmt.Sprintf(`(function(){
		var el = document.querySelector(%s);
		if (!el || el.tagName !== 'SELECT') return {ok:false, why:'not a select element'};
		var want = %s;
		var matched = false;
		for (var i = 0; i < el.options.length; i++) {
			if (el.options[i].value === want || el.options[i].text.trim() === want) {
				el.selectedIndex = i;
				matched = true;
				break;
			}
		}
		if (!matched) return {ok:false, why:'option not found'};
		el.dispatchEvent(new Event('input', {bubbles:true}));
		el.dispatchEvent(new Event('change', {bubbles:true}));
		return {ok:true};
	})()`, jsString(css), jsString(value))
	var res struct {
		OK  bool   `json:"ok"`
		Why string `json:"why"`
	}
	if err := p.evalJSON(ctx, js, &res); err != nil {
		return err
	}
	if !res.OK {
		return fmt.Errorf("select %q failed: %s", selector, res.Why)
	}
	return nil
}

// Press sends a real CDP keyDown + keyUp event (supports Enter, Escape, Tab,
// Backspace, ArrowUp/Down/Left/Right, and single characters).
func (p *PageAgent) Press(ctx context.Context, key string) error {
	spec := map[string]struct {
		key  string
		code string
		vk   int
		text string
	}{
		"Enter":      {"Enter", "Enter", 13, "\r"},
		"Escape":     {"Escape", "Escape", 27, ""},
		"Tab":        {"Tab", "Tab", 9, ""},
		"Backspace":  {"Backspace", "Backspace", 8, ""},
		"ArrowDown":  {"ArrowDown", "ArrowDown", 40, ""},
		"ArrowUp":    {"ArrowUp", "ArrowUp", 38, ""},
		"ArrowLeft":  {"ArrowLeft", "ArrowLeft", 37, ""},
		"ArrowRight": {"ArrowRight", "ArrowRight", 39, ""},
		"Space":      {" ", "Space", 32, " "},
	}
	k, ok := spec[key]
	if !ok {
		k.key = key
		k.code = key
		if len(key) == 1 {
			k.text = key
			k.vk = int(key[0])
		}
	}
	down := map[string]any{"type": "keyDown", "key": k.key, "code": k.code, "windowsVirtualKeyCode": k.vk}
	if k.text != "" {
		down["text"] = k.text
	}
	if _, err := p.Client.Call(ctx, "Input.dispatchKeyEvent", down); err != nil {
		return err
	}
	_, err := p.Client.Call(ctx, "Input.dispatchKeyEvent", map[string]any{
		"type": "keyUp", "key": k.key, "code": k.code, "windowsVirtualKeyCode": k.vk,
	})
	return err
}

// ScreenshotOptions configures page screenshot capture.
type ScreenshotOptions struct {
	Format   string // "jpeg" (default), "webp", or "png"
	Quality  int    // 1..100 for jpeg/webp (default 75)
	FullPage bool
}

// Screenshot captures the tab as compressed bytes. If the tab is an occluded
// background tab and Chrome's compositor stalls on captureScreenshot, it
// transparently wakes the frame via optimizeForSpeed / brief activation fallback
// and restores the previously active tab so human sessions are not disrupted.
func (p *PageAgent) Screenshot(ctx context.Context, opts ScreenshotOptions) ([]byte, error) {
	format := strings.ToLower(strings.TrimSpace(opts.Format))
	if format == "" {
		format = "jpeg"
	}
	quality := opts.Quality
	if quality <= 0 || quality > 100 {
		quality = 75
	}
	params := map[string]any{
		"format":           format,
		"optimizeForSpeed": true,
	}
	if format == "jpeg" || format == "webp" {
		params["quality"] = quality
	}
	if opts.FullPage {
		params["captureBeyondViewport"] = true
	}

	// Check if this tab is hidden (background); Chrome's X11 compositor suspends
	// frames for occluded tabs, so avoid a 600ms timeout wait when already hidden.
	var res json.RawMessage
	var err error
	hiddenVal, _ := p.Eval(ctx, `document.visibilityState === 'hidden'`)
	if hiddenVal != true {
		fastCtx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
		res, err = p.Client.Call(fastCtx, "Page.captureScreenshot", params)
		cancel()
	}
	if hiddenVal == true || err != nil {
		// Background/occluded tab path: briefly activate, capture, and immediately
		// restore the previously active tab (typically ~40-60ms total).
		prevActive := p.findActiveTab(ctx)
		if bc, berr := DialCDP(ctx, p.EP.WebSocketURL); berr == nil {
			_, _ = bc.Call(ctx, "Target.activateTarget", map[string]any{"targetId": p.TargetID})
			res, err = p.Client.Call(ctx, "Page.captureScreenshot", params)
			if prevActive != "" && prevActive != p.TargetID {
				_, _ = bc.Call(ctx, "Target.activateTarget", map[string]any{"targetId": prevActive})
			}
			bc.Close()
		}
		if err != nil {
			return nil, err
		}
	}
	var out struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(out.Data)
}

func (p *PageAgent) findActiveTab(ctx context.Context) string {
	tabs, err := ListTabs(ctx, p.EP)
	if err != nil || len(tabs) == 0 {
		return ""
	}
	// Chrome's /json/list returns the most recently focused/active tab first.
	for _, t := range tabs {
		if t.ID != p.TargetID {
			return t.ID
		}
	}
	return ""
}

// Upload stages agent-readable files into a browser-readable private directory
// and assigns them to the matching <input type="file"> element via CDP.
func (p *PageAgent) Upload(ctx context.Context, selector string, files []string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	css := resolveSelector(selector)
	// Wait for the input element to exist in the DOM (file inputs are often visually hidden).
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		val, err := p.Eval(wctx, fmt.Sprintf(`!!document.querySelector(%s)`, jsString(css)))
		if err == nil && val == true {
			break
		}
		select {
		case <-wctx.Done():
			return fmt.Errorf("file input %q not found: %w", selector, wctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}

	staged, _, err := StageUploadFiles(p.EP.Profile, files)
	if err != nil {
		return err
	}
	// Note: keep staged files until form submission reads them; sweepStaleTransfers
	// cleans old uploads automatically after 1 hour.

	docRes, err := p.Client.Call(ctx, "DOM.getDocument", map[string]any{"depth": -1})
	if err != nil {
		return err
	}
	var doc struct {
		Root struct {
			NodeID int `json:"nodeId"`
		} `json:"root"`
	}
	if err := json.Unmarshal(docRes, &doc); err != nil {
		return err
	}
	qRes, err := p.Client.Call(ctx, "DOM.querySelector", map[string]any{
		"nodeId":   doc.Root.NodeID,
		"selector": css,
	})
	if err != nil {
		return err
	}
	var q struct {
		NodeID int `json:"nodeId"`
	}
	if err := json.Unmarshal(qRes, &q); err != nil || q.NodeID == 0 {
		return fmt.Errorf("file input %q not found in DOM", selector)
	}
	_, err = p.Client.Call(ctx, "DOM.setFileInputFiles", map[string]any{
		"nodeId": q.NodeID,
		"files":  staged,
	})
	return err
}

// DownloadResult describes a completed browser download.
type DownloadResult struct {
	Filename string `json:"filename"`
	Path     string `json:"path"`
	Bytes    int64  `json:"bytes"`
}

// Download configures a managed download directory, clicks selector, waits for
// Chrome's Browser.downloadProgress completion event, and copies the file to outPath.
func (p *PageAgent) Download(ctx context.Context, selector, outPath string, timeout time.Duration) (DownloadResult, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	dlDir, cleanup, err := PrepareDownloadDir(p.EP.Profile)
	if err != nil {
		return DownloadResult{}, err
	}
	defer cleanup()

	// Subscribe to browser-level download events.
	bc, err := DialCDP(ctx, p.EP.WebSocketURL)
	if err != nil {
		return DownloadResult{}, err
	}
	defer bc.Close()

	evCh, unsub := bc.Subscribe("*", 64)
	defer unsub()

	if _, err := bc.Call(ctx, "Browser.setDownloadBehavior", map[string]any{
		"behavior":      "allow",
		"downloadPath":  dlDir,
		"eventsEnabled": true,
	}); err != nil {
		return DownloadResult{}, fmt.Errorf("setDownloadBehavior: %w", err)
	}

	if err := p.Click(ctx, selector, 5*time.Second); err != nil {
		return DownloadResult{}, err
	}

	dctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var guid, suggestedName string
	for {
		select {
		case ev := <-evCh:
			switch ev.Method {
			case "Browser.downloadWillBegin":
				var info struct {
					GUID              string `json:"guid"`
					SuggestedFilename string `json:"suggestedFilename"`
				}
				if json.Unmarshal(ev.Params, &info) == nil {
					guid = info.GUID
					suggestedName = info.SuggestedFilename
				}
			case "Browser.downloadProgress":
				var prog struct {
					GUID  string `json:"guid"`
					State string `json:"state"`
				}
				if json.Unmarshal(ev.Params, &prog) == nil && (guid == "" || prog.GUID == guid) {
					if prog.State == "canceled" {
						return DownloadResult{}, errors.New("browser download canceled")
					}
					if prog.State == "completed" {
						return finalizeDownload(dlDir, suggestedName, outPath)
					}
				}
			}
		case <-dctx.Done():
			return DownloadResult{}, fmt.Errorf("download timed out: %w", dctx.Err())
		}
	}
}

func finalizeDownload(dlDir, suggestedName, outPath string) (DownloadResult, error) {
	entries, err := os.ReadDir(dlDir)
	if err != nil {
		return DownloadResult{}, err
	}
	var srcPath, fileName string
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".crdownload") {
			continue
		}
		srcPath = filepath.Join(dlDir, e.Name())
		fileName = e.Name()
		break
	}
	if srcPath == "" {
		return DownloadResult{}, errors.New("download completed but file not found")
	}
	if suggestedName != "" {
		fileName = suggestedName
	}
	dst := outPath
	if dst == "" {
		dst = filepath.Join(os.TempDir(), fileName)
	} else if info, err := os.Stat(dst); err == nil && info.IsDir() {
		dst = filepath.Join(dst, fileName)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return DownloadResult{}, err
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return DownloadResult{}, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return DownloadResult{}, err
	}
	n, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return DownloadResult{}, copyErr
	}
	if closeErr != nil {
		return DownloadResult{}, closeErr
	}
	return DownloadResult{Filename: fileName, Path: dst, Bytes: n}, nil
}
