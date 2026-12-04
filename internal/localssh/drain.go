package localssh

import (
	"sync"
	"time"
)

// RelayDrainResult summarizes how in-flight relay commands and file transfers
// fared during a planned daemon shutdown drain (FEN-863).
type RelayDrainResult struct {
	Initial     int
	Preserved   int
	Interrupted int
	Elapsed     time.Duration
	TimedOut    bool
}

// RelayDrain coordinates graceful shutdown between the local SSH server,
// resident relay bridge forwarders, and the link health monitor. When Drain is
// called, new parked bridges and new TCP connections stop, health probing
// pauses, and active commands/transfers are allowed to finish up to the drain
// limit before the transport and process groups are torn down.
type RelayDrain struct {
	mu                   sync.Mutex
	active               int
	draining             bool
	completedDuringDrain int
	drainCh              chan struct{}
	idleCh               chan struct{}
	doneCh               chan struct{}
	idleClosed           bool
	doneClosed           bool
	result               RelayDrainResult
}

func NewRelayDrain() *RelayDrain {
	return &RelayDrain{
		drainCh: make(chan struct{}),
		idleCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
}

// Channel is closed when Drain starts.
func (d *RelayDrain) Channel() <-chan struct{} {
	if d == nil {
		return nil
	}
	return d.drainCh
}

// Done is closed when Drain finishes waiting (either idle or timed out).
func (d *RelayDrain) Done() <-chan struct{} {
	if d == nil {
		return nil
	}
	return d.doneCh
}

// Draining reports whether Drain has been initiated.
func (d *RelayDrain) Draining() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.draining
}

// Active reports the current number of in-flight commands and transfers.
func (d *RelayDrain) Active() int {
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.active
}

// BeginCommand registers an in-flight command or transfer.
func (d *RelayDrain) BeginCommand() {
	if d == nil {
		return
	}
	d.mu.Lock()
	d.active++
	d.mu.Unlock()
}

// EndCommand unregisters a completed command or transfer.
func (d *RelayDrain) EndCommand() {
	if d == nil {
		return
	}
	d.mu.Lock()
	if d.active > 0 {
		d.active--
	}
	if d.draining {
		d.completedDuringDrain++
		if d.active == 0 && !d.idleClosed {
			d.idleClosed = true
			close(d.idleCh)
		}
	}
	d.mu.Unlock()
}

// Drain stops accepting new relay connections and waits up to limit for
// in-flight commands and transfers to finish. Safe to call multiple times.
func (d *RelayDrain) Drain(limit time.Duration) RelayDrainResult {
	if d == nil {
		return RelayDrainResult{}
	}
	started := time.Now()
	d.mu.Lock()
	if d.doneClosed {
		result := d.result
		d.mu.Unlock()
		return result
	}
	if !d.draining {
		d.draining = true
		close(d.drainCh)
	}
	initial := d.active
	if initial == 0 {
		if !d.idleClosed {
			d.idleClosed = true
			close(d.idleCh)
		}
		d.result = RelayDrainResult{Elapsed: time.Since(started)}
		d.doneClosed = true
		close(d.doneCh)
		result := d.result
		d.mu.Unlock()
		return result
	}
	idleCh := d.idleCh
	d.mu.Unlock()

	if limit > 0 {
		timer := time.NewTimer(limit)
		select {
		case <-idleCh:
			timer.Stop()
		case <-timer.C:
		}
	}

	d.mu.Lock()
	if !d.doneClosed {
		d.result = RelayDrainResult{
			Initial:     initial,
			Preserved:   d.completedDuringDrain,
			Interrupted: d.active,
			Elapsed:     time.Since(started),
			TimedOut:    d.active > 0,
		}
		d.doneClosed = true
		close(d.doneCh)
	}
	result := d.result
	d.mu.Unlock()
	return result
}
