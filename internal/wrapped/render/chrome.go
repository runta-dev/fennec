package render

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"fennec/internal/wrapped"
)

const (
	cardWidth  = 1080
	cardHeight = 1920
)

// chromeApps are the usual local Chrome or Chromium installs. Nothing is
// ever downloaded: without one, only the HTML is written.
var chromeApps = []string{
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	"/Applications/Chromium.app/Contents/MacOS/Chromium",
}

// headlessShellPaths are common fixed install paths for chrome-headless-shell,
// which has no macOS .app bundle or Dock presence.
var headlessShellPaths = []string{
	"/opt/homebrew/bin/chrome-headless-shell",
	"/usr/local/bin/chrome-headless-shell",
}

func isRegularExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0111 != 0
}

func isHeadlessShell(chrome string) bool {
	base := filepath.Base(chrome)
	return base == "chrome-headless-shell" || base == "headless_shell"
}

// chromeOnPath skips protected directories before doing executable lookups.
func chromeOnPath(home, name string) string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) || wrapped.InDownloads(home, dir) {
			continue
		}
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil {
			return path
		}
	}
	return ""
}

func findHeadlessShell(home string) string {
	if path := chromeOnPath(home, "chrome-headless-shell"); path != "" {
		return path
	}
	for _, p := range headlessShellPaths {
		if isRegularExecutable(p) {
			return p
		}
	}
	if home == "" {
		return ""
	}
	if p := filepath.Join(home, ".local", "bin", "chrome-headless-shell"); isRegularExecutable(p) {
		return p
	}
	// Check common Playwright and Puppeteer local caches; pick the newest sorted revision.
	globs := []string{
		filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium_headless_shell-*", "chrome-headless-shell-*", "chrome-headless-shell"),
		filepath.Join(home, "Library", "Caches", "ms-playwright", "chromium_headless_shell-*", "chrome-*", "headless_shell"),
		filepath.Join(home, ".cache", "ms-playwright", "chromium_headless_shell-*", "chrome-headless-shell-*", "chrome-headless-shell"),
		filepath.Join(home, ".cache", "ms-playwright", "chromium_headless_shell-*", "chrome-*", "headless_shell"),
		filepath.Join(home, ".cache", "puppeteer", "chrome-headless-shell", "*", "chrome-headless-shell-*", "chrome-headless-shell"),
		filepath.Join(home, "Library", "Caches", "puppeteer", "chrome-headless-shell", "*", "chrome-headless-shell-*", "chrome-headless-shell"),
	}
	for _, pattern := range globs {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		for i := len(matches) - 1; i >= 0; i-- {
			if isRegularExecutable(matches[i]) {
				return matches[i]
			}
		}
	}
	return ""
}

// FindChrome returns override when set, else a local chrome-headless-shell
// (preferred because it has no macOS Dock presence) or Chrome/Chromium, or "".
func FindChrome(home, override string) string {
	if override != "" {
		return override
	}
	if path := findHeadlessShell(home); path != "" {
		return path
	}
	apps := append([]string(nil), chromeApps...)
	if home != "" {
		apps = append(apps, filepath.Join(home, chromeApps[0]), filepath.Join(home, chromeApps[1]))
	}
	for _, app := range apps {
		if isRegularExecutable(app) {
			return app
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path := chromeOnPath(home, name); path != "" {
			return path
		}
	}
	return ""
}

func chromeArgs(chrome, profileDir string) []string {
	var args []string
	if !isHeadlessShell(chrome) {
		args = append(args, "--headless=new")
	}
	args = append(args,
		"--remote-debugging-pipe",
		"--disable-gpu",
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-extensions",
		"--disable-sync",
		"--disable-background-networking",
		"--disable-component-update",
		"--hide-scrollbars",
		"--mute-audio",
		"--user-data-dir="+profileDir,
		"--host-resolver-rules=MAP * ~NOTFOUND",
		"--force-device-scale-factor=1",
		fmt.Sprintf("--window-size=%d,%d", cardWidth, cardHeight),
	)
	if os.Geteuid() == 0 {
		args = append(args, "--no-sandbox")
	}
	args = append(args, "about:blank")
	return args
}

// chromeBrowser drives a single headless Chrome instance over
// --remote-debugging-pipe (NUL-terminated JSON on fds 3 and 4).
type chromeBrowser struct {
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	w       *os.File
	rFile   *os.File
	r       *bufio.Reader
	id      int
	seq     int
	session string
	dir     string
	failed  bool
}

type cdpMessage struct {
	ID        int             `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func startChrome(chrome string) (*chromeBrowser, error) {
	dir, err := os.MkdirTemp("", "fen-wrapped-chrome-")
	if err != nil {
		return nil, err
	}
	toChrome, ourW, err := os.Pipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	ourR, fromChrome, err := os.Pipe()
	if err != nil {
		toChrome.Close()
		ourW.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, chrome, chromeArgs(chrome, filepath.Join(dir, "profile"))...)
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		cancel()
		toChrome.Close()
		fromChrome.Close()
		ourW.Close()
		ourR.Close()
		os.RemoveAll(dir)
		return nil, fmt.Errorf("chrome start failed: %w", err)
	}
	toChrome.Close()
	fromChrome.Close()

	b := &chromeBrowser{
		cmd:    cmd,
		cancel: cancel,
		w:      ourW,
		rFile:  ourR,
		r:      bufio.NewReaderSize(ourR, 1<<20),
		dir:    dir,
	}
	if err := b.init(); err != nil {
		b.failed = true
		b.Close()
		return nil, err
	}
	return b, nil
}

func (b *chromeBrowser) setDeadline(d time.Duration) error {
	deadline := time.Now().Add(d)
	if err := b.rFile.SetReadDeadline(deadline); err != nil {
		return nil
	}
	_ = b.w.SetWriteDeadline(deadline)
	return nil
}

func (b *chromeBrowser) init() error {
	_ = b.setDeadline(30 * time.Second)
	var targets struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if err := b.call("Target.getTargets", nil, &targets, nil); err != nil {
		return fmt.Errorf("chrome init failed: %w", err)
	}
	target := ""
	for _, t := range targets.TargetInfos {
		if t.Type == "page" {
			target = t.TargetID
			break
		}
	}
	if target == "" {
		var created struct {
			TargetID string `json:"targetId"`
		}
		if err := b.call("Target.createTarget", map[string]any{"url": "about:blank"}, &created, nil); err != nil {
			return fmt.Errorf("chrome init failed: %w", err)
		}
		target = created.TargetID
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := b.call("Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, &att, nil); err != nil {
		return fmt.Errorf("chrome init failed: %w", err)
	}
	b.session = att.SessionID
	if err := b.call("Page.enable", nil, nil, nil); err != nil {
		return fmt.Errorf("chrome init failed: %w", err)
	}
	if err := b.call("Page.setLifecycleEventsEnabled", map[string]any{"enabled": true}, nil, nil); err != nil {
		return fmt.Errorf("chrome init failed: %w", err)
	}
	if err := b.call("Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             cardWidth,
		"height":            cardHeight,
		"deviceScaleFactor": 1,
		"mobile":            false,
	}, nil, nil); err != nil {
		return fmt.Errorf("chrome init failed: %w", err)
	}
	return nil
}

func (b *chromeBrowser) readMessage() (cdpMessage, error) {
	raw, err := b.r.ReadBytes(0)
	if err != nil {
		return cdpMessage{}, err
	}
	var msg cdpMessage
	if err := json.Unmarshal(raw[:len(raw)-1], &msg); err != nil {
		return cdpMessage{}, err
	}
	return msg, nil
}

func (b *chromeBrowser) call(method string, params any, result any, onEvent func(cdpMessage)) error {
	b.id++
	msg := map[string]any{"id": b.id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if b.session != "" && !strings.HasPrefix(method, "Target.") && !strings.HasPrefix(method, "Browser.") {
		msg["sessionId"] = b.session
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if _, err := b.w.Write(append(data, 0)); err != nil {
		b.failed = true
		return fmt.Errorf("%s: %w", method, err)
	}
	for {
		resp, err := b.readMessage()
		if err != nil {
			b.failed = true
			return fmt.Errorf("%s: %w", method, err)
		}
		if resp.ID == 0 {
			if onEvent != nil {
				onEvent(resp)
			}
			continue
		}
		if resp.ID != b.id {
			continue
		}
		if resp.Error != nil {
			return fmt.Errorf("%s: %s", method, resp.Error.Message)
		}
		if result != nil {
			return json.Unmarshal(resp.Result, result)
		}
		return nil
	}
}

func isLoadEvent(ev cdpMessage, loaderID string) bool {
	if ev.Method == "Page.lifecycleEvent" {
		var p struct {
			LoaderID string `json:"loaderId"`
			Name     string `json:"name"`
		}
		if json.Unmarshal(ev.Params, &p) == nil && p.Name == "load" {
			return loaderID == "" || p.LoaderID == loaderID
		}
		return false
	}
	return loaderID == "" && ev.Method == "Page.loadEventFired"
}

func hasLoadEvent(events []cdpMessage, loaderID string) bool {
	for _, ev := range events {
		if isLoadEvent(ev, loaderID) {
			return true
		}
	}
	return false
}

// captureReadyJS settles a page before its screenshot: fonts, images, the
// notes fit, then every finite animation jumps to its end, so entry
// animations that start at opacity 0 (the cover's fox and headline) are
// painted finished.
const captureReadyJS = `(async()=>{
  if (document.fonts && document.fonts.load) {
    try { await document.fonts.load('28px "Caveat"'); } catch (e) {}
  }
  await document.fonts.ready;
  await Promise.all(Array.from(document.images,i=>i.decode().catch(()=>{})));
  if (typeof window.fitWrappedNotes === 'function') window.fitWrappedNotes();
  const finite = () => (document.getAnimations ? document.getAnimations() : []).filter(a => {
    const t = a.effect && a.effect.getComputedTiming ? a.effect.getComputedTiming() : null;
    return t && Number.isFinite(t.endTime);
  });
  for (const a of finite()) { try { a.finish(); } catch (e) {} }
  await Promise.all(finite().map(a => a.finished.catch(()=>{})));
  await new Promise(r=>requestAnimationFrame(()=>requestAnimationFrame(r)));
})()`

func (b *chromeBrowser) navigateFile(file string) error {
	var loadEvents []cdpMessage
	onEvent := func(ev cdpMessage) {
		if ev.SessionID != "" && ev.SessionID != b.session {
			return
		}
		if ev.Method == "Page.lifecycleEvent" || ev.Method == "Page.loadEventFired" {
			loadEvents = append(loadEvents, ev)
		}
	}
	var nav struct {
		LoaderID  string `json:"loaderId"`
		ErrorText string `json:"errorText"`
	}
	fileURL := (&url.URL{Scheme: "file", Path: file}).String()
	if err := b.call("Page.navigate", map[string]any{"url": fileURL}, &nav, onEvent); err != nil {
		return err
	}
	if nav.ErrorText != "" {
		return fmt.Errorf("navigate: %s", nav.ErrorText)
	}
	if !hasLoadEvent(loadEvents, nav.LoaderID) {
		for {
			ev, err := b.readMessage()
			if err != nil {
				b.failed = true
				return fmt.Errorf("wait for load: %w", err)
			}
			if ev.ID != 0 {
				continue
			}
			if ev.SessionID != "" && ev.SessionID != b.session {
				continue
			}
			if isLoadEvent(ev, nav.LoaderID) {
				break
			}
		}
	}
	return nil
}

// Screenshot renders page (a card's HTML) to png using this browser session.
func (b *chromeBrowser) Screenshot(page []byte, png string) error {
	b.seq++
	file := filepath.Join(b.dir, fmt.Sprintf("card-%d.html", b.seq))
	if err := os.WriteFile(file, page, 0600); err != nil {
		return err
	}
	out, err := filepath.Abs(png)
	if err != nil {
		return err
	}
	_ = b.setDeadline(time.Minute)

	if err := b.navigateFile(file); err != nil {
		return fmt.Errorf("chrome screenshot failed: %w", err)
	}
	if err := b.call("Runtime.evaluate", map[string]any{
		"expression":   captureReadyJS,
		"awaitPromise": true,
	}, nil, nil); err != nil {
		return fmt.Errorf("chrome screenshot failed: %w", err)
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := b.call("Page.captureScreenshot", map[string]any{"format": "png"}, &shot, nil); err != nil {
		return fmt.Errorf("chrome screenshot failed: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		return fmt.Errorf("chrome screenshot failed: decode png: %w", err)
	}
	if len(raw) == 0 {
		return fmt.Errorf("chrome wrote no screenshot")
	}
	return os.WriteFile(out, raw, 0600)
}

// measureLedeJS reads the persona kicker on the card just captured: its
// box, the alphabetic baseline of its first line, and the font size,
// letter spacing, weight and colors, all in export pixels. story.js covers
// the box and repaints "<Name>, you're the" there when a name is typed.
const measureLedeJS = `(()=>{
  const l=document.querySelector('.c5 .lede');if(!l)return '';
  const r=l.getBoundingClientRect(),cs=getComputedStyle(l);
  const m=document.createElement('span');m.style.cssText='display:inline-block;width:0;height:0;vertical-align:baseline';
  l.insertBefore(m,l.firstChild);const base=m.getBoundingClientRect().bottom;m.remove();
  const card=l.closest('.card'),n=v=>Math.round(v*100)/100;
  return JSON.stringify({x:n(r.left),y:n(r.top),w:n(r.width),h:n(r.height),base:n(base),
    size:parseFloat(cs.fontSize),ls:parseFloat(cs.letterSpacing)||0,weight:cs.fontWeight,color:cs.color,
    bg:card?getComputedStyle(card).backgroundColor:'#fff'});
})()`

// measureLede returns the kicker box of the page last captured, or "" when
// there is none or Chrome cannot say (exports then keep the baked kicker).
func (b *chromeBrowser) measureLede() string {
	var res struct{ Result struct{ Value string } }
	if err := b.call("Runtime.evaluate", map[string]any{"expression": measureLedeJS, "returnByValue": true}, &res, nil); err != nil {
		return ""
	}
	return res.Result.Value
}

func (b *chromeBrowser) Close() {
	if !b.failed {
		_ = b.setDeadline(time.Second)
		_ = b.call("Browser.close", nil, nil, nil)
	}
	_ = b.w.Close()
	_ = b.rFile.Close()
	if b.cmd.Process != nil {
		done := make(chan struct{})
		go func() {
			_ = b.cmd.Wait()
			close(done)
		}()
		if b.failed {
			b.cancel()
		}
		select {
		case <-done:
		case <-time.After(time.Second):
			b.cancel()
			<-done
		}
	}
	b.cancel()
	_ = os.RemoveAll(b.dir)
}

// Screenshot renders page (a card's HTML) to png with headless Chrome, in a
// throwaway profile with every host name unresolvable, so it cannot reach
// the network.
func Screenshot(chrome string, page []byte, png string) error {
	b, err := startChrome(chrome)
	if err != nil {
		return err
	}
	defer b.Close()
	return b.Screenshot(page, png)
}
