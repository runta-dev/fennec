package preview

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/image/webp"
)

func TestSandboxArtifactHoverThenOpen(t *testing.T) {
	store, _ := fixture(t)
	mount := t.TempDir()
	if err := os.Mkdir(filepath.Join(mount, "data"), 0700); err != nil {
		t.Fatal(err)
	}
	name := "my report #2.html"
	source := filepath.Join(mount, "data", name)
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(source, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("<html><title>Reports &amp; charts</title><img src='chart.png'></html>")
	if err := os.WriteFile(filepath.Join(mount, "data", "chart.png"), []byte("chart"), 0600); err != nil {
		t.Fatal(err)
	}
	handler := store.handler(mount)
	var downloads atomic.Int32
	cache := &Cache{Root: t.TempDir(), Client: func(context.Context) (*http.Client, func(), error) {
		return &http.Client{Transport: cacheTransport(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/content") {
				downloads.Add(1)
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, r)
			return rr.Result(), nil
		})}, func() {}, nil
	}}
	resolve := func(hover bool) SandboxFile {
		t.Helper()
		meta, err := cache.ResolveSandbox(t.Context(), "amber-cedar", "/mnt/data/"+name, hover)
		if err != nil || meta.Kind != "web" || meta.Name != name {
			t.Fatalf("resolve: %+v, %v", meta, err)
		}
		return meta
	}
	first := resolve(true)
	if _, err := cache.Request(t.Context(), "amber-cedar", first.Ref, false); err != nil {
		t.Fatal(err)
	}
	state := awaitCache(t, cache, first.Ref)
	if !state.Ready || first.Text != "Reports & charts" {
		t.Fatal(state)
	}
	if thumb := QuickLook(t.Context(), state); len(thumb) > 0 {
		if _, err := webp.DecodeConfig(bytes.NewReader(thumb)); err != nil {
			t.Fatal(err)
		}
		t.Log("Quick Look generated the HTML thumbnail")
	}
	content, err := os.ReadFile(state.Path)
	if err != nil || !bytes.Contains(content, []byte("data:image/png;base64,")) || !bytes.Contains(content, []byte("Content-Security-Policy")) {
		t.Fatalf("incomplete page %q, %v", content, err)
	}
	opened := awaitCache(t, cache, resolve(false).Ref)
	if first.Ref != opened.Metadata.Ref || opened.Path != state.Path || downloads.Load() != 1 {
		t.Fatalf("did not reuse verified content: %+v", opened)
	}
	write("<html><title>Revised</title></html>")
	if resolve(false).Ref == first.Ref {
		t.Fatal("stale snapshot after regeneration")
	}
}

func TestSandboxRootAndWorkspaceAreConfined(t *testing.T) {
	store, workspace := fixture(t)
	mount := t.TempDir()
	data := filepath.Join(mount, "data")
	if err := os.Mkdir(data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspace, "notes.txt"), []byte("notes"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(workspace, filepath.Join(data, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"/etc/passwd", "/mnt/data", "/mnt/data/../secret", "/mnt/data//notes", "/mnt/data/escape/notes.txt", "/mnt/data/nul\x00", "/mnt/data/bad\n", filepath.Join(store.Home, ".fen/other-user/notes.txt")} {
		if _, err := store.sandbox(mount, "amber-cedar", bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := store.sandbox(mount, "amber-cedar", filepath.Join(workspace, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	if err := os.Symlink(workspace, filepath.Join(fake, "data")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.sandbox(fake, "amber-cedar", "/mnt/data/notes.txt"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSandboxThumbnailBounds(t *testing.T) {
	store, workspace := fixture(t)
	path := filepath.Join(workspace, "test.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	original := image.NewNRGBA(image.Rect(0, 0, 960, 480))
	for y := range 480 {
		for x := range 960 {
			original.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 120, A: 127})
		}
	}
	if err := png.Encode(f, original); err != nil {
		t.Fatal(err)
	}
	f.Close()
	var downloads atomic.Int32
	cache := &Cache{Root: t.TempDir(), Client: func(context.Context) (*http.Client, func(), error) {
		return &http.Client{Transport: cacheTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost {
				downloads.Add(1)
			}
			return newCacheResponse(store, r), nil
		})}, func() {}, nil
	}}
	resolve := func(hover bool) SandboxFile {
		t.Helper()
		state, err := cache.ResolveSandbox(t.Context(), "amber-cedar", path, hover)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	if len(resolve(false).WebP) != 0 {
		t.Fatal("plain click requested a thumbnail")
	}
	preview := resolve(true)
	cfg, err := webp.DecodeConfig(bytes.NewReader(preview.WebP))
	if err != nil || cfg.Width != 640 || cfg.Height != 320 {
		t.Fatal(cfg, err)
	}
	decoded, err := webp.Decode(bytes.NewReader(preview.WebP))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, alpha := decoded.At(16, 16).RGBA(); alpha != 127*257 {
		t.Fatal("lost transparency", alpha)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if downloads.Load() != 0 {
		t.Fatal("hover fetched original file")
	}
	opened := awaitCache(t, cache, resolve(false).Ref)
	cached, err := os.ReadFile(opened.Path)
	if err != nil || !bytes.Equal(content, cached) {
		t.Fatal("opened image differs from original", err)
	}
	if err := os.WriteFile(path, []byte("one\x1b\ntwo"), 0600); err != nil {
		t.Fatal(err)
	}

	if got := resolve(true).Text; got != "one\ntwo" {
		t.Fatal(got)
	}
}
