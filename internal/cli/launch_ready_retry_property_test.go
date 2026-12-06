package cli

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/proptest"
)

// fen launch resends a launch only while the daemon refused it before
// anything started, with bounded backoff, and never repeats one whose
// outcome is unknown.
func TestPropertyLaunchWhenReadyRetriesOnlyRefusalsBeforeStart(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		retryable := r.Intn(8)
		outcomes := make([]string, 0, retryable+1)
		for range retryable {
			outcomes = append(outcomes, proptest.Pick(r, "runtime_unavailable", "not_ready"))
		}
		outcomes = append(outcomes, proptest.Pick(r, "ok", "launch_refused", "launch_failed", "session_conflict", "connection_lost"))
		reason := proptest.Word(r, 10)
		expired := r.Intn(4) == 0
		deadline := time.Now().Add(time.Hour)
		if expired {
			deadline = time.Now()
		}
		calls := 0
		launch := func() error {
			outcome := outcomes[min(calls, len(outcomes)-1)]
			calls++
			switch outcome {
			case "ok":
				return nil
			case "connection_lost":
				return errors.New("control connection closed")
			}
			return &control.Fault{Code: outcome, Message: reason}
		}
		var delays []time.Duration
		err := launchWhenReady(launch, "s-"+proptest.Word(r, 6), deadline, func(d time.Duration) { delays = append(delays, d) })

		wantCalls, final := len(outcomes), outcomes[len(outcomes)-1]
		if expired && retryable > 0 {
			wantCalls, final = 1, "expired"
		}
		if calls != wantCalls || len(delays) != wantCalls-1 {
			t.Fatalf("outcomes %v expired=%v: %d calls, %d waits", outcomes, expired, calls, len(delays))
		}
		for _, d := range delays {
			if d <= 0 || d > 2*time.Second {
				t.Fatalf("outcomes %v: wait %v", outcomes, delays)
			}
		}
		message := ""
		if err != nil {
			message = err.Error()
		}
		switch final {
		case "ok":
			if err != nil {
				t.Fatalf("outcomes %v: %v", outcomes, err)
			}
		case "expired", "launch_refused":
			if err == nil || !strings.Contains(message, "was not started") || !strings.Contains(message, reason) || strings.Contains(message, "not confirmed") {
				t.Fatalf("outcomes %v expired=%v: %q, want not started", outcomes, expired, message)
			}
		default:
			if err == nil || !strings.Contains(message, "not confirmed") || strings.Contains(message, "was not started") {
				t.Fatalf("outcomes %v: %q, want not confirmed", outcomes, message)
			}
		}
	})
}
