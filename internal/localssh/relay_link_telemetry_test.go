package localssh

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"fennec/internal/telemetry"
)

type relayEvent struct {
	name     string
	reason   string
	duration int64
	attempts int
}

type relayRecorder struct {
	mu     sync.Mutex
	events []relayEvent
}

func (r *relayRecorder) record(name string, f telemetry.Fields) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, relayEvent{name, f["step"].(string), f["duration_ms"].(int64), f["attempts"].(int)})
}

func (r *relayRecorder) take() []relayEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := r.events
	r.events = nil
	return events
}

type relayClock struct{ t time.Time }

func (c *relayClock) now() time.Time          { return c.t }
func (c *relayClock) advance(d time.Duration) { c.t = c.t.Add(d) }
func newRelayClock() *relayClock              { return &relayClock{t: time.Now()} }
func relayMetricsAt(path string, n relayNetwork, r *relayRecorder, c *relayClock) *RelayLinkMetrics {
	return newRelayLinkMetrics(path, n, r.record, c.now)
}

type fakeRelayNetwork struct {
	mu      sync.Mutex
	online  bool
	changed chan struct{}
}

func newFakeRelayNetwork() *fakeRelayNetwork {
	return &fakeRelayNetwork{online: true, changed: make(chan struct{})}
}
func (n *fakeRelayNetwork) Online() bool { n.mu.Lock(); defer n.mu.Unlock(); return n.online }
func (n *fakeRelayNetwork) Changes() <-chan struct{} {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.changed
}
func (n *fakeRelayNetwork) change(online bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.online = online
	close(n.changed)
	n.changed = make(chan struct{})
}

func TestRelayLinkDropAndRecovery(t *testing.T) {
	r, c := &relayRecorder{}, newRelayClock()
	m := relayMetricsAt(filepath.Join(t.TempDir(), "relay-link.json"), nil, r, c)
	m.Ended(io.EOF) // never verified: nothing to count
	m.Connected()
	if got := r.take(); len(got) != 0 {
		t.Fatalf("first link reported %v", got)
	}
	c.advance(10 * time.Minute)
	m.Alive()
	m.Ended(fmt.Errorf("%w: %w", errMacUnreachable, io.EOF))
	m.Ended(io.EOF) // failed attempts during the outage are not more drops
	c.advance(7 * time.Second)
	m.Connected()
	want := []relayEvent{{"relay_disconnected", "eof", (10 * time.Minute).Milliseconds(), 1}, {"relay_reconnected", "eof", 7000, 1}}
	if got := r.take(); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestRelayLinkReasons(t *testing.T) {
	for err, want := range map[error]string{
		fmt.Errorf("%w: remote terminal channel disconnected", errMacUnreachable): "channel_closed",
		fmt.Errorf("%w: context deadline exceeded", errMacUnreachable):            "timeout",
		fmt.Errorf("read tcp: connection reset by peer"):                          "reset",
		fmt.Errorf("%w: exit status 255", errMacUnreachable):                      "probe_failed",
		fmt.Errorf("something else"):                                              "unknown",
		nil:                                                                       "unknown",
	} {
		if got := relayLinkErrorReason(err); got != want {
			t.Errorf("relayLinkErrorReason(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestRelayLinkNetworkChangeAndSleep(t *testing.T) {
	r, c, n := &relayRecorder{}, newRelayClock(), newFakeRelayNetwork()
	m := relayMetricsAt(filepath.Join(t.TempDir(), "relay-link.json"), n, r, c)
	m.Connected()
	n.change(true)
	m.Alive() // the link survived that change
	m.Ended(io.EOF)
	if got := r.take(); got[0].reason != "eof" {
		t.Fatalf("survived change still blamed: %v", got)
	}
	m.Connected()
	r.take()
	n.change(false)
	m.Ended(io.EOF)
	if got := r.take(); got[0].reason != "network_change" {
		t.Fatalf("offline drop = %v", got)
	}
	m.Connected()
	r.take()
	slept := relaySleptBetween
	relaySleptBetween = func(time.Time, time.Time) time.Duration { return time.Hour }
	defer func() { relaySleptBetween = slept }()
	n.change(true)
	m.Ended(io.EOF)
	if got := r.take(); got[0].reason != "sleep_wake" {
		t.Fatalf("drop after sleep = %v", got)
	}
}

func TestRelayLinkDaemonRestartIsNotADrop(t *testing.T) {
	r, c := &relayRecorder{}, newRelayClock()
	path := filepath.Join(t.TempDir(), "relay-link.json")
	m := relayMetricsAt(path, nil, r, c)
	m.Connected()
	c.advance(time.Hour)
	m.Stopping()
	m.Ended(io.EOF) // the stop tears the link down: not a drop
	m.Rotated()
	if got := r.take(); len(got) != 0 {
		t.Fatalf("stopping daemon reported %v", got)
	}
	c.advance(12 * time.Second)
	next := relayMetricsAt(path, nil, r, c)
	c.advance(3 * time.Second)
	next.Connected()
	want := []relayEvent{{"relay_disconnected", "daemon_restart", time.Hour.Milliseconds(), 1}, {"relay_reconnected", "daemon_restart", 15000, 1}}
	if got := r.take(); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestRelayLinkOutageContinuesAcrossRestart(t *testing.T) {
	r, c := &relayRecorder{}, newRelayClock()
	path := filepath.Join(t.TempDir(), "relay-link.json")
	m := relayMetricsAt(path, nil, r, c)
	m.Connected()
	m.Ended(fmt.Errorf("i/o timeout"))
	c.advance(time.Minute)
	m.Stopping()
	r.take()
	next := relayMetricsAt(path, nil, r, c)
	c.advance(time.Minute)
	next.Connected()
	want := []relayEvent{{"relay_reconnected", "timeout", 2 * time.Minute.Milliseconds(), 1}}
	if got := r.take(); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestRelayLinkUncleanExit(t *testing.T) {
	r, c := &relayRecorder{}, newRelayClock()
	path := filepath.Join(t.TempDir(), "relay-link.json")
	m := relayMetricsAt(path, nil, r, c)
	m.Connected()
	c.advance(2 * time.Minute)
	m.Alive() // saved: a minute has passed
	c.advance(30 * time.Second)
	m.Alive() // not saved yet
	c.advance(time.Minute)
	next := relayMetricsAt(path, nil, r, c) // the old daemon was killed
	next.Connected()
	want := []relayEvent{{"relay_disconnected", "unclean_restart", 2 * time.Minute.Milliseconds(), 1}, {"relay_reconnected", "unclean_restart", 90 * time.Second.Milliseconds(), 1}}
	if got := r.take(); !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

func TestRelayLinkStormIsBudgeted(t *testing.T) {
	r, c := &relayRecorder{}, newRelayClock()
	path := filepath.Join(t.TempDir(), "relay-link.json")
	m := relayMetricsAt(path, nil, r, c)
	m.Connected()
	for range 30 {
		c.advance(time.Second)
		m.Ended(io.EOF)
		c.advance(time.Second)
		m.Connected()
	}
	got := r.take()
	if len(got) != 2*relayLinkBudget {
		t.Fatalf("storm sent %d events, want %d", len(got), 2*relayLinkBudget)
	}
	m.Stopping()
	// The folded counts survive a restart and go out once the budget allows.
	c.advance(time.Hour)
	next := relayMetricsAt(path, nil, r, c)
	next.Connected()
	total := map[string]int{}
	var offline int64
	for _, e := range append(got, r.take()...) {
		total[e.name+"/"+e.reason] += e.attempts
		if e.name == "relay_reconnected" && e.reason == "eof" {
			offline += e.duration
		}
	}
	if total["relay_disconnected/eof"] != 30 || total["relay_reconnected/eof"] != 30 || offline != 30_000 {
		t.Fatalf("totals = %v offline=%d", total, offline)
	}
	if total["relay_disconnected/daemon_restart"] != 1 || total["relay_reconnected/daemon_restart"] != 1 {
		t.Fatalf("restart totals = %v", total)
	}
}

func TestRelayLinkSchema(t *testing.T) {
	raw, err := os.ReadFile("../../website/deploy/telemetry-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Enums  map[string][]string `json:"enums"`
		Events map[string]struct {
			Fields map[string]string `json:"fields"`
		} `json:"events"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, event := range []string{relayLinkEventDisconnected, relayLinkEventReconnected} {
		fields := schema.Events[event].Fields
		if fields["step"] != "enum:step" || fields["duration_ms"] != "number" || fields["attempts"] != "number" {
			t.Errorf("%s fields = %v", event, fields)
		}
	}
	for _, reason := range RelayLinkReasons {
		if !slices.Contains(schema.Enums["step"], reason) {
			t.Errorf("step %q is not in telemetry-schema.json", reason)
		}
	}
}
