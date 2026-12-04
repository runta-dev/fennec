package threadscheduler

import (
	"context"
	"path/filepath"
	"sync"
)

// ServiceKeeper lets a long-lived serve call EnsureService on every board
// connection but only touch systemd when the stable binary link has moved
// since the last success. A deploy that switches the link after serve has
// started therefore still moves the scheduler to the new binary (FEN-656).
type ServiceKeeper struct {
	mu      sync.Mutex
	ensured string
	// ensure defaults to EnsureService; tests replace it.
	ensure func(context.Context, string) error
}

func (k *ServiceKeeper) Ensure(ctx context.Context, home string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	binary, err := filepath.EvalSymlinks(filepath.Join(home, ".local/fennec/bin/fennec-terminal"))
	if err == nil && binary == k.ensured {
		return nil
	}
	ensure := k.ensure
	if ensure == nil {
		ensure = EnsureService
	}
	if err := ensure(ctx, home); err != nil {
		return err
	}
	k.ensured = binary
	return nil
}
