//go:build darwin

package filewatch

import (
	"context"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func statChangeNanos(stat *syscall.Stat_t) int64 {
	return stat.Ctimespec.Sec*int64(time.Second) + stat.Ctimespec.Nsec
}

// platformKernelWake registers kqueue vnode events on the parent directories
// (atomic replacement, creation, removal) and on the files themselves (writes
// in place). File descriptors are opened with O_EVTONLY, which neither reads
// the file nor keeps its volume busy, and are reopened after every event
// because a replaced file is a new vnode.
func platformKernelWake(ctx context.Context, paths []string) <-chan struct{} {
	queue, err := unix.Kqueue()
	if err != nil {
		return nil
	}
	wake := make(chan struct{}, 1)
	open := map[string]int{}
	closeAll := func() {
		for path, fd := range open {
			unix.Close(fd)
			delete(open, path)
		}
	}
	register := func() {
		closeAll()
		var changes []unix.Kevent_t
		add := func(path string, fflags uint32) {
			fd, err := unix.Open(path, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				return
			}
			open[path] = fd
			var event unix.Kevent_t
			unix.SetKevent(&event, fd, unix.EVFILT_VNODE, unix.EV_ADD|unix.EV_CLEAR)
			event.Fflags = fflags
			changes = append(changes, event)
		}
		for _, directory := range watchDirectories(paths) {
			add(directory, unix.NOTE_WRITE|unix.NOTE_DELETE|unix.NOTE_RENAME)
		}
		for _, path := range paths {
			add(path, unix.NOTE_WRITE|unix.NOTE_EXTEND|unix.NOTE_DELETE|unix.NOTE_RENAME|unix.NOTE_ATTRIB)
		}
		if len(changes) > 0 {
			unix.Kevent(queue, changes, nil, nil)
		}
	}
	register()
	// ctx ending triggers a user event, so the loop can sleep in Kevent until
	// something happens instead of waking to check ctx (FEN-468: a 500 ms
	// timeout woke every watcher twice a second for nothing).
	const stopIdent = 1
	var stopEvent unix.Kevent_t
	unix.SetKevent(&stopEvent, stopIdent, unix.EVFILT_USER, unix.EV_ADD|unix.EV_CLEAR)
	if _, err := unix.Kevent(queue, []unix.Kevent_t{stopEvent}, nil, nil); err != nil {
		closeAll()
		unix.Close(queue)
		return nil
	}
	triggered := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(triggered)
		var trigger unix.Kevent_t
		unix.SetKevent(&trigger, stopIdent, unix.EVFILT_USER, 0)
		trigger.Fflags = unix.NOTE_TRIGGER
		unix.Kevent(queue, []unix.Kevent_t{trigger}, nil, nil)
	})
	go func() {
		// The queue closes only after the trigger can no longer write to it.
		defer func() {
			if !stop() {
				<-triggered
			}
			closeAll()
			unix.Close(queue)
		}()
		events := make([]unix.Kevent_t, 16)
		// Re-registering every 30 s picks up directories that appeared since.
		timeout := unix.NsecToTimespec(int64(30 * time.Second))
		for ctx.Err() == nil {
			n, err := unix.Kevent(queue, nil, events, &timeout)
			if err != nil && err != unix.EINTR {
				return
			}
			if ctx.Err() != nil {
				return
			}
			fileEvent := false
			for _, event := range events[:max(n, 0)] {
				if event.Filter != unix.EVFILT_USER {
					fileEvent = true
				}
			}
			if fileEvent || n == 0 {
				// Re-register first (a replaced file is a new vnode; a directory
				// may have appeared), then wake: the stat check that follows
				// also covers anything that changed while re-registering.
				register()
				select {
				case wake <- struct{}{}:
				default:
				}
			}
		}
	}()
	return wake
}
