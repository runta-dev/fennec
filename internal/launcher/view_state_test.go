package launcher

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fennec/internal/terminalstream"
)

// FEN-468: the attachment reports its view's state at once and on each change.
func TestFollowViewStateSendsChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "view")
	os.WriteFile(path, []byte("hidden\n"), 0600)
	var mu sync.Mutex
	var got []bool
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	followViewState(ctx, path, func(f terminalstream.Frame) error {
		mu.Lock()
		defer mu.Unlock()
		if f.Type == "view" {
			got = append(got, f.Hidden)
		}
		return nil
	})
	wait := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			l := len(got)
			mu.Unlock()
			if l >= n {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("frames: %v", got)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	wait(1)
	next := path + ".next"
	os.WriteFile(next, []byte("shown\n"), 0600)
	os.Rename(next, path)
	wait(2)
	mu.Lock()
	defer mu.Unlock()
	if !got[0] || got[1] {
		t.Fatalf("frames: %v", got)
	}
}
