package filewatch

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// The kernel, not the poll, reports a replaced file; and a cancelled watch
// stops its goroutines (FEN-468: the loops now sleep until an event).
func TestWatchWakesOnReplaceAndStops(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "stamp")
	if err := os.WriteFile(path, []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	changes := Watch(ctx, []string{path}, time.Hour)
	for i := 2; i < 5; i++ {
		next := filepath.Join(dir, ".tmp")
		if err := os.WriteFile(next, []byte{byte('0' + i)}, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, path); err != nil {
			t.Fatal(err)
		}
		select {
		case <-changes:
		case <-time.After(5 * time.Second):
			t.Fatalf("replacement %d not signalled", i)
		}
	}
	// Activity on other files in the directory isn't a change. (One rename
	// can be reported twice: APFS may update the file's ctime after the
	// link, so let late signals pass first.)
	for settled := false; !settled; {
		select {
		case <-changes:
		case <-time.After(300 * time.Millisecond):
			settled = true
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "other"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changes:
		t.Fatal("another file's write was signalled")
	case <-time.After(300 * time.Millisecond):
	}
	cancel()
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			t.Fatalf("watch goroutines still running after cancel:\n%s", buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(10 * time.Millisecond)
	}
}
