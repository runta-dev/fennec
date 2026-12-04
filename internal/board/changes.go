package board

import (
	"bytes"
	"context"
	"fennec/internal/filewatch"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ChangePoll is how often WaitChange's watcher stats the board when the
// kernel reported nothing. Changes this process makes wake waiters at once
// (notifyChanged), and another process's write (an agent running `thread
// reply`) renames replica-applied.json in, which the kernel reports
// (filewatch); the poll is only the safety net. FEN-275: at 50 ms, every
// waiter's polling was about a third of the idle Mac daemon's CPU; FEN-468:
// at 250 ms, two waiters still woke the daemon 8 times a second.
const ChangePoll = 2 * time.Second

// stampWatch is the one kernel watch on a board's replica-applied.json shared
// by every WaitChange on it; it outlives its last user by stampLinger, since
// the waiters call again every few seconds.
type stampWatch struct {
	users  int
	cancel context.CancelFunc
	linger *time.Timer
}

const stampLinger = 30 * time.Second

var (
	stampWatchesMu sync.Mutex
	stampWatches   = map[string]*stampWatch{}
)

// watchStamp makes sure path's watch is running, so a change to it wakes
// every WaitChange (notifyChanged), and returns its release.
func watchStamp(path string) (release func()) {
	stampWatchesMu.Lock()
	defer stampWatchesMu.Unlock()
	w := stampWatches[path]
	if w == nil {
		ctx, cancel := context.WithCancel(context.Background())
		changes := filewatch.Watch(ctx, []string{path}, ChangePoll)
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case <-changes:
					notifyChanged()
				}
			}
		}()
		w = &stampWatch{cancel: cancel}
		stampWatches[path] = w
	}
	if w.linger != nil {
		w.linger.Stop()
		w.linger = nil
	}
	w.users++
	return func() {
		stampWatchesMu.Lock()
		defer stampWatchesMu.Unlock()
		if w.users--; w.users > 0 {
			return
		}
		w.linger = time.AfterFunc(stampLinger, func() {
			stampWatchesMu.Lock()
			defer stampWatchesMu.Unlock()
			if w.users == 0 && stampWatches[path] == w {
				w.cancel()
				delete(stampWatches, path)
			}
		})
	}
}

var (
	changedMu sync.Mutex
	changed   = make(chan struct{})
)

// changedSignal is closed by the next notifyChanged.
func changedSignal() <-chan struct{} {
	changedMu.Lock()
	defer changedMu.Unlock()
	return changed
}

// notifyChanged wakes every WaitChange in this process; called after a write
// has replaced replica-applied.json.
func notifyChanged() {
	changedMu.Lock()
	close(changed)
	changed = make(chan struct{})
	changedMu.Unlock()
}

// MaxSyncWait caps how long a /v1/sync request may wait for a change (FEN-193).
const MaxSyncWait = 5 * time.Second

// ChangeStamp names the board's last materialized change. Every replicated
// write (a local commit or an applied sync) ends by rewriting
// replica-applied.json after its objects are on disk, so a reader woken by a
// new stamp sees the change. Writers in other processes (agents running
// `thread reply`) are seen too, since this is the file, not a channel.
//
// The file holds the journal's event count, which grows with every change, so
// the stamp is its contents plus its modification time: file times can be too
// coarse on their own to tell two quick writes apart.
func (s Store) ChangeStamp() string {
	path := filepath.Join(s.root(), "replica-applied.json")
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	count, err := os.ReadFile(path)
	if err != nil || len(count) > 32 {
		return ""
	}
	return fmt.Sprintf("%s:%d", bytes.TrimSpace(count), info.ModTime().UnixNano())
}

// WaitChange returns the board's stamp as soon as it differs from since, or
// after at most wait (or ctx ending) with the stamp unchanged. It sleeps
// until a write (this process's, or one the kernel reports) wakes it.
func (s Store) WaitChange(ctx context.Context, since string, wait time.Duration) string {
	return s.waitFor(ctx, since, wait, s.ChangeStamp, nil)
}

// MaxViewWait caps how long WaitView may hold (the desktop's board.wait).
const MaxViewWait = 25 * time.Second

// ViewStamp names what a board view shows: the board's change stamp and its
// sync status, which can change without a board write (FEN-468).
func (s Store) ViewStamp() string { return s.ChangeStamp() + "|" + s.SyncStatus() }

// WaitView is WaitChange for ViewStamp: it also wakes when a sync report is
// written and when the sync status would turn offline by age, so a view can
// wait long without showing a stale status.
func (s Store) WaitView(ctx context.Context, since string, wait time.Duration) string {
	return s.waitFor(ctx, since, wait, s.ViewStamp, s.syncFlipIn)
}

func (s Store) waitFor(ctx context.Context, since string, wait time.Duration, current func() string, flipIn func() time.Duration) string {
	stamp := current()
	if stamp != since || wait <= 0 {
		return stamp
	}
	// Started before the check below: a write after it is seen.
	defer watchStamp(filepath.Join(s.root(), "replica-applied.json"))()
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		// Taken before the check, so a write landing in between still wakes us.
		signal := changedSignal()
		if stamp = current(); stamp != since {
			return stamp
		}
		var flip *time.Timer
		var flipped <-chan time.Time
		if flipIn != nil {
			if d := flipIn(); d > 0 {
				flip = time.NewTimer(d)
				flipped = flip.C
			}
		}
		expired := false
		select {
		case <-ctx.Done():
		case <-deadline.C:
			expired = true
		case <-signal:
		case <-flipped:
		}
		if flip != nil {
			flip.Stop()
		}
		if ctx.Err() != nil {
			return stamp
		}
		if expired {
			return current()
		}
	}
}
