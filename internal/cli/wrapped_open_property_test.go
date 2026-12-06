package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"
	"fennec/internal/wrapped"
)

// wrapped.open answers at once while the run is still collecting, every
// further open during that run returns the same running job, and only one
// collection happens.
func TestPropertyWrappedOpenReturnsAtOnceAndCoalesces(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		f := newAskFake(t, "", false)
		started := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		defer releaseOnce.Do(func() { close(release) })
		var collects atomic.Int32
		f.io.collect = func(string, wrapped.Options) wrapped.Report {
			if collects.Add(1) == 1 {
				close(started)
			}
			<-release
			report := wrapped.Report{Year: 2026, Agents: map[string]wrapped.Stats{"claude": {Sessions: 1}}}
			_ = report.ApplyPasted(nil)
			return report
		}
		runner := &wrappedRunner{io: f.io, logPath: filepath.Join(t.TempDir(), "wrapped-launch.log"), now: time.Now}
		open := func(ask bool) (wrappedStatusView, error) {
			type reply struct {
				view any
				err  error
			}
			replies := make(chan reply, 1)
			go func() {
				view, err := runner.open(context.Background(), json.RawMessage(fmt.Sprintf(`{"read_consent":true,"ask_agents":%t}`, ask)))
				replies <- reply{view, err}
			}()
			select {
			case got := <-replies:
				view, _ := got.view.(wrappedStatusView)
				return view, got.err
			case <-time.After(500 * time.Millisecond):
				releaseOnce.Do(func() { close(release) })
				<-replies
				return wrappedStatusView{}, fmt.Errorf("wrapped.open waited for the run to finish")
			}
		}
		firstAsk := r.Intn(2) == 0
		first, err := open(firstAsk)
		if err != nil || first.State != "running" || first.AskAgents != firstAsk {
			t.Fatalf("first open: %+v %v", first, err)
		}
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("the run never started collecting")
		}
		for i := r.Intn(5); i > 0; i-- {
			again, err := open(r.Intn(2) == 0)
			if err != nil || again.State != "running" || again.StartedAt != first.StartedAt || again.AskAgents != firstAsk {
				t.Fatalf("open during the run: %+v %v, first %+v", again, err, first)
			}
		}
		releaseOnce.Do(func() { close(release) })
		done := waitWrappedJob(runner, 2*time.Second)
		if done.State == "running" || collects.Load() != 1 {
			t.Fatalf("after the run: %+v with %d collections", done, collects.Load())
		}
	})
}
