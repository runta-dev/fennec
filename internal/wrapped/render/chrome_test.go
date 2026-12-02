package render

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeChromeRecord struct {
	Argv      []string `json:"argv"`
	Navigates int      `json:"navigates"`
	Captures  int      `json:"captures"`
	Closed    bool     `json:"closed"`
}

func dummyPNGBytes() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 0xf0, G: 0x78, B: 0x18, A: 0xff})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// TestFakeChromeHelper acts as a fake Chrome binary when invoked through a
// wrapper script with FENNEC_FAKE_CHROME_LOG set. It speaks NUL-terminated CDP
// over fds 3 and 4 and records its argv and call counts.
func TestFakeChromeHelper(t *testing.T) {
	logPath := os.Getenv("FENNEC_FAKE_CHROME_LOG")
	if logPath == "" {
		return
	}
	var argv []string
	for i, a := range os.Args {
		if a == "--" {
			argv = os.Args[i+1:]
			break
		}
	}
	rec := fakeChromeRecord{Argv: argv}
	writeRec := func() {
		line, _ := json.Marshal(rec)
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}

	failMode := os.Getenv("FENNEC_FAKE_CHROME_FAIL")
	if failMode == "start" {
		writeRec()
		os.Exit(1)
	}

	in := os.NewFile(3, "cdp-in")
	out := os.NewFile(4, "cdp-out")
	if in == nil || out == nil {
		writeRec()
		os.Exit(2)
	}
	defer in.Close()
	defer out.Close()

	send := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = out.Write(append(b, 0))
	}
	pngB64 := base64.StdEncoding.EncodeToString(dummyPNGBytes())
	reader := bufio.NewReader(in)
	for {
		raw, err := reader.ReadBytes(0)
		if err != nil {
			break
		}
		var req struct {
			ID        int             `json:"id"`
			Method    string          `json:"method"`
			SessionID string          `json:"sessionId"`
			Params    json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(raw[:len(raw)-1], &req); err != nil {
			break
		}
		switch req.Method {
		case "Target.getTargets":
			send(map[string]any{
				"id": req.ID,
				"result": map[string]any{
					"targetInfos": []map[string]any{{"targetId": "page-1", "type": "page"}},
				},
			})
		case "Target.attachToTarget":
			send(map[string]any{
				"id":     req.ID,
				"result": map[string]any{"sessionId": "session-1"},
			})
		case "Page.navigate":
			rec.Navigates++
			var p struct {
				URL string `json:"url"`
			}
			_ = json.Unmarshal(req.Params, &p)
			u, err := url.Parse(p.URL)
			if err != nil || u.Scheme != "file" {
				send(map[string]any{"id": req.ID, "result": map[string]any{"errorText": "invalid file url"}})
				continue
			}
			if info, err := os.Stat(u.Path); err != nil || info.Size() == 0 {
				send(map[string]any{"id": req.ID, "result": map[string]any{"errorText": "missing card html"}})
				continue
			}
			loaderID := fmt.Sprintf("loader-%d", rec.Navigates)
			send(map[string]any{
				"id":     req.ID,
				"result": map[string]any{"frameId": "frame-1", "loaderId": loaderID},
			})
			send(map[string]any{
				"method":    "Page.lifecycleEvent",
				"sessionId": req.SessionID,
				"params": map[string]any{
					"frameId":  "frame-1",
					"loaderId": loaderID,
					"name":     "load",
				},
			})
		case "Page.captureScreenshot":
			rec.Captures++
			if failMode == "capture2" && rec.Captures == 2 {
				send(map[string]any{
					"id":    req.ID,
					"error": map[string]any{"message": "simulated capture error"},
				})
				continue
			}
			send(map[string]any{
				"id":     req.ID,
				"result": map[string]any{"data": pngB64},
			})
		case "Browser.close":
			rec.Closed = true
			send(map[string]any{"id": req.ID, "result": map[string]any{}})
			writeRec()
			os.Exit(0)
		default:
			send(map[string]any{"id": req.ID, "result": map[string]any{}})
		}
	}
	writeRec()
	os.Exit(0)
}

func makeFakeChromeScript(t *testing.T, name string) (scriptPath, logPath string) {
	t.Helper()
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	scriptPath = filepath.Join(dir, name)
	logPath = filepath.Join(dir, "spawns.jsonl")
	escapedBin := strings.ReplaceAll(testBin, "'", "'\\''")
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -test.run='^TestFakeChromeHelper$' -- \"$0\" \"$@\"\n", escapedBin)
	if err := os.WriteFile(scriptPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FENNEC_FAKE_CHROME_LOG", logPath)
	return scriptPath, logPath
}

func readFakeChromeRecords(t *testing.T, logPath string) []fakeChromeRecord {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read fake chrome log: %v", err)
	}
	var out []fakeChromeRecord
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var rec fakeChromeRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode record %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}

func hasArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func TestWriteUsesSingleChromeProcess(t *testing.T) {
	script, logPath := makeFakeChromeScript(t, "fake-chrome")
	t.Setenv("FENNEC_FAKE_CHROME_FAIL", "")

	r := report(t, `{"type":"assistant","uuid":"r1","timestamp":"2026-09-01T14:30:00Z","message":{"id":"m1","model":"claude-fixture-1","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":1200000,"output_tokens":300000,"cache_read_input_tokens":900000000,"cache_creation_input_tokens":1000000}}}`)
	wantCards := Cards(r)
	if wantCards < 5 {
		t.Fatalf("expected multi-card report, got %d cards", wantCards)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	var log bytes.Buffer
	if err := Write(r, outDir, script, "Fixture", &log); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	recs := readFakeChromeRecords(t, logPath)
	if len(recs) != 1 {
		t.Fatalf("chrome spawn count = %d, want 1 (records: %+v)", len(recs), recs)
	}
	rec := recs[0]
	if hasArg(rec.Argv, "--headless=old") {
		t.Fatalf("chrome argv must not contain --headless=old: %v", rec.Argv)
	}
	for _, want := range []string{"--headless=new", "--remote-debugging-pipe", "--window-size=1080,1920", "--host-resolver-rules=MAP * ~NOTFOUND"} {
		if !hasArg(rec.Argv, want) {
			t.Errorf("chrome argv missing %q: %v", want, rec.Argv)
		}
	}
	if rec.Navigates != wantCards || rec.Captures != wantCards {
		t.Fatalf("navigates=%d captures=%d, want %d each", rec.Navigates, rec.Captures, wantCards)
	}
	if !rec.Closed {
		t.Errorf("expected graceful Browser.close")
	}

	for n := 1; n <= wantCards; n++ {
		p := filepath.Join(outDir, fmt.Sprintf("card-%d.png", n))
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("invalid png %s: %v", p, err)
		}
	}
	deck, err := os.ReadFile(filepath.Join(outDir, "index.html"))
	if err != nil {
		t.Fatalf("missing index.html: %v", err)
	}
	if !strings.Contains(string(deck), `data-png="data:image/png;base64,`) {
		t.Fatalf("index.html missing embedded persona PNG")
	}
}

func TestWriteHeadlessShellOmitsHeadlessFlags(t *testing.T) {
	script, logPath := makeFakeChromeScript(t, "chrome-headless-shell")
	t.Setenv("FENNEC_FAKE_CHROME_FAIL", "")

	r := report(t)
	outDir := filepath.Join(t.TempDir(), "out")
	var log bytes.Buffer
	if err := Write(r, outDir, script, "", &log); err != nil {
		t.Fatalf("Write failed: %v", err)
	}

	recs := readFakeChromeRecords(t, logPath)
	if len(recs) != 1 {
		t.Fatalf("chrome-headless-shell spawn count = %d, want 1", len(recs))
	}
	if hasArg(recs[0].Argv, "--headless=old") || hasArg(recs[0].Argv, "--headless=new") {
		t.Fatalf("chrome-headless-shell argv should not pass --headless=*: %v", recs[0].Argv)
	}
	if !hasArg(recs[0].Argv, "--remote-debugging-pipe") {
		t.Fatalf("chrome-headless-shell argv missing --remote-debugging-pipe: %v", recs[0].Argv)
	}
	if recs[0].Captures != Cards(r) {
		t.Fatalf("captures = %d, want %d", recs[0].Captures, Cards(r))
	}
}

func TestWriteChromeFailureFallsBackToHTML(t *testing.T) {
	for _, mode := range []string{"start", "capture2"} {
		t.Run(mode, func(t *testing.T) {
			script, logPath := makeFakeChromeScript(t, "fake-chrome")
			t.Setenv("FENNEC_FAKE_CHROME_FAIL", mode)

			r := report(t)
			outDir := filepath.Join(t.TempDir(), "out")
			var log bytes.Buffer
			if err := Write(r, outDir, script, "", &log); err != nil {
				t.Fatalf("Write should fall back quietly to HTML, got error: %v", err)
			}
			if !strings.Contains(log.String(), "PNG cards skipped:") {
				t.Fatalf("expected skip notice in log, got %q", log.String())
			}
			deck, err := os.ReadFile(filepath.Join(outDir, "index.html"))
			if err != nil {
				t.Fatalf("missing fallback index.html: %v", err)
			}
			if strings.Contains(string(deck), "data-png=") {
				t.Fatalf("fallback index.html should not claim PNGs")
			}
			recs := readFakeChromeRecords(t, logPath)
			if len(recs) != 1 {
				t.Fatalf("spawn count = %d, want 1", len(recs))
			}
		})
	}
}

func TestScreenshotSingleCard(t *testing.T) {
	script, logPath := makeFakeChromeScript(t, "fake-chrome")
	t.Setenv("FENNEC_FAKE_CHROME_FAIL", "")

	page, err := Card(report(t), 1)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "card-1.png")
	if err := Screenshot(script, page, out); err != nil {
		t.Fatalf("Screenshot failed: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("invalid png: %v", err)
	}
	recs := readFakeChromeRecords(t, logPath)
	if len(recs) != 1 || hasArg(recs[0].Argv, "--headless=old") {
		t.Fatalf("unexpected records: %+v", recs)
	}
}

func writeExecFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
}

func TestFindChromePrefersHeadlessShell(t *testing.T) {
	origApps := chromeApps
	origShells := headlessShellPaths
	defer func() {
		chromeApps = origApps
		headlessShellPaths = origShells
	}()

	root := t.TempDir()
	appBin := filepath.Join(root, "Applications", "Google Chrome.app", "Contents", "MacOS", "Google Chrome")
	writeExecFile(t, appBin)
	chromeApps = []string{appBin, filepath.Join(root, "Applications", "Chromium.app", "Contents", "MacOS", "Chromium")}
	headlessShellPaths = []string{filepath.Join(root, "opt", "homebrew", "bin", "chrome-headless-shell")}

	// Override always wins.
	if got := FindChrome(t.TempDir(), "/custom/chrome"); got != "/custom/chrome" {
		t.Fatalf("override = %q, want /custom/chrome", got)
	}

	// Without headless-shell, falls back to the .app binary.
	emptyPath := t.TempDir()
	t.Setenv("PATH", emptyPath)
	if got := FindChrome(t.TempDir(), ""); got != appBin {
		t.Fatalf("fallback to app = %q, want %q", got, appBin)
	}

	// chrome-headless-shell in Playwright cache under home beats .app binary.
	homePW := t.TempDir()
	pwOld := filepath.Join(homePW, "Library", "Caches", "ms-playwright", "chromium_headless_shell-1140", "chrome-headless-shell-mac-arm64", "chrome-headless-shell")
	pwNew := filepath.Join(homePW, "Library", "Caches", "ms-playwright", "chromium_headless_shell-1160", "chrome-headless-shell-mac-arm64", "chrome-headless-shell")
	writeExecFile(t, pwOld)
	writeExecFile(t, pwNew)
	if got := FindChrome(homePW, ""); got != pwNew {
		t.Fatalf("playwright cache = %q, want %q", got, pwNew)
	}

	// chrome-headless-shell in Puppeteer cache under home beats .app binary.
	homePup := t.TempDir()
	pupBin := filepath.Join(homePup, ".cache", "puppeteer", "chrome-headless-shell", "mac_arm-134.0.0.0", "chrome-headless-shell-mac-arm64", "chrome-headless-shell")
	writeExecFile(t, pupBin)
	if got := FindChrome(homePup, ""); got != pupBin {
		t.Fatalf("puppeteer cache = %q, want %q", got, pupBin)
	}

	// chrome-headless-shell in PATH beats both .app binary and google-chrome in PATH.
	pathDir := t.TempDir()
	pathShell := filepath.Join(pathDir, "chrome-headless-shell")
	pathChrome := filepath.Join(pathDir, "google-chrome")
	writeExecFile(t, pathShell)
	writeExecFile(t, pathChrome)
	t.Setenv("PATH", pathDir)
	if got := FindChrome(t.TempDir(), ""); got != pathShell {
		t.Fatalf("PATH headless-shell = %q, want %q", got, pathShell)
	}

	// Without .app or headless-shell, falls back to google-chrome on PATH.
	chromeApps = []string{filepath.Join(root, "missing-chrome"), filepath.Join(root, "missing-chromium")}
	_ = os.Remove(pathShell)
	if got := FindChrome(t.TempDir(), ""); got != pathChrome {
		t.Fatalf("PATH google-chrome = %q, want %q", got, pathChrome)
	}

	// Nothing installed returns "".
	t.Setenv("PATH", emptyPath)
	if got := FindChrome(t.TempDir(), ""); got != "" {
		t.Fatalf("none installed = %q, want empty", got)
	}
}
