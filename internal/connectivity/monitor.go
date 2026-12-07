// Package connectivity tracks local default-route availability so background
// services pause while the Mac is offline and resume automatically on reconnect.
package connectivity

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"
)

var ErrOffline = errors.New("network is offline")

// eventProbeInterval is how often the monitor probes when routing events
// report changes.
const eventProbeInterval = 15 * time.Second

// ProbeRoutingTable checks whether the kernel has a non-loopback route to the
// public internet by binding UDP sockets without transmitting any packets.
func ProbeRoutingTable() bool {
	for _, target := range []struct {
		network string
		address string
	}{
		{"udp4", "1.1.1.1:443"},
		{"udp6", "[2606:4700:4700::1111]:443"},
	} {
		conn, err := net.DialTimeout(target.network, target.address, 200*time.Millisecond)
		if err != nil {
			continue
		}
		local, _ := conn.LocalAddr().(*net.UDPAddr)
		_ = conn.Close()
		if local != nil && len(local.IP) > 0 && !local.IP.IsUnspecified() && !local.IP.IsLoopback() {
			return true
		}
	}
	return false
}

// IsOfflineError reports whether err indicates local network unavailability
// rather than an application, authentication, or remote runtime fault.
func IsOfflineError(err error, online bool) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrOffline) {
		return true
	}
	if !online {
		return true
	}
	for _, code := range []syscall.Errno{
		syscall.ENETDOWN,
		syscall.ENETUNREACH,
		syscall.EHOSTDOWN,
		syscall.EHOSTUNREACH,
		syscall.EADDRNOTAVAIL,
	} {
		if errors.Is(err, code) {
			return true
		}
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return !ProbeRoutingTable()
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{
		"network is down",
		"network is unreachable",
		"no route to host",
		"can't assign requested address",
		"cannot assign requested address",
		"network is offline",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

type Monitor struct {
	probe        func() bool
	interval     time.Duration
	watchChanges func(context.Context) <-chan struct{}

	mu      sync.Mutex
	started bool
	online  bool
	changed chan struct{}
	// reachable is closed and replaced when a request proved the network
	// works again (FEN-1132); lastReachable limits how often that happens.
	reachable     chan struct{}
	lastReachable time.Time
}

// ReachableInterval is the shortest gap between two reachability signals on
// this device, so a burst of successful requests cannot turn into a burst of
// reconnects (FEN-1132).
var ReachableInterval = 10 * time.Second

// ReportReachable records that a request just got an answer over the
// network. Reconnect loops that are waiting out a backoff take it as the
// network having recovered and try once at once. Signals closer together
// than ReachableInterval are dropped.
func (m *Monitor) ReportReachable() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if !m.lastReachable.IsZero() && now.Sub(m.lastReachable) < ReachableInterval {
		return
	}
	m.lastReachable = now
	if m.reachable == nil {
		m.reachable = make(chan struct{})
	}
	close(m.reachable)
	m.reachable = make(chan struct{})
}

// Reachable is closed at the next ReportReachable signal.
func (m *Monitor) Reachable() <-chan struct{} {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reachable == nil {
		m.reachable = make(chan struct{})
	}
	return m.reachable
}

func NewMonitor(probe func() bool, interval time.Duration) *Monitor {
	var watch func(context.Context) <-chan struct{}
	if probe == nil {
		probe = ProbeRoutingTable
		watch = WatchChanges
	}
	if interval <= 0 {
		interval = 2 * time.Second
	}
	return &Monitor{
		probe:        probe,
		interval:     interval,
		online:       probe(),
		changed:      make(chan struct{}),
		watchChanges: watch,
	}
}

func (m *Monitor) Start(ctx context.Context) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.started {
		m.mu.Unlock()
		return
	}
	m.started = true
	m.online = m.probe()
	m.mu.Unlock()
	var events <-chan struct{}
	if m.watchChanges != nil {
		events = m.watchChanges(ctx)
	}

	// With routing events, a change is seen at once; the probe is then only a
	// safety net (FEN-468: a UDP probe every 2 s was a steady idle cost).
	interval := m.interval
	if events != nil {
		interval = max(interval, eventProbeInterval)
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.Refresh()
			case _, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				m.refresh(true)
			}
		}
	}()
}

// Refresh re-evaluates local route availability immediately and notifies
// subscribers if the online state changed.
func (m *Monitor) Refresh() bool {
	return m.refresh(false)
}

// NotifyPathChange re-evaluates local route availability and broadcasts a
// topology change even if the Mac remained online (used by tests and callers
// observing route/interface updates).
func (m *Monitor) NotifyPathChange() bool {
	return m.refresh(true)
}

func (m *Monitor) refresh(pathChanged bool) bool {
	if m == nil {
		return ProbeRoutingTable()
	}
	now := m.probe()
	m.mu.Lock()
	defer m.mu.Unlock()
	if now != m.online || pathChanged {
		m.online = now
		close(m.changed)
		m.changed = make(chan struct{})
	}
	return m.online
}

func (m *Monitor) Online() bool {
	if m == nil {
		return ProbeRoutingTable()
	}
	m.mu.Lock()
	started := m.started
	online := m.online
	m.mu.Unlock()
	if !started {
		return m.Refresh()
	}
	return online
}

func (m *Monitor) Changes() <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.changed
}

// WaitOnline blocks until local connectivity is available or ctx is canceled.
func (m *Monitor) WaitOnline(ctx context.Context) error {
	if m == nil {
		return ctx.Err()
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		changed := m.Changes()
		if m.Refresh() {
			return nil
		}
		timer := time.NewTimer(m.interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-changed:
			timer.Stop()
		case <-timer.C:
		}
	}
}
