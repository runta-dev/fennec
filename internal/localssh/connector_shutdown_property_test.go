package localssh

import (
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Connector shutdown returns only after every admitted session handler has
// left, and refuses handlers that arrive once shutdown has begun.
func TestPropertyConnectorShutdownWaitsForRunningHandlers(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		var handlers activeHandlers
		running := 1 + r.Intn(4)
		for range running {
			if !handlers.enter() {
				t.Fatal("handler refused before shutdown")
			}
		}
		done := make(chan struct{})
		go func() { handlers.wait(time.Second); close(done) }()
		for handlers.enter() {
			handlers.leave()
		}
		for left := range running {
			select {
			case <-done:
				t.Fatalf("shutdown returned with %d of %d handlers still running", running-left, running)
			case <-time.After(time.Duration(1+r.Intn(2)) * time.Millisecond):
			}
			if handlers.enter() {
				t.Fatal("handler admitted after shutdown began")
			}
			handlers.leave()
		}
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("shutdown kept waiting after every handler left")
		}
	})
}
