package computer

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestResolveSelector(t *testing.T) {
	if got := resolveSelector("@e12"); got != `[data-fennec-ref="e12"]` {
		t.Fatalf("resolveSelector(@e12) = %q", got)
	}
	if got := resolveSelector(" #submit "); got != "#submit" {
		t.Fatalf("resolveSelector(#submit) = %q", got)
	}
	if got := resolveSelector("@e"); got != "@e" {
		t.Fatalf("resolveSelector(@e) = %q", got)
	}
}

func TestRFBKeySym(t *testing.T) {
	cases := map[string]uint32{
		"Enter":   0xff0d,
		"Escape":  0xff1b,
		"Tab":     0xff09,
		"Control": 0xffe3,
		"l":       'l',
	}
	for k, want := range cases {
		got, ok := rfbKeySym(k)
		if !ok || got != want {
			t.Fatalf("rfbKeySym(%q) = (%#x, %v), want (%#x, true)", k, got, ok, want)
		}
	}
	if _, ok := rfbKeySym("UnknownKey"); ok {
		t.Fatal("expected UnknownKey to be rejected")
	}
}

func TestStageUploadFilesAndPrepareDownloadDir(t *testing.T) {
	base := t.TempDir()
	profile := filepath.Join(base, "profile")
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "sample.txt")
	if err := os.WriteFile(src, []byte("hello upload"), 0600); err != nil {
		t.Fatal(err)
	}
	staged, cleanup, err := StageUploadFiles(profile, []string{src})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if len(staged) != 1 || filepath.Base(staged[0]) != "sample.txt" {
		t.Fatalf("unexpected staged paths: %v", staged)
	}
	got, err := os.ReadFile(staged[0])
	if err != nil || string(got) != "hello upload" {
		t.Fatalf("staged content mismatch: %q err=%v", got, err)
	}
	dlDir, dlCleanup, err := PrepareDownloadDir(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer dlCleanup()
	if info, err := os.Stat(dlDir); err != nil || !info.IsDir() {
		t.Fatalf("download dir not created: %v", err)
	}
}

// TestLiveComputerUseSuite exercises the full cloud browser-use and desktop-use
// stack (open, SPA wait, snapshot, form actions, compressed screenshots,
// background-tab screenshots, persistent login across restart, file upload from
// /root, managed download, and RFB desktop actions) on an isolated profile.
// Run with: FENNEC_COMPUTER_LIVE=1 go test -v -run TestLiveComputerUseSuite ./internal/computer
func TestLiveComputerUseSuite(t *testing.T) {
	if os.Getenv("FENNEC_COMPUTER_LIVE") != "1" {
		t.Skip("set FENNEC_COMPUTER_LIVE=1 to run live computer-use suite")
	}

	srv := newComputerUseTestServer()
	defer srv.Close()

	profileDir := tempBrowserProfileDir(t)
	t.Setenv("FENNEC_COMPUTER_PROFILE", profileDir)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	type stat struct {
		name    string
		samples []float64
		ok      int
		total   int
		note    string
	}
	var stats []*stat
	addStat := func(name string) *stat {
		s := &stat{name: name}
		stats = append(stats, s)
		return s
	}

	// 1. Cold start + WaitCDP
	sCold := addStat("1.cold_start_ms")
	t0 := time.Now()
	sess, err := Start(ctx, srv.URL+"/login")
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		sess.Close()
		os.RemoveAll(sess.Root)
	}()
	ep, err := sess.WaitCDP(ctx)
	if err != nil {
		t.Fatalf("WaitCDP: %v", err)
	}
	sCold.samples = append(sCold.samples, float64(time.Since(t0).Milliseconds()))
	sCold.ok, sCold.total = 1, 1

	// 2. Open tab + event-driven SPA readiness (10 iterations)
	sOpen := addStat("2a.open_tab_ms")
	sSPA := addStat("2b.spa_wait_ready_ms")
	for i := 0; i < 10; i++ {
		t1 := time.Now()
		sOpen.total++
		tid, err := OpenTabCDP(ctx, ep, srv.URL+"/spa", true)
		if err != nil {
			t.Fatalf("OpenTabCDP: %v", err)
		}
		sOpen.ok++
		sOpen.samples = append(sOpen.samples, float64(time.Since(t1).Milliseconds()))

		t2 := time.Now()
		sSPA.total++
		page, err := AttachPage(ctx, ep, tid)
		if err != nil {
			t.Fatalf("AttachPage: %v", err)
		}
		err = page.WaitReady(ctx, WaitOptions{Timeout: 5 * time.Second, IdleMs: 100, Selector: "#cta"})
		sSPA.samples = append(sSPA.samples, float64(time.Since(t2).Milliseconds()))
		if err == nil {
			sSPA.ok++
		} else {
			t.Errorf("SPA WaitReady iter %d failed: %v", i, err)
		}
		page.Close()
		_ = CloseTabCDP(ctx, ep, tid)
	}

	// 3. Login with persistent cookie + localStorage + survive browser restart
	sLogin := addStat("3a.login_and_reuse_ms")
	sRestart := addStat("3b.restart_keep_login_ms")
	{
		t1 := time.Now()
		sLogin.total = 1
		tid, err := OpenTabCDP(ctx, ep, srv.URL+"/login", false)
		if err != nil {
			t.Fatalf("open login: %v", err)
		}
		page, err := AttachPage(ctx, ep, tid)
		if err != nil {
			t.Fatalf("attach login: %v", err)
		}
		if err := page.WaitReady(ctx, WaitOptions{Timeout: 5 * time.Second, IdleMs: 100, Selector: "#email"}); err != nil {
			t.Fatalf("wait login: %v", err)
		}
		if err := page.Fill(ctx, "#email", "alice@example.com", 3*time.Second); err != nil {
			t.Fatalf("fill email: %v", err)
		}
		if err := page.Fill(ctx, "#pass", "secret", 3*time.Second); err != nil {
			t.Fatalf("fill pass: %v", err)
		}
		if err := page.Click(ctx, "#submit", 3*time.Second); err != nil {
			t.Fatalf("click submit: %v", err)
		}
		if err := page.WaitReady(ctx, WaitOptions{Timeout: 5 * time.Second, IdleMs: 100, URLContains: "/protected", Text: "Welcome Alice"}); err != nil {
			t.Fatalf("wait protected: %v", err)
		}
		page.Close()
		_ = CloseTabCDP(ctx, ep, tid)

		// Verify reuse in second tab
		tid2, err := OpenTabCDP(ctx, ep, srv.URL+"/protected", true)
		if err != nil {
			t.Fatalf("open protected tab2: %v", err)
		}
		p2, err := AttachPage(ctx, ep, tid2)
		if err != nil {
			t.Fatalf("attach tab2: %v", err)
		}
		if err := p2.WaitReady(ctx, WaitOptions{Timeout: 5 * time.Second, IdleMs: 50, Text: "Welcome Alice"}); err != nil {
			t.Fatalf("reuse login in tab2 failed: %v", err)
		}
		p2.Close()
		_ = CloseTabCDP(ctx, ep, tid2)
		sLogin.ok = 1
		sLogin.samples = append(sLogin.samples, float64(time.Since(t1).Milliseconds()))

		// Restart browser cleanly and verify persistent login survives
		t2 := time.Now()
		sRestart.total = 1
		sess.Close()
		os.RemoveAll(sess.Root)
		sess, err = Start(ctx, srv.URL+"/protected")
		if err != nil {
			t.Fatalf("Restart: %v", err)
		}
		ep, err = sess.WaitCDP(ctx)
		if err != nil {
			t.Fatalf("WaitCDP after restart: %v", err)
		}
		p3, err := AttachPage(ctx, ep, "")
		if err != nil {
			t.Fatalf("attach after restart: %v", err)
		}
		if err := p3.WaitReady(ctx, WaitOptions{Timeout: 8 * time.Second, IdleMs: 100, Text: "Welcome Alice"}); err != nil {
			t.Fatalf("login did not survive restart: %v", err)
		}
		p3.Close()
		sRestart.ok = 1
		sRestart.samples = append(sRestart.samples, float64(time.Since(t2).Milliseconds()))
	}

	// 4. Snapshot + Resilient form fill (with delayed #save-btn) + JPEG vs PNG screenshots (10 iterations)
	sSnap := addStat("4a.snapshot_ms")
	sForm := addStat("4b.form_fill_resilient_ms")
	sShotJPEG := addStat("4c.screenshot_jpeg_rich_ms")
	sShotPNG := addStat("4d.screenshot_png_rich_ms")
	var jpegSizes, pngSizes []int
	for i := 0; i < 10; i++ {
		tid, err := OpenTabCDP(ctx, ep, srv.URL+"/form", false)
		if err != nil {
			t.Fatalf("open form: %v", err)
		}
		page, err := AttachPage(ctx, ep, tid)
		if err != nil {
			t.Fatalf("attach form: %v", err)
		}
		if err := page.WaitReady(ctx, WaitOptions{Timeout: 5 * time.Second, IdleMs: 50, Selector: "#name"}); err != nil {
			t.Fatalf("wait form: %v", err)
		}

		tSnap := time.Now()
		sSnap.total++
		snap, err := page.Snapshot(ctx)
		sSnap.samples = append(sSnap.samples, float64(time.Since(tSnap).Milliseconds()))
		if err != nil || len(snap.Elements) < 3 {
			t.Fatalf("snapshot failed: err=%v len=%d", err, len(snap.Elements))
		}
		sSnap.ok++

		tForm := time.Now()
		sForm.total++
		if err := page.Fill(ctx, "@e1", "Bob", 3*time.Second); err != nil {
			t.Fatalf("fill @e1: %v", err)
		}
		if err := page.Select(ctx, "#role", "eng", 3*time.Second); err != nil {
			t.Fatalf("select #role: %v", err)
		}
		if err := page.Click(ctx, "#agree", 3*time.Second); err != nil {
			t.Fatalf("click #agree: %v", err)
		}
		// #save-btn appears 150ms asynchronously; Click auto-waits for it!
		if err := page.Click(ctx, "#save-btn", 3*time.Second); err != nil {
			t.Fatalf("click delayed #save-btn: %v", err)
		}
		val, _ := page.Eval(ctx, `document.getElementById('result').textContent`)
		sForm.samples = append(sForm.samples, float64(time.Since(tForm).Milliseconds()))
		if val == "SAVED:Bob:eng" {
			sForm.ok++
		} else {
			t.Fatalf("unexpected form result: %v", val)
		}

		// Compare compressed JPEG vs lossless PNG on rich canvas content
		tJ := time.Now()
		sShotJPEG.total++
		jBytes, err := page.Screenshot(ctx, ScreenshotOptions{Format: "jpeg", Quality: 75})
		sShotJPEG.samples = append(sShotJPEG.samples, float64(time.Since(tJ).Milliseconds()))
		if err != nil || len(jBytes) == 0 {
			t.Fatalf("jpeg screenshot: %v", err)
		}
		sShotJPEG.ok++
		jpegSizes = append(jpegSizes, len(jBytes))

		tP := time.Now()
		sShotPNG.total++
		pBytes, err := page.Screenshot(ctx, ScreenshotOptions{Format: "png"})
		sShotPNG.samples = append(sShotPNG.samples, float64(time.Since(tP).Milliseconds()))
		if err != nil || len(pBytes) == 0 {
			t.Fatalf("png screenshot: %v", err)
		}
		sShotPNG.ok++
		pngSizes = append(pngSizes, len(pBytes))

		page.Close()
		_ = CloseTabCDP(ctx, ep, tid)
	}
	sShotJPEG.note = fmt.Sprintf("avg_bytes=%d", avgInt(jpegSizes))
	sShotPNG.note = fmt.Sprintf("avg_bytes=%d", avgInt(pngSizes))

	// 5. File upload from /root/.fen (mode 0700) + managed download
	sUpload := addStat("5a.file_upload_staged_ms")
	sDownload := addStat("5b.file_download_managed_ms")
	{
		uploadSrc := filepath.Join("/root/.fen", fmt.Sprintf("fen712-upload-%d.txt", time.Now().UnixNano()))
		if err := os.WriteFile(uploadSrc, []byte("staged-upload-payload-from-root"), 0600); err != nil {
			// Fallback to t.TempDir if non-root
			uploadSrc = filepath.Join(t.TempDir(), "fen712-upload.txt")
			_ = os.WriteFile(uploadSrc, []byte("staged-upload-payload-from-root"), 0600)
		} else {
			defer os.Remove(uploadSrc)
		}

		t1 := time.Now()
		sUpload.total = 1
		tid, err := OpenTabCDP(ctx, ep, srv.URL+"/upload", true)
		if err != nil {
			t.Fatalf("open upload: %v", err)
		}
		page, err := AttachPage(ctx, ep, tid)
		if err != nil {
			t.Fatalf("attach upload: %v", err)
		}
		if err := page.Upload(ctx, "#file-input", []string{uploadSrc}, 5*time.Second); err != nil {
			t.Fatalf("upload: %v", err)
		}
		if err := page.Click(ctx, "#upload-btn", 5*time.Second); err != nil {
			t.Fatalf("click upload-btn: %v", err)
		}
		if err := page.WaitReady(ctx, WaitOptions{Timeout: 5 * time.Second, IdleMs: 50, Selector: "#uploaded"}); err != nil {
			t.Fatalf("wait uploaded: %v", err)
		}
		got, _ := page.Eval(ctx, `document.getElementById('uploaded').textContent`)
		sUpload.samples = append(sUpload.samples, float64(time.Since(t1).Milliseconds()))
		if strings.HasSuffix(fmt.Sprint(got), ":31") {
			sUpload.ok = 1
		} else {
			t.Fatalf("unexpected upload response: %v", got)
		}
		page.Close()
		_ = CloseTabCDP(ctx, ep, tid)

		// Managed download
		t2 := time.Now()
		sDownload.total = 1
		tidDl, err := OpenTabCDP(ctx, ep, srv.URL+"/download-page", true)
		if err != nil {
			t.Fatalf("open download-page: %v", err)
		}
		pDl, err := AttachPage(ctx, ep, tidDl)
		if err != nil {
			t.Fatalf("attach download-page: %v", err)
		}
		outFile := filepath.Join(t.TempDir(), "saved-report.txt")
		dlRes, err := pDl.Download(ctx, "#dl-link", outFile, 10*time.Second)
		sDownload.samples = append(sDownload.samples, float64(time.Since(t2).Milliseconds()))
		if err != nil {
			t.Fatalf("download failed: %v", err)
		}
		raw, err := os.ReadFile(dlRes.Path)
		if err != nil || !strings.Contains(string(raw), "fennec-download-payload-ok") {
			t.Fatalf("downloaded content mismatch: %q err=%v", raw, err)
		}
		sDownload.ok = 1
		pDl.Close()
		_ = CloseTabCDP(ctx, ep, tidDl)
	}

	// 6. Multi-tab background screenshot (with foreground human tab preserved)
	sBgShot := addStat("6a.bg_tab_screenshot_ms")
	{
		fgTid, err := OpenTabCDP(ctx, ep, srv.URL+"/human", false)
		if err != nil {
			t.Fatalf("open fg: %v", err)
		}
		bgTid, err := OpenTabCDP(ctx, ep, srv.URL+"/spa", true)
		if err != nil {
			t.Fatalf("open bg: %v", err)
		}
		pBg, err := AttachPage(ctx, ep, bgTid)
		if err != nil {
			t.Fatalf("attach bg: %v", err)
		}
		_ = pBg.WaitReady(ctx, WaitOptions{Timeout: 5 * time.Second, IdleMs: 50, Selector: "#cta"})
		for i := 0; i < 5; i++ {
			t1 := time.Now()
			sBgShot.total++
			data, err := pBg.Screenshot(ctx, ScreenshotOptions{Format: "jpeg", Quality: 75})
			sBgShot.samples = append(sBgShot.samples, float64(time.Since(t1).Milliseconds()))
			if err != nil || len(data) == 0 {
				t.Errorf("bg screenshot %d failed: %v", i, err)
			} else {
				sBgShot.ok++
			}
		}
		pBg.Close()
		_ = CloseTabCDP(ctx, ep, bgTid)
		_ = CloseTabCDP(ctx, ep, fgTid)
	}

	// 7. Desktop RFB screenshot & keyboard/mouse actions (5 iterations)
	sDesktop := addStat("7.desktop_rfb_shot_ms")
	for i := 0; i < 5; i++ {
		t1 := time.Now()
		sDesktop.total++
		data, w, h, err := DesktopScreenshot(ctx, ep.VNCSock, "jpeg", 75)
		sDesktop.samples = append(sDesktop.samples, float64(time.Since(t1).Milliseconds()))
		if err != nil || len(data) == 0 || w != 1280 || h != 720 {
			t.Fatalf("desktop screenshot: err=%v len=%d %dx%d", err, len(data), w, h)
		}
		sDesktop.ok++
	}
	if err := DesktopClick(ctx, ep.VNCSock, 640, 360, "left"); err != nil {
		t.Fatalf("DesktopClick: %v", err)
	}
	if err := DesktopKey(ctx, ep.VNCSock, "Escape"); err != nil {
		t.Fatalf("DesktopKey: %v", err)
	}
	// Verify CLI JSON round-trip on an isolated command call (no service restart)
	var cliOut bytes.Buffer
	if err := runDesktopCommand(ctx, ep, []string{"key", "Escape"}, &cliOut); err != nil {
		t.Fatalf("runDesktopCommand key: %v", err)
	}

	fmt.Println("\n=== OPTIMIZED CLOUD COMPUTER-USE / BROWSER-USE BENCHMARK ===")
	fmt.Printf("%-28s %8s %8s %8s %8s  %s\n", "Metric", "OK/Tot", "p50(ms)", "p95(ms)", "max(ms)", "Notes")
	for _, s := range stats {
		fmt.Printf("%-28s %3d/%-4d %8.1f %8.1f %8.1f  %s\n",
			s.name, s.ok, s.total, benchPct(s.samples, 50), benchPct(s.samples, 95), benchPct(s.samples, 100), s.note)
	}
}

func newComputerUseTestServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if r.Method == "POST" {
				http.SetCookie(w, &http.Cookie{
					Name:     "bench_sid",
					Value:    "tok_fen712_valid",
					Path:     "/",
					MaxAge:   86400,
					HttpOnly: true,
					SameSite: http.SameSiteLaxMode,
				})
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, `<!doctype html><html><head><title>Signed In</title></head><body>
<script>localStorage.setItem("bench_user", "alice"); location.replace("/protected");</script>
</body></html>`)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><head><title>Login</title></head><body>
<form id="login-form" method="POST" action="/login">
  <input id="email" name="email" type="email" />
  <input id="pass" name="pass" type="password" />
  <button id="submit" type="submit">Sign In</button>
</form></body></html>`)
		case "/protected":
			c, err := r.Cookie("bench_sid")
			if err != nil || c.Value != "tok_fen712_valid" {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><head><title>Dashboard</title></head><body>
<h1 id="welcome">Welcome Alice</h1>
<div id="ls-user"></div>
<script>document.getElementById("ls-user").textContent = localStorage.getItem("bench_user") || "";</script>
</body></html>`)
		case "/spa":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><head><title>SPA</title></head><body>
<div id="root">Loading...</div>
<script>
setTimeout(function() {
  document.getElementById("root").innerHTML = '<main id="app-ready"><h1>Hydrated App</h1><button id="cta">Continue</button></main>';
}, 250);
</script></body></html>`)
		case "/form":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><head><title>Form</title></head><body>
<canvas id="bg" width="900" height="400"></canvas>
<form id="f">
  <input id="name" type="text" placeholder="Name" />
  <select id="role"><option value="">Choose</option><option value="eng">Engineer</option><option value="pm">PM</option></select>
  <label><input id="agree" type="checkbox" /> Agree</label>
  <div id="actions"></div>
  <div id="result"></div>
</form>
<script>
(function(){
  var cv = document.getElementById("bg").getContext("2d");
  var g = cv.createLinearGradient(0, 0, 900, 400);
  g.addColorStop(0, "#1e3a8a"); g.addColorStop(0.5, "#059669"); g.addColorStop(1, "#d97706");
  cv.fillStyle = g; cv.fillRect(0, 0, 900, 400);
  for (var i = 0; i < 400; i++) {
    cv.fillStyle = "hsl(" + ((i*37)%360) + ",70%,55%)";
    cv.fillRect((i*73)%880, (i*41)%380, 24, 24);
  }
})();
function check() {
  var ok = document.getElementById("name").value.trim() !== "" &&
           document.getElementById("role").value !== "" &&
           document.getElementById("agree").checked;
  if (ok && !document.getElementById("save-btn")) {
    setTimeout(function() {
      if (!document.getElementById("save-btn")) {
        var b = document.createElement("button");
        b.id = "save-btn";
        b.type = "button";
        b.textContent = "Save";
        b.onclick = function() {
          document.getElementById("result").textContent = "SAVED:" + document.getElementById("name").value + ":" + document.getElementById("role").value;
        };
        document.getElementById("actions").appendChild(b);
      }
    }, 150);
  }
}
document.getElementById("name").addEventListener("input", check);
document.getElementById("role").addEventListener("change", check);
document.getElementById("agree").addEventListener("change", check);
</script></body></html>`)
		case "/upload":
			if r.Method == "POST" {
				if err := r.ParseMultipartForm(4 << 20); err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				f, hdr, err := r.FormFile("doc")
				if err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				defer f.Close()
				data, _ := io.ReadAll(f)
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprintf(w, `<!doctype html><html><body><div id="uploaded">%s:%d</div></body></html>`, hdr.Filename, len(data))
				return
			}
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><head><title>Upload</title></head><body>
<form id="uform" method="POST" action="/upload" enctype="multipart/form-data">
  <input id="file-input" name="doc" type="file" />
  <button id="upload-btn" type="submit">Upload</button>
</form></body></html>`)
		case "/download":
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", `attachment; filename="bench-report.txt"`)
			fmt.Fprint(w, "fennec-download-payload-ok\n")
		case "/download-page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><head><title>Download</title></head><body>
<a id="dl-link" href="/download">Download Report</a>
</body></html>`)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprintf(w, `<!doctype html><html><head><title>Home</title></head><body><h1 id="title">Bench Page %s</h1></body></html>`, r.URL.Path)
		}
	}))
}

func benchPct(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := append([]float64(nil), vals...)
	sort.Float64s(cp)
	idx := int(float64(len(cp)-1) * p / 100.0)
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func avgInt(vals []int) int {
	if len(vals) == 0 {
		return 0
	}
	sum := 0
	for _, v := range vals {
		sum += v
	}
	return sum / len(vals)
}
