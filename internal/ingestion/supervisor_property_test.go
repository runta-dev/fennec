package ingestion

import (
	"context"
	"errors"
	"math/rand"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"
)

type shutdownFake struct {
	spec    Spec
	succeed bool
	runs    atomic.Int32
}

func (f *shutdownFake) Spec() Spec                      { return f.spec }
func (f *shutdownFake) Probe(ctx context.Context) error { return nil }
func (f *shutdownFake) Run(ctx context.Context) (Result, error) {
	f.runs.Add(1)
	<-ctx.Done()
	if f.succeed {
		return Result{Items: 1}, nil
	}
	return Result{}, ctx.Err()
}

// Once the supervisor's context ends, runs it stops record no heartbeat and
// no new run starts, whatever the ingestions return.
func TestPropertySupervisorShutdownRecordsNoRuns(t *testing.T) {
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		c := &clock{t: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
		s := &Supervisor{Sink: &sink{}, Now: c.now, Tick: time.Hour}
		stopAtEnd(t, s)
		var fakes []*shutdownFake
		for i := range 1 + r.Intn(4) {
			f := &shutdownFake{spec: Spec{Name: "ing" + strconv.Itoa(i), Project: "p", Cadence: time.Duration(1+r.Intn(10)) * time.Minute}, succeed: r.Intn(2) == 0}
			fakes = append(fakes, f)
			s.Register(f)
		}
		ctx, cancel := context.WithCancel(context.Background())
		stopped := make(chan struct{})
		go func() { s.Run(ctx); close(stopped) }()
		eventually(t, "every run to start", func() bool {
			for _, f := range fakes {
				if f.runs.Load() == 0 {
					return false
				}
			}
			return true
		})
		cancel()
		<-stopped
		for range 1 + r.Intn(3) {
			c.add(time.Hour)
			s.Check(ctx)
		}
		eventually(t, "runs to return", func() bool {
			for _, st := range s.Status("") {
				if !st.Running.IsZero() {
					return false
				}
			}
			return true
		})
		for _, st := range s.Status("") {
			if st.Last != nil || len(st.Runs) != 0 {
				t.Fatalf("%s recorded a run after shutdown: %+v", st.Name, st.Runs)
			}
		}
		for _, f := range fakes {
			if n := f.runs.Load(); n != 1 {
				t.Fatalf("%s ran %d times, want 1", f.spec.Name, n)
			}
		}
	})
}

// Every clock read happens while the supervisor lock is held, so judgements
// apply in the order their times were read.
func TestPropertySupervisorReadsClockUnderLock(t *testing.T) {
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		c := &clock{t: time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)}
		var unlocked atomic.Int32
		s := &Supervisor{Sink: &sink{}}
		s.Now = func() time.Time {
			if s.mu.TryLock() {
				s.mu.Unlock()
				unlocked.Add(1)
			}
			return c.now()
		}
		stopAtEnd(t, s)
		var fakes []*fake
		for i := range 1 + r.Intn(3) {
			f := &fake{spec: Spec{Name: "ing" + strconv.Itoa(i), Project: "p", Cadence: 5 * time.Minute, MaxRun: time.Minute}, items: []int{r.Intn(5), r.Intn(5)}}
			if r.Intn(3) == 0 {
				f.probe = errors.New("down")
			}
			fakes = append(fakes, f)
			s.Register(f)
		}
		var wg sync.WaitGroup
		for range 2 + r.Intn(10) {
			key := fakes[r.Intn(len(fakes))].spec.Key()
			switch r.Intn(5) {
			case 0:
				c.add(time.Duration(1+r.Intn(10)) * time.Minute)
			case 1:
				wg.Add(1)
				go func() { defer wg.Done(); s.Check(context.Background()) }()
			case 2:
				_ = s.Restart(context.Background(), key)
			case 3:
				_, _ = s.ProbeNow(context.Background(), key)
			default:
				s.Check(context.Background())
			}
		}
		wg.Wait()
		eventually(t, "runs to finish", func() bool {
			for _, st := range s.Status("") {
				if !st.Running.IsZero() {
					return false
				}
			}
			return true
		})
		if n := unlocked.Load(); n != 0 {
			t.Fatalf("the clock was read %d times without the supervisor lock", n)
		}
	})
}
