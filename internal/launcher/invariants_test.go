package launcher

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// INV-L2 (docs/invariants/README.md): SharedConnection coalesces: across
// repeated outages with many concurrent callers, initialization never runs
// twice at once and runs exactly once per outage.
func TestSharedConnectionInitializesOncePerOutage(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var healthy atomic.Bool
	var running, overlaps, calls atomic.Int32
	manager := &SharedConnection{ctx: ctx, control: "socket", initialize: func(context.Context) error {
		if running.Add(1) > 1 {
			overlaps.Add(1)
		}
		calls.Add(1)
		time.Sleep(200 * time.Microsecond)
		healthy.Store(true)
		running.Add(-1)
		return nil
	}, check: func(context.Context) error {
		if healthy.Load() {
			return nil
		}
		return context.Canceled
	}}
	const outages = 50
	for outage := 0; outage < outages; outage++ {
		healthy.Store(false)
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if path, err := manager.Get(ctx); err != nil || path != "socket" {
					t.Error(path, err)
				}
			}()
		}
		wg.Wait()
	}
	if overlaps.Load() != 0 || calls.Load() != outages {
		t.Fatalf("INV-L2: %d initializations for %d outages, %d overlapping", calls.Load(), outages, overlaps.Load())
	}
}

// INV-L1 (docs/invariants/README.md): one request id launches at most once,
// however many callers ask at once, in one process (Do's in-memory
// coalescing) or in several (the O_EXCL pending record, modeled here by
// separate LaunchJournal values on one directory). Every caller that gets a
// receipt gets the same one; the rest get an error, never a second launch.
func TestLaunchJournalLaunchesOncePerRequestUnderContention(t *testing.T) {
	for round := 0; round < 20; round++ {
		dir := t.TempDir()
		journals := []*LaunchJournal{{Directory: dir}, {Directory: dir}, {Directory: dir}}
		intent := LaunchIntent{RequestID: "0123456789abcdef0123456789abcdef", Agent: "claude", Directory: dir}
		var launches atomic.Int32
		launch := func(context.Context, LaunchIntent) (LaunchReceipt, error) {
			launches.Add(1)
			time.Sleep(time.Millisecond)
			return LaunchReceipt{SessionID: intent.RequestID, Agent: intent.Agent}, nil
		}
		var wg sync.WaitGroup
		receipts := make(chan LaunchReceipt, 48)
		for i := 0; i < 48; i++ {
			wg.Add(1)
			go func(j *LaunchJournal) {
				defer wg.Done()
				if receipt, err := j.Do(context.Background(), intent, launch); err == nil {
					receipts <- receipt
				}
			}(journals[i%len(journals)])
		}
		wg.Wait()
		close(receipts)
		if n := launches.Load(); n != 1 {
			t.Fatalf("INV-L1: round %d launched %d times", round, n)
		}
		for receipt := range receipts {
			if receipt.SessionID != intent.RequestID || receipt.Agent != intent.Agent {
				t.Fatalf("INV-L1: round %d returned receipt %+v", round, receipt)
			}
		}
		if receipt, err := journals[0].Do(context.Background(), intent, launch); err != nil || launches.Load() != 1 || receipt.SessionID != intent.RequestID {
			t.Fatalf("INV-L1: a later caller relaunched or lost the receipt: %+v %v (%d launches)", receipt, err, launches.Load())
		}
	}
}
