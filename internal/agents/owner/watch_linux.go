package owner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// watchChannels wakes the runner the moment any process (the board API,
// `thread` commands) replaces a project's channel file, instead of at its
// next poll (FEN-314). It sends the project's id, or "" when a project's
// channel directory appeared. Nil when inotify is unavailable: the runner
// polls then.
func watchChannels(ctx context.Context, root string) <-chan string {
	// Non-blocking, so os.NewFile below puts the fd in Go's runtime
	// poller: closing the file then wakes a blocked Read with ErrClosed,
	// and the runtime holds the real close(2) until that Read has returned.
	// Closing the raw fd under a blocked unix.Read let the number be reused
	// by another file, whose bytes were then parsed as events (FEN-460).
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		unix.Close(fd)
		return nil
	}
	dirs := map[int32]string{}
	add := func(project string) {
		path := root
		mask := uint32(unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_ONLYDIR)
		if project != "" {
			path = filepath.Join(root, project)
			mask = unix.IN_MOVED_TO | unix.IN_CLOSE_WRITE | unix.IN_ONLYDIR
		}
		if wd, err := unix.InotifyAddWatch(fd, path, mask); err == nil {
			dirs[int32(wd)] = project
		}
	}
	add("")
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if e.IsDir() {
			add(e.Name())
		}
	}
	f := os.NewFile(uintptr(fd), "inotify")
	out := make(chan string, 64)
	go func() {
		<-ctx.Done()
		f.Close() // the Read below returns os.ErrClosed
	}()
	go func() {
		defer close(out)
		buf := make([]byte, 64<<10)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return
			}
			for _, ev := range parseEvents(buf[:n]) {
				project, ok := dirs[ev.wd]
				switch {
				case !ok:
				case project == "" && ev.mask&unix.IN_ISDIR != 0:
					add(ev.name) // a new project's channel
					send(out, "")
				case project != "" && ev.name == channelFile:
					send(out, project)
				}
			}
		}
	}()
	return out
}

type inotifyEvent struct {
	wd   int32
	mask uint32
	name string
}

// parseEvents decodes what one read of an inotify fd returned. It stops at
// the first record whose header or name would run past the buffer, so a
// short or corrupt read can't index out of range.
func parseEvents(buf []byte) []inotifyEvent {
	var evs []inotifyEvent
	for off := 0; off+unix.SizeofInotifyEvent <= len(buf); {
		raw := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
		start := off + unix.SizeofInotifyEvent
		if int(raw.Len) > len(buf)-start {
			break
		}
		end := start + int(raw.Len)
		evs = append(evs, inotifyEvent{
			wd:   raw.Wd,
			mask: raw.Mask,
			name: strings.TrimRight(string(buf[start:end]), "\x00"),
		})
		off = end
	}
	return evs
}

func send(out chan<- string, project string) {
	select {
	case out <- project:
	default: // the runner is behind; it scans every project anyway
	}
}
