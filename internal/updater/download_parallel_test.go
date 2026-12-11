package updater

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Payloads exceed the real threshold: other tests run in parallel, so the
// package settings are never changed here.
const bigPayload = 17 << 20

func parallelPayload(n int) ([]byte, string) {
	data := make([]byte, n)
	rand.New(rand.NewSource(1250)).Read(data)
	sum := sha256.Sum256(data)
	return data, hex.EncodeToString(sum[:])
}

func TestParallelDownloadUsesRanges(t *testing.T) {
	data, sum := parallelPayload(bigPayload + 3)
	var ranged atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			ranged.Add(1)
		}
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "a.zip")
	var last, lastTotal int64
	metrics := &downloadMetrics{}
	opts := progressOptions{metrics: metrics, onProgress: func(done, total int64) { last, lastTotal = done, total }}
	asset := Asset{Name: "a.zip", URL: srv.URL, SHA256: sum}
	if err := downloadVerifiedAsset(context.Background(), srv.Client().Transport, asset, dest, opts); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded bytes differ")
	}
	if metrics.method != "parallel" || metrics.parts != 4 || metrics.bytes.Load() != int64(len(data))+1 || metrics.size != int64(len(data)) {
		t.Fatalf("metrics: %v", metrics.fields("verify"))
	}
	if n := ranged.Load(); n != 5 { // probe + 4 ranges
		t.Fatalf("ranged requests = %d, want 5", n)
	}
	if last != int64(len(data)) || lastTotal != int64(len(data)) {
		t.Fatalf("progress = %d/%d", last, lastTotal)
	}
	for i := 0; i < 4; i++ {
		if _, err := os.Stat(partPath(dest, i)); err == nil {
			t.Fatalf("part %d left behind", i)
		}
	}
}

func TestParallelDownloadResumesDroppedRange(t *testing.T) {
	data, sum := parallelPayload(bigPayload)
	total := int64(len(data))
	start, end := total*2/4, total*3/4-1
	cut := start + 5000
	full := fmt.Sprintf("bytes=%d-%d", start, end)
	var dropped atomic.Bool
	var resumedFrom atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rg := r.Header.Get("Range")
		// Cut range 2 after 5000 bytes, once.
		if rg == full && dropped.CompareAndSwap(false, true) {
			hj, _ := w.(http.Hijacker)
			conn, buf, _ := hj.Hijack()
			fmt.Fprintf(buf, "HTTP/1.1 206 Partial Content\r\nContent-Range: bytes %d-%d/%d\r\nContent-Length: %d\r\n\r\n", start, end, total, end-start+1)
			buf.Write(data[start:cut])
			buf.Flush()
			conn.Close()
			return
		}
		if strings.HasPrefix(rg, fmt.Sprintf("bytes=%d-", cut)) {
			resumedFrom.Store(rg)
		}
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "a.zip")
	asset := Asset{Name: "a.zip", URL: srv.URL, SHA256: sum}
	metrics := &downloadMetrics{}
	if err := downloadVerifiedAsset(context.Background(), srv.Client().Transport, asset, dest, progressOptions{metrics: metrics}); err != nil {
		t.Fatal(err)
	}
	if metrics.method != "parallel" || !metrics.parallelFailed || metrics.bytes.Load() != total+2 || metrics.size != total {
		t.Fatalf("metrics: %v", metrics.fields("verify"))
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded bytes differ")
	}
	if want := fmt.Sprintf("bytes=%d-%d", cut, end); resumedFrom.Load() != want {
		t.Fatalf("dropped range resumed with %v, want %s", resumedFrom.Load(), want)
	}
}

func TestParallelDownloadFallsBackWithoutRanges(t *testing.T) {
	data, sum := parallelPayload(bigPayload)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write(data) // ignores Range
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "a.zip")
	asset := Asset{Name: "a.zip", URL: srv.URL, SHA256: sum}
	metrics := &downloadMetrics{}
	if err := downloadVerifiedAsset(context.Background(), srv.Client().Transport, asset, dest, progressOptions{metrics: metrics}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dest)
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded bytes differ")
	}
	if metrics.method != "fallback" || metrics.fallback != "range_ignored" || metrics.parts != 1 || metrics.bytes.Load() != int64(len(data)) || metrics.size != int64(len(data)) {
		t.Fatalf("metrics: %v", metrics.fields("verify"))
	}
	if n := requests.Load(); n != 1 { // the probe's 200 is the download
		t.Fatalf("requests = %d, want 1", n)
	}
}

func TestParallelDownloadRejectsTamperedArchive(t *testing.T) {
	data, _ := parallelPayload(bigPayload)
	_, otherSum := parallelPayload(bigPayload - 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "a.zip", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "a.zip")
	asset := Asset{Name: "a.zip", URL: srv.URL, SHA256: otherSum}
	err := downloadVerifiedAsset(context.Background(), srv.Client().Transport, asset, dest, progressOptions{})
	if err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("err = %v, want SHA-256 failure", err)
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		t.Fatal("unverified archive left behind")
	}
}
