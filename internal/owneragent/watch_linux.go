package owneragent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/unix"
)

// watchChannels wakes the runner the moment any process (the board API,
// `queue` commands) replaces a project's channel file, instead of at its
// next poll (FEN-314). It sends the project's id, or "" when a project's
// channel directory appeared. Nil when inotify is unavailable: the runner
// polls then.
func watchChannels(ctx context.Context, root string) <-chan string {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC)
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
	out := make(chan string, 64)
	go func() {
		<-ctx.Done()
		unix.Close(fd) // ends the read below
	}()
	go func() {
		defer close(out)
		buf := make([]byte, 64<<10)
		for {
			n, err := unix.Read(fd, buf)
			if err != nil {
				if err == unix.EINTR {
					continue
				}
				return
			}
			for off := 0; off+unix.SizeofInotifyEvent <= n; {
				ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
				name := strings.TrimRight(string(buf[off+unix.SizeofInotifyEvent:off+unix.SizeofInotifyEvent+int(ev.Len)]), "\x00")
				off += unix.SizeofInotifyEvent + int(ev.Len)
				project, ok := dirs[ev.Wd]
				switch {
				case !ok:
				case project == "" && ev.Mask&unix.IN_ISDIR != 0:
					add(name) // a new project's channel
					send(out, "")
				case project != "" && name == channelFile:
					send(out, project)
				}
			}
		}
	}()
	return out
}

func send(out chan<- string, project string) {
	select {
	case out <- project:
	default: // the runner is behind; it scans every project anyway
	}
}
