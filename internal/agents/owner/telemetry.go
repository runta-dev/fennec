package owner

import (
	"context"
	"sync"
	"time"

	"fennec/internal/board"
	"fennec/internal/telemetry"
)

type traceContextKey struct{}

type tracedWake struct {
	trace     telemetry.Trace
	started   int // run's calls_started when this trace joined (FEN-1100)
	completed int // run's calls_completed when this trace joined (FEN-1100)
	replies   int // persisted replies since this trace joined
}

type runTraces struct {
	mu        sync.Mutex
	runID     string
	items     []tracedWake
	started   int
	completed int
}

func tracesIn(ctx context.Context) *runTraces {
	traces, _ := ctx.Value(traceContextKey{}).(*runTraces)
	return traces
}

func (traces *runTraces) add(messages []board.MainMessage) {
	if traces == nil {
		return
	}
	traces.mu.Lock()
	defer traces.mu.Unlock()
	for _, message := range messages {
		trace := message.Trace
		if trace.MessageID == "" {
			continue
		}
		found := false
		for _, existing := range traces.items {
			if existing.trace.MessageID == trace.MessageID {
				found = true
				break
			}
		}
		if found {
			continue
		}
		trace.RunID = traces.runID
		traces.items = append(traces.items, tracedWake{
			trace:     trace,
			started:   traces.started,
			completed: traces.completed,
		})
		trace.Record("owner_wake", time.UnixMilli(trace.SentAt), nil)
	}
}

func (traces *runTraces) snapshot() []telemetry.Trace {
	if traces == nil {
		return nil
	}
	traces.mu.Lock()
	defer traces.mu.Unlock()
	out := make([]telemetry.Trace, len(traces.items))
	for i, item := range traces.items {
		out[i] = item.trace
	}
	return out
}

func (traces *runTraces) record(event string, started time.Time, err error) {
	if traces == nil {
		return
	}
	type emission struct {
		trace     telemetry.Trace
		started   int
		completed int
		first     bool
	}
	traces.mu.Lock()
	if event == "owner_model_started" {
		traces.started++
	}
	if event == "owner_model_finished" {
		traces.completed++
	}
	called, completed := traces.started, traces.completed
	emissions := make([]emission, len(traces.items))
	for i := range traces.items {
		item := &traces.items[i]
		e := emission{
			trace:     item.trace,
			started:   called,
			completed: completed,
		}
		if event == "owner_reply_persisted" {
			if err == nil {
				item.replies++
				e.first = item.replies == 1
			}
			e.started = max(0, called-item.started)
			e.completed = max(0, completed-item.completed)
		}
		emissions[i] = e
	}
	traces.mu.Unlock()
	for _, e := range emissions {
		fields := e.trace.Fields()
		switch event {
		case "owner_run_started", "owner_run_finished", "owner_model_started", "owner_model_finished":
			fields["calls_started"], fields["calls_completed"] = e.started, e.completed
		case "owner_reply_persisted":
			// FEN-1040, FEN-1100: the model calls since this trace joined the
			// run, and whether this is its first reply: wake to first reply in rounds.
			fields["calls_started"], fields["calls_completed"], fields["first"] = e.started, e.completed, e.first
		}
		telemetry.Lifecycle(event, started, err, fields)
	}
}

func (traces *runTraces) usage(calls, missing int, written bool, err error) {
	for _, trace := range traces.snapshot() {
		fields := trace.Fields()
		fields["calls_with_usage"], fields["missing_usage"], fields["usage_written"] = calls-missing, missing, written
		telemetry.Lifecycle("owner_usage_finished", time.Now(), err, fields)
	}
}
