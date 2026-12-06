package localssh

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"fennec/internal/telemetry"
)

// Relay link telemetry (FEN-1111): how often this Mac's Relay to the cloud
// computer drops, why, and how long it takes to come back, so that drops can
// be counted on users' Macs and not only from our own logs.
//
// A drop is a verified link (its first health probe succeeded) that ended
// while this daemon kept running, or a daemon stop/start. Every drop is one
// relay_disconnected and the next verified link one relay_reconnected, both
// with the reason in step. A daemon stop for an upgrade or restart is step
// daemon_restart (sent by the next daemon), a daemon that died without
// stopping is unclean_restart, and the daemon replacing its own link is
// rotation; real drops are the other reasons. Only reason, counts and
// durations are sent, never addresses, device IDs, hosts or error text.
//
// The state survives daemon restarts in relay-link.json beside device_id so
// a restart is told apart from a drop and its downtime is measured.
const (
	RelayReasonDaemonRestart  = "daemon_restart"
	RelayReasonUncleanRestart = "unclean_restart"
	RelayReasonRotation       = "rotation"
	RelayReasonSleepWake      = "sleep_wake"
	RelayReasonNetworkChange  = "network_change"
	RelayReasonChannelClosed  = "channel_closed"
	RelayReasonEOF            = "eof"
	RelayReasonTimeout        = "timeout"
	RelayReasonReset          = "reset"
	RelayReasonProbeFailed    = "probe_failed"
	RelayReasonUnknown        = "unknown"
)

// RelayLinkReasons are every step value the two events can carry
// (telemetry-schema.json enums.step must list them).
var RelayLinkReasons = []string{RelayReasonDaemonRestart, RelayReasonUncleanRestart, RelayReasonRotation, RelayReasonSleepWake, RelayReasonNetworkChange, RelayReasonChannelClosed, RelayReasonEOF, RelayReasonTimeout, RelayReasonReset, RelayReasonProbeFailed, RelayReasonUnknown}

// relayLinkBudget events of each kind may be sent per relayLinkBudgetWindow.
// A drop storm beyond it is folded into later events (their attempts) rather
// than sent one by one, so telemetry never becomes its own request storm.
const (
	relayLinkBudget       = 12
	relayLinkBudgetWindow = time.Hour
	// relaySleepGap is how far the wall clock may run ahead of the monotonic
	// clock (which stops while the Mac sleeps) before a drop is put down to
	// sleep and wake.
	relaySleepGap = 20 * time.Second
	// relayAliveSave bounds how often a healthy link's last-alive time is
	// written, so an unclean exit is dated without writing every probe.
	relayAliveSave = time.Minute
)

const (
	relayLinkEventDisconnected = "relay_disconnected"
	relayLinkEventReconnected  = "relay_reconnected"
)

// relayLinkState is relay-link.json. Times are Unix milliseconds (wall clock:
// they are compared across processes).
type relayLinkState struct {
	State string `json:"state"` // connected, down or stopped
	// Since is when the current link was verified (connected) or when the
	// outage began (down).
	Since int64 `json:"since,omitempty"`
	// Alive is the last time a connected link was seen healthy.
	Alive  int64  `json:"alive,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Stopped: the daemon stopped at StoppedAt while its link was Was.
	StoppedAt int64  `json:"stopped_at,omitempty"`
	Was       string `json:"was,omitempty"`
	// Pending counts and durations folded by the budget, by event and reason.
	Pending map[string]map[string]relayPending `json:"pending,omitempty"`
}

type relayPending struct {
	Count    int   `json:"count"`
	Duration int64 `json:"duration_ms"`
}

// RelayLinkMetrics follows one daemon's Relay link. Methods are safe for
// concurrent use and a nil receiver does nothing.
type RelayLinkMetrics struct {
	mu      sync.Mutex
	path    string
	record  func(string, telemetry.Fields)
	now     func() time.Time
	network relayNetwork

	state     relayLinkState
	stopping  bool
	connected time.Time // monotonic, while connected
	alive     time.Time // monotonic, last healthy probe
	savedAt   time.Time
	changes   <-chan struct{}
	sent      map[string][]time.Time
}

// NewRelayLinkMetrics loads the state left by the previous daemon in
// directory (~/.config/fennec/ssh) and reports how it ended.
func NewRelayLinkMetrics(directory string, network relayNetwork) *RelayLinkMetrics {
	return newRelayLinkMetrics(filepath.Join(directory, "relay-link.json"), network, telemetry.Record, time.Now)
}

func newRelayLinkMetrics(path string, network relayNetwork, record func(string, telemetry.Fields), now func() time.Time) *RelayLinkMetrics {
	m := &RelayLinkMetrics{path: path, record: record, now: now, network: network, sent: map[string][]time.Time{}}
	if network != nil {
		m.changes = network.Changes()
	}
	raw, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(raw, &m.state) != nil {
		m.state = relayLinkState{}
		return m
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	switch m.state.State {
	case "stopped":
		if m.state.Was == "connected" {
			uptime := max(m.state.StoppedAt-m.state.Since, 0)
			m.downLocked(RelayReasonDaemonRestart, m.state.StoppedAt, uptime)
		} else if m.state.Since > 0 {
			m.state.State = "down"
		} else {
			m.state.State = ""
		}
	case "connected":
		// The previous daemon never recorded its stop: it was killed or
		// crashed. Its link was last known healthy at Alive.
		at := m.state.Alive
		if at <= 0 {
			at = m.state.Since
		}
		m.downLocked(RelayReasonUncleanRestart, at, max(at-m.state.Since, 0))
	case "down":
	default:
		m.state.State = ""
	}
	m.state.StoppedAt, m.state.Was = 0, ""
	m.saveLocked()
	return m
}

// Connected records a verified link (its first successful health probe).
func (m *RelayLinkMetrics) Connected() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return
	}
	now := m.now()
	m.flushLocked(now)
	if m.state.State == "down" && m.state.Since > 0 {
		offline := max(now.UnixMilli()-m.state.Since, 0)
		m.sendLocked(relayLinkEventReconnected, m.state.Reason, offline, now)
	}
	m.state = relayLinkState{State: "connected", Since: now.UnixMilli(), Alive: now.UnixMilli(), Pending: m.state.Pending}
	m.connected, m.alive, m.savedAt = now, now, now
	if m.network != nil {
		m.changes = m.network.Changes()
	}
	m.saveLocked()
}

// Alive records a healthy probe of the connected link.
func (m *RelayLinkMetrics) Alive() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.state.State != "connected" {
		return
	}
	now := m.now()
	m.alive = now
	m.state.Alive = now.UnixMilli()
	// The link outlived any network change so far: a later drop is not it.
	if m.network != nil {
		select {
		case <-m.changes:
			m.changes = m.network.Changes()
		default:
		}
	}
	m.flushLocked(now)
	if now.Sub(m.savedAt) >= relayAliveSave {
		m.savedAt = now
		m.saveLocked()
	}
}

// Ended records that the link ended with err while the daemon keeps running.
// Ends of links that never verified are part of the current outage.
func (m *RelayLinkMetrics) Ended(err error) {
	m.end(func(now time.Time) string { return m.classifyLocked(err, now) })
}

// Rotated records that the daemon replaced its own link (a new local
// connector, account or computer).
func (m *RelayLinkMetrics) Rotated() {
	m.end(func(time.Time) string { return RelayReasonRotation })
}

func (m *RelayLinkMetrics) end(reason func(time.Time) string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping || m.state.State != "connected" {
		return
	}
	now := m.now()
	m.downLocked(reason(now), now.UnixMilli(), now.Sub(m.connected).Milliseconds())
	m.saveLocked()
}

// Stopping records that the daemon is stopping (upgrade, restart or quit).
// The next daemon reports it as daemon_restart, not as a drop.
func (m *RelayLinkMetrics) Stopping() {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopping {
		return
	}
	m.stopping = true
	if m.state.State == "" {
		return
	}
	m.state.Was, m.state.State = m.state.State, "stopped"
	m.state.StoppedAt = m.now().UnixMilli()
	m.saveLocked()
}

func (m *RelayLinkMetrics) downLocked(reason string, at, uptime int64) {
	m.sendLocked(relayLinkEventDisconnected, reason, uptime, m.now())
	m.state = relayLinkState{State: "down", Since: at, Reason: reason, Pending: m.state.Pending}
}

// classifyLocked names why a verified link ended: sleep first (the network
// and transport errors that follow a wake are its symptoms), then a network
// change, then the error.
func (m *RelayLinkMetrics) classifyLocked(err error, now time.Time) string {
	if !m.alive.IsZero() && relaySleptBetween(m.alive, now) > relaySleepGap {
		return RelayReasonSleepWake
	}
	if m.network != nil {
		select {
		case <-m.changes:
			return RelayReasonNetworkChange
		default:
		}
		if !m.network.Online() {
			return RelayReasonNetworkChange
		}
	}
	return relayLinkErrorReason(err)
}

// relaySleptBetween is how much longer the wall clock ran than the monotonic
// clock, which does not advance while the Mac sleeps. A variable for tests.
var relaySleptBetween = func(from, to time.Time) time.Duration {
	return to.Round(0).Sub(from.Round(0)) - to.Sub(from)
}

func relayLinkErrorReason(err error) string {
	if err == nil {
		return RelayReasonUnknown
	}
	text := strings.ToLower(err.Error())
	var timeout net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timeout) && timeout.Timeout(), strings.Contains(text, "deadline exceeded"), strings.Contains(text, "timeout"), strings.Contains(text, "timed out"):
		return RelayReasonTimeout
	case strings.Contains(text, "connection reset"), strings.Contains(text, "broken pipe"):
		return RelayReasonReset
	case strings.Contains(text, "disconnected"), strings.Contains(text, "closed"):
		return RelayReasonChannelClosed
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), strings.Contains(text, "eof"):
		return RelayReasonEOF
	case errors.Is(err, errMacUnreachable):
		return RelayReasonProbeFailed
	}
	return RelayReasonUnknown
}

// sendLocked sends one event, or folds it into the pending counts while the
// budget for this kind is spent.
func (m *RelayLinkMetrics) sendLocked(event, reason string, duration int64, now time.Time) {
	if !m.allowLocked(event, now) {
		if m.state.Pending == nil {
			m.state.Pending = map[string]map[string]relayPending{}
		}
		if m.state.Pending[event] == nil {
			m.state.Pending[event] = map[string]relayPending{}
		}
		p := m.state.Pending[event][reason]
		p.Count++
		p.Duration += duration
		m.state.Pending[event][reason] = p
		return
	}
	m.recordLocked(event, reason, duration, 1)
}

// flushLocked sends folded counts once the budget allows, one event per
// event kind and reason.
func (m *RelayLinkMetrics) flushLocked(now time.Time) {
	for event, reasons := range m.state.Pending {
		for reason, p := range reasons {
			if !m.allowLocked(event, now) {
				break
			}
			m.recordLocked(event, reason, p.Duration, p.Count)
			delete(reasons, reason)
		}
		if len(reasons) == 0 {
			delete(m.state.Pending, event)
		}
	}
}

func (m *RelayLinkMetrics) allowLocked(event string, now time.Time) bool {
	recent := m.sent[event][:0]
	for _, at := range m.sent[event] {
		if now.Sub(at) < relayLinkBudgetWindow {
			recent = append(recent, at)
		}
	}
	if len(recent) >= relayLinkBudget {
		m.sent[event] = recent
		return false
	}
	m.sent[event] = append(recent, now)
	return true
}

// recordLocked: attempts is how many drops (or recoveries) the event stands
// for; duration_ms is their total uptime before dropping (relay_disconnected)
// or total time offline (relay_reconnected).
func (m *RelayLinkMetrics) recordLocked(event, reason string, duration int64, count int) {
	if m.record == nil {
		return
	}
	m.record(event, telemetry.Fields{"step": reason, "duration_ms": duration, "attempts": count})
}

func (m *RelayLinkMetrics) saveLocked() {
	raw, err := json.Marshal(m.state)
	if err != nil || m.path == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(m.path), 0700) != nil {
		return
	}
	next := m.path + ".next"
	if os.WriteFile(next, raw, 0600) == nil {
		_ = os.Rename(next, m.path)
	}
}
