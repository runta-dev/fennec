package localssh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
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
	if schema.Events[relayLinkEventReconnected].Fields["calls_started"] != "number" {
		t.Errorf("relay_reconnected.calls_started = %q", schema.Events[relayLinkEventReconnected].Fields["calls_started"])
	}
	stepFields := schema.Events[relayLinkEventReconnectStep].Fields
	if stepFields["step"] != "enum:step" || stepFields["outcome"] != "enum:outcome" || stepFields["error"] != "enum:error" || stepFields["duration_ms"] != "number" || stepFields["attempts"] != "number" {
		t.Errorf("%s fields = %v", relayLinkEventReconnectStep, stepFields)
	}
	for _, reason := range RelayLinkReasons {
		if !slices.Contains(schema.Enums["step"], reason) {
			t.Errorf("step %q is not in telemetry-schema.json", reason)
		}
	}
	for _, stage := range RelayReconnectSteps {
		if !slices.Contains(schema.Enums["step"], stage) {
			t.Errorf("step %q is not in telemetry-schema.json", stage)
		}
	}
	if !slices.Contains(schema.Enums["error"], "refused") {
		t.Errorf("error %q is not in telemetry-schema.json", "refused")
	}
}

func TestRelayReconnectRoundCorrelationAndVolumeCap(t *testing.T) {
	var rawEvents []struct {
		name   string
		fields telemetry.Fields
	}
	record := func(name string, f telemetry.Fields) {
		cp := telemetry.Fields{}
		for k, v := range f {
			cp[k] = v
		}
		rawEvents = append(rawEvents, struct {
			name   string
			fields telemetry.Fields
		}{name, cp})
	}
	c := newRelayClock()
	path := filepath.Join(t.TempDir(), "relay-link.json")
	m := newRelayLinkMetrics(path, nil, record, c.now)

	// Before first verification, StartRound returns nil (not an outage).
	if r := m.StartRound(); r != nil {
		t.Fatalf("StartRound before initial connect = %v, want nil", r)
	}
	m.Connected()
	c.advance(5 * time.Minute)
	m.Ended(fmt.Errorf("%w: exit status 255", errMacUnreachable))

	// Run 8 rounds: the first 5 emit a relay_reconnect_step for each stage.
	// The outage goes past them, so every round is also reported in runs of
	// rounds that ended the same way (FEN-1291): 1-7 failed the probe, 8 passed.
	for i := 1; i <= 8; i++ {
		round := m.StartRound()
		if round == nil {
			t.Fatalf("round %d = nil", i)
		}
		round.RecordStep(RelayStepSSH, 120*time.Millisecond, nil)
		if i < 8 {
			round.RecordStep(RelayStepProbe, 4*time.Second, fmt.Errorf("Mac SSH probe failed (fresh=true, rebuilding=false, reason=refused): exit status 255"))
			c.advance(5 * time.Second)
			round.End()
			round.End()
		} else {
			round.RecordStep(RelayStepProbe, 300*time.Millisecond, nil)
			round.Finish()
			m.Connected()
		}
	}

	var discOutage, recOutage string
	var stepEvents int
	var recRounds int
	var runs []telemetry.Fields
	for _, ev := range rawEvents {
		switch ev.name {
		case relayLinkEventDisconnected:
			discOutage, _ = ev.fields["run_id"].(string)
		case relayLinkEventReconnectStep:
			if ev.fields["run_id"] != discOutage {
				t.Fatalf("step run_id = %v, want %q", ev.fields["run_id"], discOutage)
			}
			if _, run := ev.fields["calls_started"]; run {
				runs = append(runs, ev.fields)
				continue
			}
			stepEvents++
			if ev.fields["attempts"].(int) > relayDetailRoundLimit {
				t.Fatalf("emitted step for round %d beyond cap %d", ev.fields["attempts"], relayDetailRoundLimit)
			}
			if ev.fields["step"] == RelayStepProbe && ev.fields["error"] != "refused" {
				t.Fatalf("probe error = %v, want refused", ev.fields["error"])
			}
		case relayLinkEventReconnected:
			recOutage, _ = ev.fields["run_id"].(string)
			recRounds, _ = ev.fields["calls_started"].(int)
		}
	}
	if discOutage == "" || discOutage != recOutage {
		t.Fatalf("outage IDs mismatch: disconnected=%q reconnected=%q", discOutage, recOutage)
	}
	if stepEvents != relayDetailRoundLimit*2 {
		t.Fatalf("stepEvents = %d, want %d", stepEvents, relayDetailRoundLimit*2)
	}
	if recRounds != 8 {
		t.Fatalf("calls_started = %d, want 8", recRounds)
	}
	if len(runs) != 2 {
		t.Fatalf("round runs = %v, want 2", runs)
	}
	failed, verified := runs[0], runs[1]
	if failed["step"] != RelayStepProbe || failed["outcome"] != "failed" || failed["error"] != "refused" || failed["attempts"] != 7 || failed["calls_started"] != 7 || failed["duration_ms"] != int64(35000) {
		t.Fatalf("failed rounds = %v", failed)
	}
	if verified["step"] != RelayStepProbe || verified["outcome"] != "ok" || verified["attempts"] != 8 || verified["calls_started"] != 1 {
		t.Fatalf("verified round = %v", verified)
	}
	var saved relayLinkState
	if raw, err := os.ReadFile(path); err != nil || json.Unmarshal(raw, &saved) != nil || len(saved.Runs) != 0 || len(saved.Unsent) != 0 {
		t.Fatalf("runs left in state: %+v (%v)", saved, err)
	}
}

// A recovery within the rounds that have stage events sends no round runs.
func TestRelayShortRecoverySendsNoRoundRuns(t *testing.T) {
	var runs int
	record := func(name string, f telemetry.Fields) {
		if _, run := f["calls_started"]; run && name == relayLinkEventReconnectStep {
			runs++
		}
	}
	c := newRelayClock()
	m := newRelayLinkMetrics(filepath.Join(t.TempDir(), "relay-link.json"), nil, record, c.now)
	m.Connected()
	c.advance(time.Minute)
	m.Ended(io.EOF)
	for i := 1; i <= relayDetailRoundLimit; i++ {
		round := m.StartRound()
		round.RecordStep(RelayStepSSH, time.Millisecond, nil)
		if i < relayDetailRoundLimit {
			round.RecordStep(RelayStepMaster, time.Second, io.EOF)
			round.End()
			continue
		}
		round.RecordStep(RelayStepProbe, time.Second, nil)
		round.Finish()
		m.Connected()
	}
	if runs != 0 {
		t.Fatalf("round runs = %d, want 0", runs)
	}
}

func TestClassifyRelayStepError(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "canceled"},
		{syscall.ECONNREFUSED, "refused"},
		{fmt.Errorf("Mac SSH probe failed (fresh=true, rebuilding=false, reason=auth): exit status 255"), "auth"},
		{fmt.Errorf("Mac SSH probe failed (fresh=false, rebuilding=true, reason=refused): exit status 255"), "refused"},
		{errors.New("permission denied (publickey)"), "auth"},
		{errors.New("shared cloud connection unavailable"), "unavailable"},
		{io.EOF, "network"},
	}
	for _, tc := range cases {
		if got := classifyRelayStepError(tc.err); got != tc.want {
			t.Errorf("classifyRelayStepError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	if !isProbeRebuildError(fmt.Errorf("Mac SSH probe failed (fresh=false, rebuilding=true, reason=timeout): context deadline exceeded")) {
		t.Fatal("expected rebuild error to be detected")
	}
}
