package preview

import (
	"context"
	"fmt"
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

func TestCacheResumesLargeInterruptedDownload(t *testing.T) {
	for _, invalid := range []string{"", "range", "etag", "ignored"} {
		t.Run("response_"+invalid, func(t *testing.T) {
			store, workspace := fixture(t)
			content := strings.Repeat("large preview document\n", 60003)[:1260059]
			if err := os.WriteFile(filepath.Join(workspace, "large.txt"), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			metadata, err := store.Register("amber-cedar", "large.txt", "Large document")
			if err != nil {
				t.Fatal(err)
			}
			var downloads atomic.Int32
			cache := &Cache{Root: t.TempDir(), Client: func(context.Context) (*http.Client, func(), error) {
				return &http.Client{Transport: cacheTransport(func(request *http.Request) (*http.Response, error) {
					response := newCacheResponse(store, request)
					if !strings.HasSuffix(request.URL.Path, "/content") {
						return response, nil
					}
					if request.Header.Get("If-Match") != `"`+metadata.SHA256+`"` {
						t.Error("download is not bound to its immutable hash")
					}
					if downloads.Add(1) == 1 {
						response.Body.Close()
						response.Body = io.NopCloser(strings.NewReader(content[:214016]))
					} else {
						if request.Header.Get("Range") != "bytes=214016-" {
							t.Error("download restarted instead of resuming", request.Header.Get("Range"))
						}
						switch invalid {
						case "range":
							response.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", metadata.Size-1, metadata.Size))
						case "etag":
							response.Header.Set("ETag", `"changed"`)
						case "ignored":
							response.StatusCode = http.StatusOK
						}
					}
					return response, nil
				})}, func() {}, nil
			}}
			state := awaitCache(t, cache, metadata.Ref)
			if downloads.Load() != 2 {
				t.Fatal("unexpected transfer count", downloads.Load())
			}
			if invalid != "" {
				if !state.Failed || state.Failure != "invalid_response" {
					t.Fatal("accepted invalid resume response", state)
				}
				if _, err := os.Stat(cache.contentPath(metadata)); !os.IsNotExist(err) {
					t.Fatal("published invalid content", err)
				}
				return
			}
			if !state.Ready || state.Received != metadata.Size {
				t.Fatal(state)
			}
			data, err := os.ReadFile(state.Path)
			if err != nil || string(data) != content {
				t.Fatal("resumed content differs", err)
			}
			cache = &Cache{Root: cache.Root, Client: func(context.Context) (*http.Client, func(), error) {
				return nil, nil, fmt.Errorf("offline")
			}}
			warm := awaitCache(t, cache, metadata.Ref)
			if !warm.Ready || warm.Path != state.Path {
				t.Fatal("offline reopening failed", warm)
			}
		})
	}
}

func TestPreviewWriteDeadlineTracksProgress(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		content := previewContentWriter{ResponseWriter: writer, idle: time.Second}
		for range 5 {
			time.Sleep(50 * time.Millisecond)
			if _, err := content.Write([]byte("part\n")); err != nil {
				return
			}
			writer.(http.Flusher).Flush()
		}
	}))
	server.Config.WriteTimeout = 100 * time.Millisecond
	server.Start()
	defer server.Close()
	response, err := server.Client().Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != strings.Repeat("part\n", 5) {
		t.Fatal("active response hit the absolute server deadline", string(data), err)
	}
}
