package updater

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDownloadMetricsSingleResumeAndCache(t *testing.T) {
	data, sum := parallelPayload(8192)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	for _, have := range []int{0, 1024, len(data)} {
		dest := filepath.Join(t.TempDir(), "a.zip")
		if have > 0 {
			if err := os.WriteFile(dest, data[:have], 0600); err != nil {
				t.Fatal(err)
			}
		}
		m := &downloadMetrics{}
		err := downloadVerifiedAsset(context.Background(), srv.Client().Transport, Asset{Name: "a.zip", URL: srv.URL, Size: int64(len(data)), SHA256: sum}, dest, progressOptions{metrics: m})
		if err != nil {
			t.Fatal(err)
		}
		parts := 1
		if have == len(data) {
			parts = 0
		}
		if m.method != "single" || m.parts != parts || m.bytes.Load() != int64(len(data)-have) || m.size != int64(len(data)) || !m.active.IsZero() {
			t.Fatalf("have=%d: %v", have, m.fields("verify"))
		}
	}
}

func TestDownloadMetricsInvalidProbeAndFailure(t *testing.T) {
	data, sum := parallelPayload(8192)
	for _, status := range []int{206, 416, 403} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Range") != "" {
					w.WriteHeader(status)
					return
				}
				w.Write(data)
			}))
			defer srv.Close()
			m := &downloadMetrics{}
			err := downloadVerifiedAsset(context.Background(), srv.Client().Transport, Asset{Name: "a.zip", URL: srv.URL, SHA256: sum}, filepath.Join(t.TempDir(), "a.zip"), progressOptions{metrics: m})
			if status == 403 {
				if err == nil || m.bytes.Load() != 0 {
					t.Fatalf("err=%v, fields=%v", err, m.fields("download"))
				}
				return
			}
			reason := "invalid_content_range"
			if status == 416 {
				reason = "range_unsatisfiable"
			}
			if err != nil || m.method != "fallback" || m.fallback != reason || m.bytes.Load() != int64(len(data)) {
				t.Fatalf("err=%v, fields=%v", err, m.fields("verify"))
			}
		})
	}
}

func TestDownloadMetricsClockStops(t *testing.T) {
	m := &downloadMetrics{}
	m.begin(123)
	m.active = time.Now().Add(-time.Second)
	m.stop()
	elapsed := m.elapsed
	if elapsed < time.Second || m.fields("verify")["download_ms"] != elapsed.Milliseconds() {
		t.Fatal("download clock did not stop")
	}
	m.begin(123)
	m.stop()
	if m.elapsed < elapsed {
		t.Fatal("attempt duration not accumulated")
	}
}

func TestDownloadMetricsSingleAfterParallelFailure(t *testing.T) {
	data, sum := parallelPayload(8192)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	m := &downloadMetrics{parallelFailed: true}
	err := downloadVerifiedAsset(context.Background(), srv.Client().Transport, Asset{Name: "a.zip", URL: srv.URL, Size: int64(len(data)), SHA256: sum}, filepath.Join(t.TempDir(), "a.zip"), progressOptions{metrics: m})
	if err != nil || m.method != "fallback" || m.fallback != "parallel_error" {
		t.Fatalf("err=%v fields=%v", err, m.fields("verify"))
	}
}
