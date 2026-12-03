//go:build linux

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fennec/internal/computer"
)

// computerUseBench measures cloud-local browser-use and desktop-use operations
// against an isolated temporary browser profile (never touching the user's
// production profile).
func computerUseBench(args []string) error {
	fs := flag.NewFlagSet("computer-use", flag.ExitOnError)
	out := fs.String("out", "", "results JSON to write")
	source := fs.String("source", "", "source commit")
	count := fs.Int("count", 5, "samples per repeated operation")
	fs.Parse(args)
	if *out == "" {
		return fmt.Errorf("-out is required")
	}

	profileDir, cleanupProfile, err := makeBenchProfileDir()
	if err != nil {
		return err
	}
	defer cleanupProfile()
	os.Setenv("FENNEC_COMPUTER_PROFILE", profileDir)

	srv := newComputerUseBenchServer()
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	sess, err := computer.Start(ctx, srv.URL+"/home")
	if err != nil {
		return fmt.Errorf("computer start: %w", err)
	}
	defer func() {
		sess.Close()
		os.RemoveAll(sess.Root)
	}()
	ep, err := sess.WaitCDP(ctx)
	if err != nil {
		return fmt.Errorf("computer wait cdp: %w", err)
	}

	samples := map[string][]float64{}
	var failure error

	// 1. Open tab + SPA readiness
	for i := 0; i < *count && failure == nil; i++ {
		t0 := time.Now()
		tid, err := computer.OpenTabCDP(ctx, ep, srv.URL+"/spa", true)
		if err != nil {
			failure = fmt.Errorf("open tab: %w", err)
			break
		}
		samples["computer_use.open_tab_ms"] = append(samples["computer_use.open_tab_ms"], msSince(t0))

		t1 := time.Now()
		page, err := computer.AttachPage(ctx, ep, tid)
		if err != nil {
			failure = fmt.Errorf("attach spa: %w", err)
			_ = computer.CloseTabCDP(ctx, ep, tid)
			break
		}
		if err := page.WaitReady(ctx, computer.WaitOptions{Timeout: 5 * time.Second, IdleMs: 100, Selector: "#cta"}); err != nil {
			failure = fmt.Errorf("spa wait ready: %w", err)
		} else {
			samples["computer_use.spa_ready_ms"] = append(samples["computer_use.spa_ready_ms"], msSince(t1))
		}
		page.Close()
		_ = computer.CloseTabCDP(ctx, ep, tid)
	}

	// 2. Snapshot + resilient form action + rich-page JPEG screenshot
	for i := 0; i < *count && failure == nil; i++ {
		tid, err := computer.OpenTabCDP(ctx, ep, srv.URL+"/form", false)
		if err != nil {
			failure = fmt.Errorf("open form: %w", err)
			break
		}
		page, err := computer.AttachPage(ctx, ep, tid)
		if err != nil {
			failure = fmt.Errorf("attach form: %w", err)
			_ = computer.CloseTabCDP(ctx, ep, tid)
			break
		}
		if err := page.WaitReady(ctx, computer.WaitOptions{Timeout: 5 * time.Second, IdleMs: 50, Selector: "#name"}); err != nil {
			failure = fmt.Errorf("form wait: %w", err)
		} else {
			tSnap := time.Now()
			if snap, err := page.Snapshot(ctx); err != nil || len(snap.Elements) < 3 {
				failure = fmt.Errorf("snapshot: %v", err)
			} else {
				samples["computer_use.snapshot_ms"] = append(samples["computer_use.snapshot_ms"], msSince(tSnap))
			}

			if failure == nil {
				tForm := time.Now()
				if err := page.Fill(ctx, "@e1", "Bob", 3*time.Second); err != nil {
					failure = fmt.Errorf("fill: %w", err)
				} else if err := page.Select(ctx, "#role", "eng", 3*time.Second); err != nil {
					failure = fmt.Errorf("select: %w", err)
				} else if err := page.Click(ctx, "#agree", 3*time.Second); err != nil {
					failure = fmt.Errorf("click agree: %w", err)
				} else if err := page.Click(ctx, "#save-btn", 3*time.Second); err != nil {
					failure = fmt.Errorf("click delayed save: %w", err)
				} else if v, _ := page.Eval(ctx, `document.getElementById('result').textContent`); v != "SAVED:Bob:eng" {
					failure = fmt.Errorf("form result=%v", v)
				} else {
					samples["computer_use.form_action_ms"] = append(samples["computer_use.form_action_ms"], msSince(tForm))
				}
			}

			if failure == nil {
				tShot := time.Now()
				if data, err := page.Screenshot(ctx, computer.ScreenshotOptions{Format: "jpeg", Quality: 75}); err != nil || len(data) == 0 {
					failure = fmt.Errorf("screenshot: %v", err)
				} else {
					samples["computer_use.screenshot_ms"] = append(samples["computer_use.screenshot_ms"], msSince(tShot))
				}
			}
		}
		page.Close()
		_ = computer.CloseTabCDP(ctx, ep, tid)
	}

	// 3. Background tab screenshot without stealing human focus
	if failure == nil {
		fgTid, err := computer.OpenTabCDP(ctx, ep, srv.URL+"/home", false)
		if err != nil {
			failure = fmt.Errorf("open fg: %w", err)
		} else {
			bgTid, err := computer.OpenTabCDP(ctx, ep, srv.URL+"/spa", true)
			if err != nil {
				failure = fmt.Errorf("open bg: %w", err)
			} else {
				pBg, err := computer.AttachPage(ctx, ep, bgTid)
				if err != nil {
					failure = fmt.Errorf("attach bg: %w", err)
				} else {
					_ = pBg.WaitReady(ctx, computer.WaitOptions{Timeout: 5 * time.Second, IdleMs: 50, Selector: "#cta"})
					for i := 0; i < *count && failure == nil; i++ {
						tBg := time.Now()
						if data, err := pBg.Screenshot(ctx, computer.ScreenshotOptions{Format: "jpeg", Quality: 75}); err != nil || len(data) == 0 {
							failure = fmt.Errorf("bg screenshot: %v", err)
						} else {
							samples["computer_use.bg_screenshot_ms"] = append(samples["computer_use.bg_screenshot_ms"], msSince(tBg))
						}
					}
					pBg.Close()
				}
				_ = computer.CloseTabCDP(ctx, ep, bgTid)
			}
			_ = computer.CloseTabCDP(ctx, ep, fgTid)
		}
	}

	// 4. Staged upload + managed download round-trip
	if failure == nil {
		tmpDir, err := os.MkdirTemp("", "perf-guard-xfer-*")
		if err != nil {
			failure = err
		} else {
			defer os.RemoveAll(tmpDir)
			srcFile := filepath.Join(tmpDir, "upload.txt")
			_ = os.WriteFile(srcFile, []byte("perf-guard-upload-payload"), 0600)
			tXfer := time.Now()
			tidUp, err := computer.OpenTabCDP(ctx, ep, srv.URL+"/upload", true)
			if err != nil {
				failure = fmt.Errorf("open upload: %w", err)
			} else {
				pUp, err := computer.AttachPage(ctx, ep, tidUp)
				if err != nil {
					failure = fmt.Errorf("attach upload: %w", err)
				} else {
					if err := pUp.Upload(ctx, "#file-input", []string{srcFile}, 5*time.Second); err != nil {
						failure = fmt.Errorf("upload: %w", err)
					} else if err := pUp.Click(ctx, "#upload-btn", 5*time.Second); err != nil {
						failure = fmt.Errorf("click upload: %w", err)
					} else if err := pUp.WaitReady(ctx, computer.WaitOptions{Timeout: 5 * time.Second, IdleMs: 50, Selector: "#uploaded"}); err != nil {
						failure = fmt.Errorf("wait uploaded: %w", err)
					}
					pUp.Close()
				}
				_ = computer.CloseTabCDP(ctx, ep, tidUp)
			}
			if failure == nil {
				tidDl, err := computer.OpenTabCDP(ctx, ep, srv.URL+"/download-page", true)
				if err != nil {
					failure = fmt.Errorf("open download: %w", err)
				} else {
					pDl, err := computer.AttachPage(ctx, ep, tidDl)
					if err != nil {
						failure = fmt.Errorf("attach download: %w", err)
					} else {
						outFile := filepath.Join(tmpDir, "downloaded.txt")
						if res, err := pDl.Download(ctx, "#dl-link", outFile, 10*time.Second); err != nil {
							failure = fmt.Errorf("download: %w", err)
						} else if raw, err := os.ReadFile(res.Path); err != nil || !strings.Contains(string(raw), "fennec-download-payload-ok") {
							failure = fmt.Errorf("download verify: %v", err)
						}
						pDl.Close()
					}
					_ = computer.CloseTabCDP(ctx, ep, tidDl)
				}
			}
			if failure == nil {
				samples["computer_use.file_transfer_ms"] = append(samples["computer_use.file_transfer_ms"], msSince(tXfer))
			}
		}
	}

	// 5. Desktop RFB screenshot (1280x720 JPEG)
	for i := 0; i < *count && failure == nil; i++ {
		tRFB := time.Now()
		if data, w, h, err := computer.DesktopScreenshot(ctx, ep.VNCSock, "jpeg", 75); err != nil || len(data) == 0 || w != 1280 || h != 720 {
			failure = fmt.Errorf("desktop rfb: err=%v %dx%d", err, w, h)
		} else {
			samples["computer_use.desktop_rfb_ms"] = append(samples["computer_use.desktop_rfb_ms"], msSince(tRFB))
		}
	}

	var extra map[string]any
	if failure != nil {
		extra = map[string]any{"failure": failure.Error()}
	}
	return writeMetrics(*out, "computer_use", *source, "cloud-local isolated browser profile (Xtigervnc + Chrome + CDP + RFB, no WAN)", samples, extra)
}

func msSince(t time.Time) float64 {
	return float64(time.Since(t).Microseconds()) / 1000.0
}

func makeBenchProfileDir() (string, func(), error) {
	dir, err := os.MkdirTemp("", "fennec-perf-profile-*")
	if err != nil {
		return "", func() {}, err
	}
	if os.Geteuid() == 0 {
		acct, err := user.Lookup("fennec-browser")
		if err != nil {
			acct, err = user.Lookup("runta")
		}
		if err == nil {
			uid, _ := strconv.Atoi(acct.Uid)
			gid, _ := strconv.Atoi(acct.Gid)
			_ = os.Chown(dir, uid, gid)
			_ = os.Chmod(dir, 0700)
		}
	}
	return dir, func() { os.RemoveAll(dir) }, nil
}

func newComputerUseBenchServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/spa":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><body><div id="root">Loading...</div><script>setTimeout(function(){document.getElementById("root").innerHTML='<button id="cta">Continue</button>';},250);</script></body></html>`)
		case "/form":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><body>
<canvas id="bg" width="900" height="400"></canvas>
<form id="f"><input id="name" type="text"/><select id="role"><option value="">Choose</option><option value="eng">Engineer</option></select><input id="agree" type="checkbox"/><div id="actions"></div><div id="result"></div></form>
<script>
(function(){var cv=document.getElementById("bg").getContext("2d");var g=cv.createLinearGradient(0,0,900,400);g.addColorStop(0,"#1e3a8a");g.addColorStop(1,"#d97706");cv.fillStyle=g;cv.fillRect(0,0,900,400);for(var i=0;i<300;i++){cv.fillStyle="hsl("+((i*37)%360)+",70%,55%)";cv.fillRect((i*73)%880,(i*41)%380,24,24);}})();
function check(){if(document.getElementById("name").value&&document.getElementById("role").value&&document.getElementById("agree").checked&&!document.getElementById("save-btn")){setTimeout(function(){if(!document.getElementById("save-btn")){var b=document.createElement("button");b.id="save-btn";b.type="button";b.textContent="Save";b.onclick=function(){document.getElementById("result").textContent="SAVED:"+document.getElementById("name").value+":"+document.getElementById("role").value;};document.getElementById("actions").appendChild(b);}},150);}}
document.getElementById("name").addEventListener("input",check);document.getElementById("role").addEventListener("change",check);document.getElementById("agree").addEventListener("change",check);
</script></body></html>`)
		case "/upload":
			if r.Method == "POST" {
				_ = r.ParseMultipartForm(4 << 20)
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
			fmt.Fprint(w, `<!doctype html><html><body><form method="POST" action="/upload" enctype="multipart/form-data"><input id="file-input" name="doc" type="file"/><button id="upload-btn" type="submit">Upload</button></form></body></html>`)
		case "/download":
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", `attachment; filename="bench-report.txt"`)
			fmt.Fprint(w, "fennec-download-payload-ok\n")
		case "/download-page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><body><a id="dl-link" href="/download">Download</a></body></html>`)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><html><body><h1>Home</h1></body></html>`)
		}
	}))
}
