package threadrunner

import (
	"context"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A paste placeholder that never leaves the input box gets at most
// maxPlaceholderResubmits Enters when fen typed it, and none when it did not.
func TestPropertyPlaceholderEntersAreBoundedAndOwned(t *testing.T) {
	window, poll, resubmit := confirmWindow, confirmPoll, resubmitAfter
	t.Cleanup(func() { confirmWindow, confirmPoll, resubmitAfter = window, poll, resubmit })
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		confirmWindow = time.Duration(30+r.Intn(20)) * time.Millisecond
		confirmPoll = time.Millisecond
		resubmitAfter = time.Duration(r.Intn(2)) * time.Millisecond
		agent := &fakeAgent{persist: true, readable: true, pending: true, turn: uint64(r.Intn(5)),
			status: proptest.Pick(r, "", "idle", "done"), statusless: r.Intn(2) == 0, chrome: proptest.Pick(r, "", "Working...\n", "  esc to interrupt\n")}
		owned := r.Intn(2) == 0
		if err := confirmSubmitted(context.Background(), agent.query, "terminal-1", agent.turn, owned); err == nil {
			t.Fatal("a placeholder that never left was confirmed")
		}
		if !owned && agent.presses != 0 {
			t.Fatalf("pressed Enter %d times on a draft fen did not type", agent.presses)
		}
		if agent.presses > maxPlaceholderResubmits {
			t.Fatalf("pressed Enter %d times, more than %d", agent.presses, maxPlaceholderResubmits)
		}
	})
}
