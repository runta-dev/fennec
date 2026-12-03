package cli

import (
	"context"
	"errors"
	"testing"

	"fennec/internal/control"
)

// `fen model cursor` once printed only "control operation failed": the cloud
// computer's plain error became the daemon's generic fallback.
func TestModelFailureReachesThePersonReadable(t *testing.T) {
	cause := errors.New("operation not confirmed; inspect before retrying: native model settings unavailable for this agent")
	var fault *control.Fault
	if err := modelFault(context.Background(), cause); !errors.As(err, &fault) || fault.Message != cause.Error() {
		t.Fatalf("%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := modelFault(ctx, context.Canceled); errors.As(err, &fault) {
		t.Fatal("a cancelled request became a fault")
	}
}
