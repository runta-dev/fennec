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
