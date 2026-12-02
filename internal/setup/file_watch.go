package setup

import (
	"context"
	"time"

	"fennec/internal/filewatch"
)

// WatchFiles is filewatch.Watch: a signal when any of paths is created,
// written, replaced or removed.
func WatchFiles(ctx context.Context, paths []string, poll time.Duration) <-chan struct{} {
	return filewatch.Watch(ctx, paths, poll)
}

func statSignature(path string) filewatch.Signature { return filewatch.Stat(path) }
