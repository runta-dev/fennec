package threadscheduler

import (
	"context"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"
)

// startTrace times the steps of one session start (FEN-332: where the time
// between filing a request and its agent running goes). StartRun logs it as
// one line: "thread execution: FEN-12 running 1234 ms after filing: …".
type startTrace struct {
	mu    sync.Mutex
	last  time.Time
	steps []string
}

type traceKey struct{}

func withTrace(ctx context.Context) (context.Context, *startTrace) {
	t := &startTrace{last: time.Now()}
	return context.WithValue(ctx, traceKey{}, t), t
}

// mark records the time since the previous mark under name.
func mark(ctx context.Context, name string) {
	if t, ok := ctx.Value(traceKey{}).(*startTrace); ok {
		t.mu.Lock()
		now := time.Now()
		t.steps = append(t.steps, fmt.Sprintf("%s=%.0f", name, float64(now.Sub(t.last).Microseconds())/1000))
		t.last = now
		t.mu.Unlock()
	}
}

// note records a value that is not a duration (counts, sub-timings).
func note(ctx context.Context, name, value string) {
	if t, ok := ctx.Value(traceKey{}).(*startTrace); ok {
		t.mu.Lock()
		t.steps = append(t.steps, name+"="+value)
		t.mu.Unlock()
	}
}

func noteTimings(ctx context.Context, prefix string, timings map[string]float64) {
	names := make([]string, 0, len(timings))
	for name := range timings {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := []string{}
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s:%.0f", name, timings[name]))
	}
	if len(parts) > 0 {
		note(ctx, prefix, strings.Join(parts, ","))
	}
}

func (t *startTrace) log(ref string, sinceFiled time.Duration, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	outcome := "running"
	if err != nil {
		outcome = "failed"
	}
	log.Printf("thread execution: %s %s %d ms after filing: %s", ref, outcome, sinceFiled.Milliseconds(), strings.Join(t.steps, " "))
}
