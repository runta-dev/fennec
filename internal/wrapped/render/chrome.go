package render

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// chromeApps are the usual local Chrome or Chromium installs. Nothing is
// ever downloaded: without one, only the HTML is written.
var chromeApps = []string{
	"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
	"/Applications/Chromium.app/Contents/MacOS/Chromium",
}

// FindChrome returns override when set, else a local Chrome, or "".
func FindChrome(home, override string) string {
	if override != "" {
		return override
	}
	for _, app := range append(chromeApps, filepath.Join(home, chromeApps[0]), filepath.Join(home, chromeApps[1])) {
		if info, err := os.Stat(app); err == nil && !info.IsDir() {
			return app
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// Screenshot renders page (a card's HTML) to png with headless Chrome, in a
// throwaway profile with every host name unresolvable, so it cannot reach
// the network.
func Screenshot(chrome string, page []byte, png string) error {
	dir, err := os.MkdirTemp("", "fen-wrapped-chrome-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "card.html")
	if err = os.WriteFile(file, page, 0600); err != nil {
		return err
	}
	out, err := filepath.Abs(png)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, chrome, "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--disable-sync", "--disable-background-networking", "--disable-component-update", "--hide-scrollbars",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--host-resolver-rules=MAP * ~NOTFOUND", "--force-device-scale-factor=1",
		"--window-size=1080,1920", "--screenshot="+out, (&url.URL{Scheme: "file", Path: file}).String())
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("chrome screenshot failed: %v (%d bytes of output)", err, len(output))
	}
	if info, err := os.Stat(out); err != nil || info.Size() == 0 {
		return fmt.Errorf("chrome wrote no screenshot")
	}
	return nil
}
