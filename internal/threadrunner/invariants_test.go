package threadrunner

import (
	"sync"
	"sync/atomic"
	"testing"

	"fennec/internal/board"
)

// INV-R2 (docs/invariants/README.md): a run's input is begun at most once:
// of any number of concurrent beginDelivery calls for one session exactly
// one wins, and none wins after it, pending or done.
func TestBeginDeliveryWinsOncePerSession(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	const session = "0123456789abcdef0123456789abcdef"
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if beginDelivery(store, session) == nil {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("INV-R2: %d concurrent deliveries began", wins.Load())
	}
	if err := finishDelivery(store, session); err != nil {
		t.Fatal(err)
	}
	if beginDelivery(store, session) == nil {
		t.Fatal("INV-R2: a delivered run's input began again")
	}
}
