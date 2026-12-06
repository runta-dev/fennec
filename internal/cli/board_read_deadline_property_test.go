package cli

import (
	"context"
	"encoding/json"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/proptest"
)

// A board read keeps the caller's whole deadline: the daemon is told the
// remaining time and gives its handler that budget, capped at the maximum.
func TestPropertyBoardReadKeepsCallerDeadline(t *testing.T) {
	type call struct {
		timeoutMS int64
		budget    time.Duration
	}
	got := make(chan call, 1)
	client := serveBoardForTest(t, map[string]control.Handler{
		"board.call": func(ctx context.Context, raw json.RawMessage) (any, error) {
			var params struct {
				TimeoutMS int64 `json:"timeout_ms"`
			}
			json.Unmarshal(raw, &params)
			deadline, _ := ctx.Deadline()
			got <- call{params.TimeoutMS, time.Until(deadline)}
			return "ok", nil
		},
	})
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		ctx, timeout := context.Background(), time.Duration(0)
		if r.Intn(5) > 0 {
			timeout = time.Second + time.Duration(r.Int63n(int64(15*time.Minute/time.Millisecond)))*time.Millisecond
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		sent, budget := timeout, min(timeout, control.BoardMaxTimeout)
		if timeout == 0 {
			sent, budget = control.BoardDefaultTimeout, control.BoardDefaultTimeout
		}
		var result string
		if err := callBoardWaiting(ctx, client, "board.call", map[string]any{"method": "GET", "path": "/v1/projects/p/requests/" + proptest.Word(r, 4)}, &result); err != nil {
			t.Fatalf("caller timeout %s: %v", timeout, err)
		}
		seen := <-got
		slack := 2 * time.Second
		if sentMS := time.Duration(seen.timeoutMS) * time.Millisecond; sentMS > sent || sentMS < sent-slack {
			t.Fatalf("caller timeout %s: sent timeout_ms %d, want about %s", timeout, seen.timeoutMS, sent)
		}
		if seen.budget > budget || seen.budget < budget-slack {
			t.Fatalf("caller timeout %s: handler budget %s, want about %s", timeout, seen.budget, budget)
		}
	})
}
