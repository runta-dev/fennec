package board

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ChangePoll is how often WaitChange looks at the board for a change made by
// another process. Changes this process makes wake waiters at once
// (notifyChanged), so the poll only covers other writers, such as agents
// running `queue reply` (FEN-275: at 50 ms, every waiter's polling was about
// a third of the idle Mac daemon's CPU).
const ChangePoll = 250 * time.Millisecond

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
// `queue reply`) are seen too, since this is the file, not a channel.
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
// after at most wait (or ctx ending) with the stamp unchanged. A stat every
// ChangePoll (or on a local write) is what it costs.
func (s Store) WaitChange(ctx context.Context, since string, wait time.Duration) string {
	stamp := s.ChangeStamp()
	if stamp != since || wait <= 0 {
		return stamp
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(ChangePoll)
	defer tick.Stop()
	for {
		// Taken before the check, so a write landing in between still wakes us.
		signal := changedSignal()
		if stamp = s.ChangeStamp(); stamp != since {
			return stamp
		}
		select {
		case <-ctx.Done():
			return stamp
		case <-deadline.C:
			return stamp
		case <-tick.C:
		case <-signal:
		}
	}
}
