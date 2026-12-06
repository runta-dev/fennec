package terminalstream

import (
	"math/rand"
	"slices"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// After any history of round trips, a terminal stream admits frames up to 1.5
// x the paced output rate x the smallest round trip measured in the last ten
// seconds (16 KiB before the first, clamped to 8..64 KiB) and holds the next
// byte, while an idle stream always admits the next frame.
func TestPropertyWireWindowFollowsOwnRoundTrip(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		clock := time.Unix(1_800_000_000, 0)
		w := newWireWindow()
		w.now = func() time.Time { return clock }
		admitted := func(encoded int, wait time.Duration) bool {
			done := make(chan bool, 1)
			go func() { done <- w.reserve(encoded, encoded) }()
			select {
			case ok := <-done:
				return ok
			case <-time.After(wait):
				return false
			}
		}
		var recent []time.Duration
		for range r.Intn(6) {
			if r.Intn(3) == 0 {
				clock = clock.Add(11 * time.Second)
				recent = nil
			}
			clock = clock.Add(time.Duration(r.Intn(500)) * time.Millisecond)
			frame := 1 + r.Intn(outputWireWindowMax)
			if !admitted(frame, time.Second) {
				t.Fatalf("idle stream held a %d-byte frame", frame)
			}
			rtt := time.Duration(1+r.Intn(400)) * time.Millisecond
			clock = clock.Add(rtt)
			w.ack(frame)
			recent = append(recent, rtt)
		}
		want := outputWireWindow
		if len(recent) > 0 {
			want = int(wireWindowGain * outputRate * slices.Min(recent).Seconds())
			want = max(outputWireWindowMin, min(outputWireWindowMax, want))
		}
		defer w.close()
		if !admitted(1, time.Second) || !admitted(want-1, time.Second) {
			t.Fatalf("round trips %v: window held frames before %d bytes", recent, want)
		}
		if admitted(1, 10*time.Millisecond) {
			t.Fatalf("round trips %v: window admitted more than %d bytes", recent, want)
		}
	})
}
