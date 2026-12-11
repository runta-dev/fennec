package localssh

import (
	"context"
	"io"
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

type cancelOnWrite struct{ fn func() }

func (w cancelOnWrite) Write(p []byte) (int, error) {
	w.fn()
	return len(p), nil
}

func TestRunWithApprovalStopsWhenCanceledBeforeServe(t *testing.T) {
	for _, preCanceled := range []bool{false, true} {
		dir := t.TempDir()
		ctx, cancel := context.WithCancel(context.Background())
		inReader, inWriter := io.Pipe()
		stop := context.AfterFunc(ctx, func() { inWriter.Close(); inReader.Close() })
		if preCanceled {
			cancel()
		}
		done := make(chan error, 1)
		go func() {
			done <- RunWithApproval(ctx, dir, inReader, cancelOnWrite{func() {
				cancel()
				time.Sleep(10 * time.Millisecond)
			}}, false)
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("preCanceled=%v: RunWithApproval returned %v", preCanceled, err)
			}
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatalf("preCanceled=%v: RunWithApproval hung after cancel before Serve", preCanceled)
		}
		stop()
		inWriter.Close()
		inReader.Close()
	}
}
