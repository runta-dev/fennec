package preview

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type cacheTransport func(*http.Request) (*http.Response, error)

func (transport cacheTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func newCacheResponse(store Store, request *http.Request) *http.Response {
	recorder := httptest.NewRecorder()
	store.Handler().ServeHTTP(recorder, request)
	return recorder.Result()
}

func awaitCache(t *testing.T, cache *Cache, ref string) CachedPreview {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		state, err := cache.Request(context.Background(), "amber-cedar", ref, true)
		if err != nil {
			t.Fatal(err)
		}
		if state.Ready || state.Failed {
			return state
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("cache never completed")
	return CachedPreview{}
}

func TestCacheSurvivesRestartWithoutNetwork(t *testing.T) {
	store, workspace := fixture(t)
	if err := os.WriteFile(filepath.Join(workspace, "chart.txt"), []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	metadata, err := store.Register("amber-cedar", "chart.txt", "Report")
	if err != nil {
		t.Fatal(err)
	}
	var downloads atomic.Int32
	cache := &Cache{Root: t.TempDir(), Client: func(context.Context) (*http.Client, func(), error) {
		return &http.Client{Transport: cacheTransport(func(request *http.Request) (*http.Response, error) {
			if strings.HasSuffix(request.URL.Path, "/content") {
				downloads.Add(1)
			}
			recorder := newCacheResponse(store, request)
			return recorder, nil
		})}, func() {}, nil
	}}
	first := awaitCache(t, cache, metadata.Ref)
	if !first.Ready || first.Received != 6 {
		t.Fatal(first)
	}
	cache = &Cache{Root: cache.Root, Client: func(context.Context) (*http.Client, func(), error) {
		t.Error("warm cache attempted network")
		return nil, nil, ErrInvalid
	}}
	second := awaitCache(t, cache, metadata.Ref)
	if !second.Ready || second.Path != first.Path || downloads.Load() != 1 {
		t.Fatal(second, downloads.Load())
	}
	data, err := os.ReadFile(second.Path)
	if err != nil || string(data) != "report" {
		t.Fatal(string(data), err)
	}
}

func TestCacheRejectsCorruptContent(t *testing.T) {
	store, workspace := fixture(t)
	if err := os.WriteFile(filepath.Join(workspace, "chart.txt"), []byte("report"), 0600); err != nil {
		t.Fatal(err)
	}
	metadata, err := store.Register("amber-cedar", "chart.txt", "Report")
	if err != nil {
		t.Fatal(err)
	}
	cache := &Cache{Root: t.TempDir(), Client: func(context.Context) (*http.Client, func(), error) {
		return &http.Client{Transport: cacheTransport(func(request *http.Request) (*http.Response, error) {
			response := newCacheResponse(store, request)
			if strings.HasSuffix(request.URL.Path, "/content") {
				response.Body.Close()
				response.Body = io.NopCloser(strings.NewReader("broken"))
			}
			return response, nil
		})}, func() {}, nil
	}}
	state := awaitCache(t, cache, metadata.Ref)
	if !state.Failed || state.Ready {
		t.Fatal(state)
	}
	if _, err := os.Stat(cache.contentPath(metadata)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestCachePrunesOldContentButKeepsActiveDownloads(t *testing.T) {
	cache := &Cache{Root: t.TempDir(), jobs: map[string]*cacheJob{"active": {state: CachedPreview{Metadata: Metadata{SHA256: "active"}}}}}
	for index, name := range []string{"old", "active", "new"} {
		directory := filepath.Join(cache.Root, name)
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, "content"), []byte("12345"), 0600); err != nil {
			t.Fatal(err)
		}
		used := time.Now().Add(time.Duration(index-3) * time.Hour)
		if err := os.Chtimes(directory, used, used); err != nil {
			t.Fatal(err)
		}
	}
	cache.pruneToLimit("new", 10)
	if _, err := os.Stat(filepath.Join(cache.Root, "old")); !os.IsNotExist(err) {
		t.Fatal("old cache remains", err)
	}
	for _, name := range []string{"active", "new"} {
		if _, err := os.Stat(filepath.Join(cache.Root, name)); err != nil {
			t.Fatal(name, err)
		}
	}
}

func TestPageEmbedsStylesheetImagesOffline(t *testing.T) {
	store, workspace := fixture(t)
	for name, body := range map[string]string{"index.html": `<link rel="stylesheet" href="style.css"><h1>Report</h1>`, "style.css": `body { background: url("image.png") }`, "image.png": "image bytes"} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	metadata, err := store.Register("amber-cedar", "index.html", "Report")
	if err != nil {
		t.Fatal(err)
	}
	file, _, err := store.Open("amber-cedar", metadata.Ref)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "connect-src 'none'") || !strings.Contains(string(data), `href="data:text/css`) {
		t.Fatal(string(data))
	}
	css := inlineCSS(mustWorkspace(t, store), "style.css", []byte(`body { background: url("image.png") }`), 0)
	if !strings.Contains(string(css), "data:image/png;base64,") {
		t.Fatal(string(css))
	}
}

func mustWorkspace(t *testing.T, store Store) *os.Root {
	t.Helper()
	root, err := store.workspace("amber-cedar")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}
