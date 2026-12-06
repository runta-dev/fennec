package localssh

import (
	"math/rand"
	"sync"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A shutdown drain waits for in-flight relay commands that finish within its
// limit and counts exactly those as preserved and the rest as interrupted.
func TestPropertyRelayDrainPreservesCommandsThatFinishInTime(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		drain := NewRelayDrain()
		finishing, stuck := r.Intn(5), r.Intn(3)
		if r.Intn(2) == 0 {
			stuck = 0
		}
		for range finishing + stuck {
			drain.BeginCommand()
		}
		var wg sync.WaitGroup
		for range finishing {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-drain.Channel()
				drain.EndCommand()
			}()
		}
		limit := 2 * time.Second
		if stuck > 0 {
			limit = 50 * time.Millisecond
		}
		result := drain.Drain(limit)
		wg.Wait()
		if result.Initial != finishing+stuck || result.Preserved != finishing || result.Interrupted != stuck || result.TimedOut != (stuck > 0) {
			t.Fatalf("finishing=%d stuck=%d: %+v", finishing, stuck, result)
		}
		if !drain.Draining() {
			t.Fatal("drain not marked")
		}
		select {
		case <-drain.Done():
		default:
			t.Fatal("drain finished without closing Done")
		}
		if again := drain.Drain(limit); again != result {
			t.Fatalf("second drain %+v, first %+v", again, result)
		}
		for range stuck {
			drain.EndCommand()
		}
		if drain.Active() != 0 {
			t.Fatalf("active %d after every command ended", drain.Active())
		}
	})
}
