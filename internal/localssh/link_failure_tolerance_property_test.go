package localssh

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A verified relay link is torn down only after linkUnhealthyAfter consecutive
// failed probes, while a link that never verified is torn down once its first
// probe has run out of time linkFirstProbeAttempts times.
func TestPropertyVerifiedLinkSurvivesIsolatedSlowProbes(t *testing.T) {
	previous := linkProbeInterval
	linkProbeInterval = time.Millisecond
	defer func() { linkProbeInterval = previous }()
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		script := make([]bool, 1+r.Intn(9))
		for i := range script {
			script[i] = r.Intn(3) != 0
		}
		want, verified, failures := -1, false, 0
		for i, ok := range script {
			if ok {
				verified, failures = true, 0
				continue
			}
			failures++
			if (!verified && failures >= linkFirstProbeAttempts) || failures >= linkUnhealthyAfter {
				want = i + 1
				break
			}
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		calls := 0
		config := LinkConfig{Health: func(context.Context, LinkHealth) error {
			calls++
			if calls > len(script) {
				cancel()
				return nil
			}
			if script[calls-1] {
				return nil
			}
			return fmt.Errorf("probe timed out")
		}}
		err := monitorLink(ctx, config, "aabbccdd", "Mac.local", func(string, string) {})
		if want < 0 {
			if !errors.Is(err, context.Canceled) || calls != len(script)+1 {
				t.Fatalf("script %v: link ended after %d probes: %v", script, calls, err)
			}
			return
		}
		if !errors.Is(err, errMacUnreachable) || calls != want {
			t.Fatalf("script %v: torn down after %d probes (%v), want %d", script, calls, err, want)
		}
	})
}
