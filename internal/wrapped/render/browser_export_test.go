package render

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/wrapped"
)

func TestBrowserExports(t *testing.T) {
	chrome := chromeForTest(t)
	if path := chromeOnPath(os.Getenv("HOME"), "google-chrome"); path != "" {
		chrome = path
	}
	script, err := os.ReadFile("testdata/export.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		write func(wrapped.Report, string, string, string, io.Writer) error
	}{{"Desktop", WriteDesktop}, {"CLI", Write}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var log bytes.Buffer
			if err := tc.write(report(t), dir, chrome, "", &log); err != nil {
				t.Fatal(err)
			}
			page := filepath.Join(dir, "index.html")
			if tc.name == "Desktop" {
				deck, err := os.ReadFile(page)
				if err != nil {
					t.Fatal(err)
				}
				js, err := assets.ReadFile("assets/story.js")
				if err != nil {
					t.Fatal(err)
				}
				stale := bytes.Replace(deck, js, []byte("/* old inline story */"), 1)
				if bytes.Equal(deck, stale) {
					t.Fatal("missing inline story")
				}
				if err := os.WriteFile(page, stale, 0600); err != nil {
					t.Fatal(err)
				}
				if err := RefreshStory(page); err != nil {
					t.Fatal(err)
				}
				restored, err := os.ReadFile(page)
				if err != nil || !bytes.Equal(restored, deck) {
					t.Fatal("refresh did not restore the original deck", err)
				}
			}
			b, err := startChrome(chrome)
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			// Decoding every ZIP member can outlast the CDP startup deadline on CI.
			_ = b.setDeadline(time.Minute * 2)
			if err := b.navigateFile(page); err != nil {
				t.Fatal(err)
			}
			var result struct{ Result struct{ Value string } }
			if err := b.call("Runtime.evaluate", map[string]any{"expression": string(script), "awaitPromise": true, "returnByValue": true}, &result, nil); err != nil {
				t.Fatal(err)
			}
			if result.Result.Value != "ok" {
				t.Fatalf("%s\n%s", result.Result.Value, log.String())
			}
		})
	}
}
