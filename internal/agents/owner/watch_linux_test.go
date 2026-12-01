package owner

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// inotifyRecord encodes one event the way the kernel lays it out.
func inotifyRecord(wd int32, mask uint32, name string, nameLen uint32) []byte {
	b := make([]byte, unix.SizeofInotifyEvent, unix.SizeofInotifyEvent+len(name))
	binary.NativeEndian.PutUint32(b[0:], uint32(wd))
	binary.NativeEndian.PutUint32(b[4:], mask)
	binary.NativeEndian.PutUint32(b[12:], nameLen)
	return append(b, name...)
}

func TestParseEventsStopsAtOverlongName(t *testing.T) {
	buf := inotifyRecord(1, unix.IN_MOVED_TO, "channel.json\x00\x00\x00\x00", 16)
	// A record whose Len claims far more than the buffer holds, as bytes
	// from a reused fd would (FEN-460).
	buf = append(buf, inotifyRecord(2, 0, "x", 1<<30)...)
	evs := parseEvents(buf)
	if len(evs) != 1 || evs[0].wd != 1 || evs[0].name != "channel.json" {
		t.Fatalf("parseEvents = %+v, want only the first event", evs)
	}
	if evs := parseEvents(buf[:unix.SizeofInotifyEvent-1]); len(evs) != 0 {
		t.Fatalf("partial header parsed as %+v", evs)
	}
}

// Cancelling must end the reader without it ever reading a recycled fd.
func TestWatchChannelsShutsDownCleanly(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 50; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		out := watchChannels(ctx, root)
		if out == nil {
			t.Skip("inotify unavailable")
		}
		cancel()
		// Open a file at once so a freed fd number would be reused.
		f, err := os.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			for range out {
			}
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("watcher did not stop after cancel")
		}
		f.Close()
	}
}

func TestWatchChannelsReportsChannelWrite(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "p1"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := watchChannels(ctx, root)
	if out == nil {
		t.Skip("inotify unavailable")
	}
	if err := os.WriteFile(filepath.Join(root, "p1", channelFile), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-out:
		if got != "p1" {
			t.Fatalf("got %q, want p1", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event for the channel write")
	}
}
