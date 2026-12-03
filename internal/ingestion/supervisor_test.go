package ingestion

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type sink struct {
	mu      sync.Mutex
	changes []Status
	alerts  []Status
}

func (s *sink) Changed(st Status, prev Health) {
	s.mu.Lock()
	s.changes = append(s.changes, st)
	s.mu.Unlock()
}
func (s *sink) Alert(st Status) { s.mu.Lock(); s.alerts = append(s.alerts, st); s.mu.Unlock() }
func (s *sink) alertCount() int { s.mu.Lock(); defer s.mu.Unlock(); return len(s.alerts) }
func (s *sink) lastAlert() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alerts[len(s.alerts)-1]
}

// fake is an ingestion whose runs and probe the test scripts.
type fake struct {
	spec  Spec
	mu    sync.Mutex
	items []int // items of successive runs; the last repeats
	runs  int
	block bool // runs wait for their context
	deaf  bool // ...and ignore it
	probe error
}

func (f *fake) Spec() Spec { return f.spec }
func (f *fake) Probe(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.probe
}
func (f *fake) Run(ctx context.Context) (Result, error) {
	f.mu.Lock()
	block, deaf := f.block, f.deaf
	n := 0
	if len(f.items) > 0 {
		n = f.items[min(f.runs, len(f.items)-1)]
	}
	f.runs++
	f.mu.Unlock()
	if deaf {
		select {}
	}
	if block {
		<-ctx.Done()
		return Result{}, ctx.Err()
	}
	return Result{Items: n, Output: "fetched " + strconv.Itoa(n)}, nil
}
func (f *fake) set(fn func(*fake)) { f.mu.Lock(); fn(f); f.mu.Unlock() }

func setup(t *testing.T, ing Ingestion) (*Supervisor, *clock, *sink) {
	t.Helper()
	c := &clock{t: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	k := &sink{}
	s := &Supervisor{Sink: k, Now: c.now}
	s.Register(ing)
	stopAtEnd(t, s)
	return s, c, k
}

// stopAtEnd drops every ingestion when the test ends. A failing probe is
// retried at every check, and its own recheck is one, so an ingestion left
// registered keeps probing for the rest of the test binary: under -count
// those loops piled up to 30k goroutines and 2.4 GB (FEN-799).
func stopAtEnd(t *testing.T, s *Supervisor) {
	t.Cleanup(func() {
		for _, k := range s.Keys() {
			s.Unregister(k)
		}
	})
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func only(s *Supervisor) Status { return s.Status("")[0] }

func spec() Spec {
	return Spec{Name: "test", Project: "p", Cadence: 5 * time.Minute, MaxRun: time.Minute}
}

// settle waits until no run is in flight and the probe has answered.
func settle(t *testing.T, s *Supervisor) {
	t.Helper()
	eventually(t, "run and probe to finish", func() bool {
		st := only(s)
		return st.Running.IsZero() && st.Probe != nil
	})
	s.Check(context.Background())
}

func TestHealthyRunIsOK(t *testing.T) {
	f := &fake{spec: spec(), items: []int{4}}
	s, _, k := setup(t, f)
	s.Check(context.Background())
	settle(t, s)
	st := only(s)
	if st.Health != OK || st.Last == nil || !st.Last.OK || st.Last.Items != 4 {
		t.Fatalf("status %+v", st)
	}
	if k.alertCount() != 0 {
		t.Fatalf("alerts %v", k.alerts)
	}
}

func TestHungRunIsKilledAndDown(t *testing.T) {
	f := &fake{spec: spec(), block: true}
	s, c, k := setup(t, f)
	s.Check(context.Background())
	eventually(t, "probe", func() bool { return only(s).Probe != nil })
	if st := only(s); st.Running.IsZero() || st.Health != Starting {
		t.Fatalf("status before the max %+v", st)
	}
	c.add(90 * time.Second)
	s.Check(context.Background())
	eventually(t, "killed run to return", func() bool { return only(s).Running.IsZero() })
	st := only(s)
	if st.Health != Down || !strings.Contains(st.Reason, "hung") || st.Kills != 1 {
		t.Fatalf("status %+v", st)
	}
	if st.Last == nil || st.Last.OK || !strings.Contains(st.Last.Error, "killed") {
		t.Fatalf("heartbeat %+v", st.Last)
	}
	if k.alertCount() != 1 || k.lastAlert().Health != Down {
		t.Fatalf("alerts %+v", k.alerts)
	}
	if !strings.Contains(strings.Join(k.lastAlert().Logs, "\n"), "killed") {
		t.Fatalf("the alert carries no logs: %v", k.lastAlert().Logs)
	}
	// It stays down without another alert until a run succeeds.
	s.Check(context.Background())
	if k.alertCount() != 1 {
		t.Fatalf("alerted again: %d", k.alertCount())
	}
	f.set(func(f *fake) { f.block = false })
	c.add(5 * time.Minute)
	s.Check(context.Background())
	settle(t, s)
	if st := only(s); st.Health != OK {
		t.Fatalf("after a good run %+v", st)
	}
}

func TestHungRunThatIgnoresItsContextIsAbandoned(t *testing.T) {
	f := &fake{spec: spec(), deaf: true}
	s, c, _ := setup(t, f)
	s.grace = 20 * time.Millisecond
	s.Check(context.Background())
	c.add(2 * time.Minute)
	s.Check(context.Background())
	eventually(t, "abandon", func() bool { return only(s).Running.IsZero() })
	if st := only(s); st.Health != Down || st.Last == nil || !strings.Contains(st.Last.Error, "abandoned") {
		t.Fatalf("status %+v", st)
	}
	// The next run starts on cadence despite the stuck goroutine.
	f.set(func(f *fake) { f.deaf = false })
	c.add(5 * time.Minute)
	s.Check(context.Background())
	settle(t, s)
	if st := only(s); st.Health != OK {
		t.Fatalf("status %+v", st)
	}
}

func TestHungCommandKillsItsProcessGroup(t *testing.T) {
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "pid")
	cmd := Command{Def: spec(), RunArgs: []string{"sh", "-c", "sleep 60 & echo $! > " + pidfile + "; wait"}}
	s, c, k := setup(t, cmd)
	s.Check(context.Background())
	var child int
	eventually(t, "the child to start", func() bool {
		raw, err := os.ReadFile(pidfile)
		child, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
		return err == nil && child > 0
	})
	c.add(2 * time.Minute)
	s.Check(context.Background())
	eventually(t, "the run to return", func() bool { return only(s).Running.IsZero() })
	eventually(t, "the child to die", func() bool {
		return errors.Is(syscall.Kill(child, 0), syscall.ESRCH) || zombie(child)
	})
	if st := only(s); st.Health != Down || k.alertCount() != 1 {
		t.Fatalf("status %+v alerts %d", st, k.alertCount())
	}
}

func zombie(pid int) bool {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	fields := strings.Fields(string(raw))
	return len(fields) > 2 && fields[2] == "Z"
}

func TestCommandItemsAndFailure(t *testing.T) {
	ok := Command{Def: spec(), RunArgs: []string{"sh", "-c", `echo looking; echo '{"items": 7}'`}}
	res, err := ok.Run(context.Background())
	if err != nil || res.Items != 7 || !strings.Contains(res.Output, "looking") {
		t.Fatalf("res %+v err %v", res, err)
	}
	bare := Command{Def: spec(), RunArgs: []string{"sh", "-c", "echo 3"}}
	if res, err := bare.Run(context.Background()); err != nil || res.Items != 3 {
		t.Fatalf("res %+v err %v", res, err)
	}
	bad := Command{Def: spec(), RunArgs: []string{"sh", "-c", "echo ssh: connect refused; exit 255"}, ProbeArgs: []string{"sh", "-c", "exit 1"}}
	if _, err := bad.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Fatalf("err %v", err)
	}
	if err := bad.Probe(context.Background()); err == nil {
		t.Fatal("probe passed")
	}
}

func TestMissingHeartbeatIsDown(t *testing.T) {
	sp := spec()
	sp.MaxRun = time.Hour // the run is slow, not hung
	f := &fake{spec: sp, items: []int{2}}
	s, c, k := setup(t, f)
	s.Check(context.Background())
	settle(t, s)
	f.set(func(f *fake) { f.block = true })
	c.add(5 * time.Minute)
	s.Check(context.Background()) // starts a run that never reports
	c.add(4 * time.Minute)
	s.Check(context.Background())
	if st := only(s); st.Health != OK {
		t.Fatalf("9 min after the last heartbeat (cadence 5 min) %+v", st)
	}
	c.add(2 * time.Minute)
	s.Check(context.Background())
	st := only(s)
	if st.Health != Down || !strings.Contains(st.Reason, "no heartbeat") {
		t.Fatalf("status %+v", st)
	}
	if k.alertCount() != 1 {
		t.Fatalf("alerts %d", k.alertCount())
	}
}

func TestProbeFailureIsDegraded(t *testing.T) {
	f := &fake{spec: spec(), items: []int{1}, probe: errors.New("ssh: connect to host mac: Connection refused")}
	s, _, k := setup(t, f)
	s.Check(context.Background())
	settle(t, s)
	st := only(s)
	if st.Health != Degraded || !strings.Contains(st.Reason, "Connection refused") || st.Probe.OK {
		t.Fatalf("status %+v", st)
	}
	if k.alertCount() != 0 {
		t.Fatal("degraded wakes nobody")
	}
	f.set(func(f *fake) { f.probe = nil })
	s.Check(context.Background()) // a failing probe is retried every round
	eventually(t, "probe ok", func() bool { p := only(s).Probe; return p != nil && p.OK })
	s.Check(context.Background())
	if st := only(s); st.Health != OK {
		t.Fatalf("after the probe recovered %+v", st)
	}
}

func TestProbeThatHangsTimesOut(t *testing.T) {
	sp := spec()
	sp.ProbeTimeout = 50 * time.Millisecond
	cmd := Command{Def: sp, RunArgs: []string{"sh", "-c", "echo 1"}, ProbeArgs: []string{"sleep", "30"}}
	s, _, _ := setup(t, cmd)
	s.Check(context.Background())
	settle(t, s)
	if st := only(s); st.Health != Degraded {
		t.Fatalf("status %+v", st)
	}
}

func TestIdleIsSuspicious(t *testing.T) {
	sp := spec()
	sp.IdleAfter = 30 * time.Minute
	items := []int{10, 10, 10, 10, 10, 10, 10, 10, 10, 0}
	f := &fake{spec: sp, items: items}
	s, c, k := setup(t, f)
	for i := 0; i < 16; i++ {
		s.Check(context.Background())
		settle(t, s)
		if i < 13 && only(s).Health == Suspicious {
			t.Fatalf("suspicious after run %d (%d min idle)", i, (i-8)*5)
		}
		c.add(5 * time.Minute)
	}
	st := only(s)
	if st.Health != Suspicious || !strings.Contains(st.Reason, "idle") {
		t.Fatalf("status %+v", st)
	}
	if k.alertCount() != 1 || k.lastAlert().Output != "fetched 0" {
		t.Fatalf("alerts %+v", k.alerts)
	}
}

// FEN-799: a check that read the clock before a newer check ran must not
// apply its older judgement after it. The recheck that ends a run used to
// read the time outside the lock: when it got the lock late, it judged the
// idle ingestion at 07:05 after the 07:10 check had found it suspicious and
// alerted, set it back to ok, and the next check alerted a second time.
func TestLateCheckDoesNotUndoANewerJudgement(t *testing.T) {
	sp := spec()
	sp.IdleAfter = 30 * time.Minute
	f := &fake{spec: sp, items: []int{10, 10, 10, 10, 10, 10, 10, 10, 10, 0}}
	c := &clock{t: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
	k := &sink{}
	var (
		gateMu sync.Mutex
		gate   chan struct{} // while set, the next clock read waits on it
		read   = make(chan struct{}, 1)
	)
	s := &Supervisor{Sink: k, Now: func() time.Time {
		now := c.now()
		gateMu.Lock()
		g := gate
		gate = nil
		gateMu.Unlock()
		if g != nil {
			read <- struct{}{}
			<-g // the reader is preempted after reading the clock
		}
		return now
	}}
	s.Register(f)
	stopAtEnd(t, s)
	// 06:00 to 07:05: ten runs with items, then zeros, still within IdleAfter.
	for range 14 {
		s.Check(context.Background())
		settle(t, s)
		if only(s).Health == Suspicious {
			t.Fatalf("suspicious too early at %s", c.now().Format("15:04"))
		}
		c.add(5 * time.Minute)
	}
	c.add(-5 * time.Minute) // back to 07:05, the last round's time
	release := make(chan struct{})
	gateMu.Lock()
	gate = release
	gateMu.Unlock()
	late := make(chan struct{})
	go func() { s.Check(context.Background()); close(late) }() // reads 07:05, then stalls
	<-read
	c.add(5 * time.Minute) // 07:10: idle for 30 minutes
	newer := make(chan struct{})
	go func() { s.Check(context.Background()); close(newer) }()
	select {
	case <-newer: // the clock was read outside the lock: the newer check ran first
	case <-time.After(200 * time.Millisecond): // it waits for the lock the late one holds
	}
	close(release)
	<-late
	<-newer
	settle(t, s)
	st := only(s)
	if st.Health != Suspicious {
		t.Fatalf("a late check moved health back: %+v", st)
	}
	if k.alertCount() != 1 {
		t.Fatalf("alerted %d times, want 1", k.alertCount())
	}
}

func TestLowVolumeIsSuspicious(t *testing.T) {
	items := []int{100, 90, 110, 100, 95, 105, 100, 2, 1, 3}
	f := &fake{spec: spec(), items: items}
	s, c, _ := setup(t, f)
	for range items {
		s.Check(context.Background())
		settle(t, s)
		c.add(5 * time.Minute)
	}
	st := only(s)
	if st.Health != Suspicious || !strings.Contains(st.Reason, "low volume") {
		t.Fatalf("status %+v", st)
	}
}

func TestNothingUsuallyIsNotIdle(t *testing.T) {
	sp := spec()
	sp.IdleAfter = 10 * time.Minute
	f := &fake{spec: sp, items: []int{0}}
	s, c, _ := setup(t, f)
	for range 12 {
		s.Check(context.Background())
		settle(t, s)
		c.add(5 * time.Minute)
	}
	if st := only(s); st.Health != OK {
		t.Fatalf("a source that is usually empty %+v", st)
	}
}

func TestRestartKillsAndRunsAgain(t *testing.T) {
	sp := spec()
	sp.MaxRun = time.Hour
	f := &fake{spec: sp, block: true}
	s, _, _ := setup(t, f)
	s.Check(context.Background())
	f.set(func(f *fake) { f.block = false; f.items = []int{5} })
	if err := s.Restart(context.Background(), sp.Key()); err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	if st := only(s); st.Health != OK || st.Last.Items != 5 {
		t.Fatalf("status %+v", st)
	}
}

func TestEveryRunIsReportedWithItsCounts(t *testing.T) {
	f := &fake{spec: spec(), items: []int{3}}
	s, c, k := setup(t, f)
	for range 3 {
		s.Check(context.Background())
		settle(t, s)
		c.add(5 * time.Minute)
	}
	k.mu.Lock()
	n := len(k.changes)
	k.mu.Unlock()
	if n < 3 {
		t.Fatalf("only %d status updates for 3 runs", n)
	}
	if st := only(s); len(st.Runs) != 3 || st.Runs[2].Items != 3 {
		t.Fatalf("runs %+v", st.Runs)
	}
}

// FEN-457: a new ingestion whose first run is hours away is still handed
// to the sink at its first check, with when that run is due.
func TestNewIngestionIsReportedBeforeItsFirstRun(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 1, 11, 58, 0, 0, time.UTC)}
	k := &sink{}
	s := &Supervisor{Sink: k, Now: c.now}
	start := c.now().Add(6 * time.Hour)
	s.Register(&fake{spec: Spec{Name: "ci", Project: "p", Cadence: time.Hour, Start: start}})
	stopAtEnd(t, s)
	s.Check(context.Background())
	k.mu.Lock()
	got := append([]Status(nil), k.changes...)
	k.mu.Unlock()
	if len(got) != 1 || got[0].Health != Starting || got[0].Last != nil || !got[0].Next.Equal(start) {
		t.Fatalf("changes %+v", got)
	}
	// Nothing new on the next round: not reported again.
	c.add(15 * time.Second)
	s.Check(context.Background())
	k.mu.Lock()
	n := len(k.changes)
	k.mu.Unlock()
	if n != 1 {
		t.Fatalf("reported %d times", n)
	}
}
