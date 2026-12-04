package ingestion

import (
	"context"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"
)

// keepBeats is how many heartbeats the supervisor keeps per ingestion to
// judge its usual volume.
const keepBeats = 48

// keepRuns is how many heartbeats a Status carries.
const keepRuns = 20

// keepLogs is how many log lines it keeps per ingestion.
const keepLogs = 40

// minHistory is how many successful runs make a usual volume.
const minHistory = 6

// recentRuns is how many latest successful runs are compared with it.
const recentRuns = 3

// abandonGrace is how long a killed run may take to return before the
// supervisor stops waiting for it and starts the next one anyway.
const abandonGrace = 5 * time.Second

// Supervisor runs registered ingestions on their cadence and judges their
// health from outside: it times their runs, watches their heartbeats, probes
// their dependencies and compares what they fetch with what they usually do.
type Supervisor struct {
	Sink Sink
	// Tick is how often health is checked; zero means 15 s.
	Tick time.Duration
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu    sync.Mutex
	items map[string]*entry
	// ctx is the one Run (or the first Check) was given: runs started
	// between ticks belong to it too.
	ctx context.Context
	// grace replaces abandonGrace in tests.
	grace time.Duration
}

// recheck is Check outside a tick, under the supervisor's own context.
func (s *Supervisor) recheck() {
	s.mu.Lock()
	ctx := s.ctx
	s.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	s.Check(ctx)
}

type entry struct {
	ing   Ingestion
	spec  Spec
	added time.Time

	health Health
	reason string
	since  time.Time

	// The run in progress: when it started, how to kill it, and which run it
	// is (a killed run that returns late must not count).
	running time.Time
	cancel  context.CancelFunc
	gen     int
	done    chan struct{}
	killed  bool

	beats     []Heartbeat
	lastItems time.Time
	probe     *Probe
	probing   bool
	probeAt   time.Time
	logs      []string
	output    string
	kills     int
	nextRun   time.Time
	alerted   Health // the alarming health the owner was last woken for
	// reported is the time of the last heartbeat the sink was given, so
	// every finished run is stored, not only health changes.
	reported time.Time
	// announced: the sink has been given this entry at least once. A new
	// one is reported at its first Check even while it waits for a first
	// run hours away (FEN-457: otherwise it stayed "starting" and unstored,
	// and so missing from the Triggers tab, until that run).
	announced bool
}

func (s *Supervisor) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Supervisor) tick() time.Duration {
	if s.Tick > 0 {
		return s.Tick
	}
	return 15 * time.Second
}

// Register adds an ingestion, or keeps the one already registered under its
// key. It first runs at the next Check.
func (s *Supervisor) Register(ing Ingestion) bool {
	spec := ing.Spec()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = map[string]*entry{}
	}
	if _, ok := s.items[spec.Key()]; ok {
		return false
	}
	now := s.now()
	next := now
	if spec.Start.After(now) {
		next = spec.Start
	}
	s.items[spec.Key()] = &entry{ing: ing, spec: spec, added: now, health: Starting, since: now, nextRun: next}
	return true
}

// Unregister drops an ingestion (its project was deleted), killing a run in
// progress.
func (s *Supervisor) Unregister(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.items[key]; ok {
		if e.cancel != nil {
			e.cancel()
		}
		delete(s.items, key)
	}
}

// Keys lists the registered ingestions.
func (s *Supervisor) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for k := range s.items {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Run checks every Tick until ctx ends, then kills what still runs.
func (s *Supervisor) Run(ctx context.Context) {
	t := time.NewTicker(s.tick())
	defer t.Stop()
	for {
		s.Check(ctx)
		select {
		case <-ctx.Done():
			var waiting []<-chan struct{}
			s.mu.Lock()
			for _, e := range s.items {
				if e.cancel != nil {
					e.cancel()
				}
				if e.done != nil {
					waiting = append(waiting, e.done)
				}
			}
			s.mu.Unlock()
			deadline := time.NewTimer(3 * time.Second)
			defer deadline.Stop()
			for _, ch := range waiting {
				select {
				case <-ch:
				case <-deadline.C:
					return
				}
			}
			return
		case <-t.C:
		}
	}
}

// Check does one round: kill hung runs, start due ones, probe, and judge
// every ingestion's health. Tests call it with a moved clock.
func (s *Supervisor) Check(ctx context.Context) {
	// Read the clock under the lock: checks are applied in the order they
	// read it, so a check that read the time earlier and got the lock late
	// (the recheck after a run) cannot undo a newer judgement (FEN-799).
	s.mu.Lock()
	now := s.now()
	if s.ctx == nil {
		s.ctx = ctx
	}
	var keys []string
	for k := range s.items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	type change struct {
		st    Status
		prev  Health
		alert bool
	}
	var changes []change
	for _, k := range keys {
		e := s.items[k]
		prev, prevReason := e.health, e.reason
		// Hung: the run is past its max duration. Kill it.
		if !e.running.IsZero() && !e.killed && e.spec.MaxRun > 0 && now.Sub(e.running) > e.spec.MaxRun {
			e.killed = true
			e.kills++
			e.logf(now, "run started %s ago exceeded its max of %s: killed", round(now.Sub(e.running)), e.spec.MaxRun)
			e.cancel()
			// Give it a moment to return; then it is abandoned.
			grace := s.grace
			if grace == 0 {
				grace = abandonGrace
			}
			go s.abandon(e, e.gen, grace)
		}
		if ctx.Err() == nil && e.running.IsZero() && !now.Before(e.nextRun) {
			s.start(ctx, e, now)
		}
		if ctx.Err() == nil && !e.probing && (e.probeAt.IsZero() || now.Sub(e.probeAt) >= e.probeEvery()) {
			e.probing, e.probeAt = true, now
			go s.runProbe(ctx, e)
		}
		e.health, e.reason = judge(e, now)
		if e.health != prev {
			e.since = now
			e.logf(now, "health %s → %s%s", prev, e.health, reasonSuffix(e.reason))
		}
		alert := false
		if e.health.Alarming() && e.alerted != e.health {
			e.alerted, alert = e.health, true
		}
		if !e.health.Alarming() {
			e.alerted = ""
		}
		beat := time.Time{}
		if n := len(e.beats); n > 0 {
			beat = e.beats[n-1].At
		}
		if e.health != prev || e.reason != prevReason || alert || !beat.Equal(e.reported) || !e.announced {
			e.reported, e.announced = beat, true
			changes = append(changes, change{st: e.status(), prev: prev, alert: alert})
		}
	}
	s.mu.Unlock()
	for _, c := range changes {
		s.report(c.st, c.prev, c.alert)
	}
}

func (s *Supervisor) report(st Status, prev Health, alert bool) {
	if s.Sink == nil {
		return
	}
	s.Sink.Changed(st, prev)
	if alert {
		s.Sink.Alert(st)
	}
}

func reasonSuffix(r string) string {
	if r == "" {
		return ""
	}
	return " (" + r + ")"
}

func (e *entry) probeEvery() time.Duration {
	// A broken dependency is looked at again every round until it is back.
	if e.probe != nil && !e.probe.OK {
		return 0
	}
	if e.spec.Cadence > 0 {
		return e.spec.Cadence
	}
	return time.Minute
}

// start begins a run; s.mu is held.
func (s *Supervisor) start(parent context.Context, e *entry, now time.Time) {
	ctx, cancel := context.WithCancel(parent)
	e.gen++
	gen := e.gen
	e.running, e.cancel, e.killed = now, cancel, false
	e.done = make(chan struct{})
	e.nextRun = now.Add(e.spec.Cadence)
	done := e.done
	ing := e.ing
	go func() {
		defer close(done)
		res, err := safeRun(ctx, ing)
		s.finish(e, gen, res, err)
	}()
}

func safeRun(ctx context.Context, ing Ingestion) (res Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	return ing.Run(ctx)
}

// finish records a run's heartbeat, unless the run was already given up on.
func (s *Supervisor) finish(e *entry, gen int, res Result, err error) {
	s.mu.Lock()
	now := s.now()
	if e.gen != gen || e.running.IsZero() {
		s.mu.Unlock()
		return
	}
	if s.ctx != nil && s.ctx.Err() != nil {
		e.cancel()
		e.running, e.cancel = time.Time{}, nil
		s.mu.Unlock()
		return
	}
	b := Heartbeat{Started: e.running, At: now, OK: err == nil && !e.killed, Items: res.Items, Duration: now.Sub(e.running), Counts: res.Counts}
	if e.killed {
		b.Error = fmt.Sprintf("killed after %s (max %s)", round(b.Duration), e.spec.MaxRun)
	} else if err != nil {
		b.Error = err.Error()
	}
	e.cancel()
	e.running, e.cancel = time.Time{}, nil
	e.addBeat(b)
	if res.Next > 0 {
		e.nextRun = now.Add(res.Next)
	}
	if res.Output != "" {
		e.output = res.Output
	}
	if b.OK {
		e.logf(now, "run ok in %s: %d items", round(b.Duration), b.Items)
	} else {
		e.logf(now, "run failed after %s: %s", round(b.Duration), b.Error)
	}
	s.mu.Unlock()
	// Judge at once, so a recovery or a failure shows without waiting a tick.
	s.recheck()
}

// abandon gives up on a killed run that does not return: the next run may
// start, and a late return is ignored.
func (s *Supervisor) abandon(e *entry, gen int, grace time.Duration) {
	s.mu.Lock()
	done := e.done
	s.mu.Unlock()
	select {
	case <-done:
		return
	case <-time.After(grace):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.gen != gen || e.running.IsZero() {
		return
	}
	now := s.now()
	e.addBeat(Heartbeat{Started: e.running, At: now, Error: "killed; it did not stop and was abandoned", Duration: now.Sub(e.running)})
	e.logf(now, "killed run did not return within %s: abandoned", grace)
	e.gen++
	e.running, e.cancel = time.Time{}, nil
}

func (s *Supervisor) runProbe(ctx context.Context, e *entry) {
	pctx, cancel := context.WithTimeout(ctx, e.spec.probeTimeout())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				result <- fmt.Errorf("panic: %v", p)
			}
		}()
		result <- e.ing.Probe(pctx)
	}()
	var err error
	select {
	case err = <-result:
	case <-pctx.Done():
		err = fmt.Errorf("probe timed out after %s", e.spec.probeTimeout())
	}
	s.mu.Lock()
	now := s.now()
	p := &Probe{At: now, OK: err == nil}
	if err != nil {
		p.Error = err.Error()
		if e.probe == nil || e.probe.OK || e.probe.Error != p.Error {
			e.logf(now, "probe failed: %s", p.Error)
		}
	} else if e.probe != nil && !e.probe.OK {
		e.logf(now, "probe ok again")
	}
	e.probe, e.probing = p, false
	s.mu.Unlock()
	s.recheck()
}

// ProbeNow runs an ingestion's probe at once, for the owner agent.
func (s *Supervisor) ProbeNow(ctx context.Context, key string) (Probe, error) {
	s.mu.Lock()
	e, ok := s.items[key]
	s.mu.Unlock()
	if !ok {
		return Probe{}, fmt.Errorf("no ingestion %q", key)
	}
	pctx, cancel := context.WithTimeout(ctx, e.spec.probeTimeout())
	defer cancel()
	err := e.ing.Probe(pctx)
	s.mu.Lock()
	p := Probe{At: s.now(), OK: err == nil}
	if err != nil {
		p.Error = err.Error()
	}
	e.probe = &p
	s.mu.Unlock()
	s.recheck()
	return p, nil
}

// Restart kills a run in progress, if any, and starts a new one at once:
// what the owner agent does for a stuck ingestion.
func (s *Supervisor) Restart(ctx context.Context, key string) error {
	s.mu.Lock()
	e, ok := s.items[key]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("no ingestion %q", key)
	}
	now := s.now()
	if !e.running.IsZero() {
		e.cancel()
		e.gen++ // its result no longer counts
		e.running, e.cancel = time.Time{}, nil
	}
	e.logf(now, "restarted by the owner agent")
	e.nextRun = now
	e.probeAt = time.Time{}
	s.mu.Unlock()
	s.recheck()
	return nil
}

// Status lists every ingestion, or one project's ("" for all).
func (s *Supervisor) Status(project string) []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Status
	for _, e := range s.items {
		if project == "" || e.spec.Project == project {
			out = append(out, e.status())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Project != out[j].Project {
			return out[i].Project < out[j].Project
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (e *entry) status() Status {
	st := Status{Name: e.spec.Name, Project: e.spec.Project, Title: e.spec.Title, Cadence: e.spec.Cadence, MaxRun: e.spec.MaxRun,
		Health: e.health, Reason: e.reason, Since: e.since, Running: e.running, Output: e.output, Kills: e.kills, LastItems: e.lastItems}
	if st.Title == "" {
		st.Title = st.Name
	}
	if n := len(e.beats); n > 0 {
		b := e.beats[n-1]
		st.Last = &b
	}
	if e.probe != nil {
		p := *e.probe
		st.Probe = &p
	}
	st.Usual, _ = usual(e.beats)
	st.IdleAfter = e.spec.IdleAfter
	st.Next = e.nextRun
	st.Runs = append([]Heartbeat(nil), e.beats[max(0, len(e.beats)-keepRuns):]...)
	st.Logs = append([]string(nil), e.logs...)
	return st
}

func (e *entry) addBeat(b Heartbeat) {
	e.beats = append(e.beats, b)
	if len(e.beats) > keepBeats {
		e.beats = e.beats[len(e.beats)-keepBeats:]
	}
	if b.OK && b.Items > 0 {
		e.lastItems = b.At
	}
}

func (e *entry) logf(now time.Time, format string, args ...any) {
	line := now.UTC().Format("2006-01-02 15:04:05") + " " + fmt.Sprintf(format, args...)
	e.logs = append(e.logs, line)
	if len(e.logs) > keepLogs {
		e.logs = e.logs[len(e.logs)-keepLogs:]
	}
	log.Printf("ingestion %s: %s", e.spec.Key(), fmt.Sprintf(format, args...))
}

// judge is an ingestion's health now; the worst finding wins.
func judge(e *entry, now time.Time) (Health, string) {
	health, reason := OK, ""
	worse := func(h Health, r string) {
		if h.severity() > health.severity() {
			health, reason = h, r
		}
	}
	if len(e.beats) == 0 {
		worse(Starting, "")
	}
	if !e.running.IsZero() && e.spec.MaxRun > 0 && now.Sub(e.running) > e.spec.MaxRun {
		worse(Down, fmt.Sprintf("hung: a run has taken %s (max %s)", round(now.Sub(e.running)), e.spec.MaxRun))
	}
	if n := len(e.beats); n > 0 && e.beats[n-1].Error != "" && e.beats[n-1].Duration > e.spec.MaxRun && e.spec.MaxRun > 0 {
		worse(Down, "hung: "+e.beats[n-1].Error)
	}
	// A run with no max (a long-running process) is its own heartbeat
	// while it lasts.
	live := !e.running.IsZero() && e.spec.MaxRun == 0
	if live && len(e.beats) == 0 {
		health = OK
	}
	if e.spec.Cadence > 0 && !live {
		// A run scheduled later than registration counts from then.
		last := e.added
		if e.spec.Start.After(last) {
			last = e.spec.Start
		}
		if n := len(e.beats); n > 0 {
			last = e.beats[n-1].At
		}
		if age := now.Sub(last); age > 2*e.spec.Cadence {
			what := "no heartbeat for " + round(age)
			if len(e.beats) == 0 {
				what = "no heartbeat since it started " + round(age) + " ago"
			}
			worse(Down, fmt.Sprintf("%s (expected every %s)", what, e.spec.Cadence))
		}
	}
	if e.probe != nil && !e.probe.OK {
		worse(Degraded, "dependency unreachable: "+e.probe.Error)
	}
	if n := len(e.beats); n > 0 && !e.beats[n-1].OK && e.beats[n-1].Error != "" && health == OK {
		worse(Degraded, "last run failed: "+e.beats[n-1].Error)
	}
	if h, r := idle(e, now); h != "" {
		worse(h, r)
	}
	return health, reason
}

// usual is the median number of items of the successful runs before the
// latest few, and whether there are enough of them to say.
func usual(beats []Heartbeat) (float64, bool) {
	var ok []int
	for _, b := range beats {
		if b.OK {
			ok = append(ok, b.Items)
		}
	}
	if len(ok) < minHistory+recentRuns {
		return 0, false
	}
	base := append([]int(nil), ok[:len(ok)-recentRuns]...)
	sort.Ints(base)
	m := len(base) / 2
	if len(base)%2 == 0 {
		return float64(base[m-1]+base[m]) / 2, true
	}
	return float64(base[m]), true
}

// idle finds an ingestion that runs and succeeds but fetches nothing (or far
// less than usual): it may be looking at the wrong place, or spinning.
func idle(e *entry, now time.Time) (Health, string) {
	var recent []Heartbeat
	for i := len(e.beats) - 1; i >= 0 && len(recent) < recentRuns; i-- {
		if e.beats[i].OK {
			recent = append(recent, e.beats[i])
		}
	}
	if len(recent) < recentRuns {
		return "", ""
	}
	u, known := usual(e.beats)
	if !known || u <= 0 {
		return "", ""
	}
	sum := 0
	for _, b := range recent {
		sum += b.Items
	}
	if e.spec.IdleAfter > 0 && sum == 0 {
		since := e.lastItems
		if since.IsZero() {
			since = e.added
		}
		if now.Sub(since) >= e.spec.IdleAfter {
			return Suspicious, fmt.Sprintf("idle: no items for %s (usually %s per run)", round(now.Sub(since)), trim(u))
		}
	}
	if r := e.spec.lowRatio(); r > 0 && sum > 0 {
		avg := float64(sum) / float64(len(recent))
		if avg < u*r {
			return Suspicious, fmt.Sprintf("low volume: %s items per run lately, usually %s", trim(avg), trim(u))
		}
	}
	return "", ""
}

func trim(f float64) string {
	if f == float64(int(f)) {
		return fmt.Sprintf("%d", int(f))
	}
	return fmt.Sprintf("%.1f", f)
}

func round(d time.Duration) string {
	switch {
	case d >= time.Hour:
		return d.Round(time.Minute).String()
	case d >= time.Minute:
		return d.Round(time.Second).String()
	}
	return d.Round(100 * time.Millisecond).String()
}

// Logf adds a line to an ingestion's log (shown in its details), for what
// happens inside a run: a script trigger's fires and crashes (FEN-458).
func (s *Supervisor) Logf(key, format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, ok := s.items[key]; ok {
		e.logf(s.now(), format, args...)
	}
}
