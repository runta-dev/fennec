package owner

import (
	"context"
	"sync"
	"time"

	"fennec/internal/board"
	"fennec/internal/telemetry"
)

type traceContextKey struct{}

type runTraces struct {
	mu        sync.Mutex
	runID     string
	items     []telemetry.Trace
	started   int
	completed int
	replies   int // persisted replies, for first on owner_reply_persisted (FEN-1040)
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
			if existing.MessageID == trace.MessageID {
				found = true
				break
			}
		}
		if found {
			continue
		}
		trace.RunID = traces.runID
		traces.items = append(traces.items, trace)
		trace.Record("owner_wake", time.UnixMilli(trace.SentAt), nil)
	}
}

func (traces *runTraces) snapshot() []telemetry.Trace {
	if traces == nil {
		return nil
	}
	traces.mu.Lock()
	defer traces.mu.Unlock()
	return append([]telemetry.Trace(nil), traces.items...)
}

func (traces *runTraces) record(event string, started time.Time, err error) {
	if traces == nil {
		return
	}
	traces.mu.Lock()
	if event == "owner_model_started" {
		traces.started++
	}
	if event == "owner_model_finished" {
		traces.completed++
	}
	first := false
	if event == "owner_reply_persisted" && err == nil {
		traces.replies++
		first = traces.replies == 1
	}
	called, completed := traces.started, traces.completed
	traces.mu.Unlock()
	for _, trace := range traces.snapshot() {
		fields := trace.Fields()
		switch event {
		case "owner_run_started", "owner_run_finished", "owner_model_started", "owner_model_finished":
			fields["calls_started"], fields["calls_completed"] = called, completed
		case "owner_reply_persisted":
			// FEN-1040: the model calls it took to get here, and whether
			// it is the run's first reply: wake to first reply in rounds.
			fields["calls_started"], fields["calls_completed"], fields["first"] = called, completed, first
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
