package cli

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestUpdateRelaunchDoesNotTreatOpenReceiptAsRunning(t *testing.T) {
	opens, fallbacks := 0, 0
	err := confirmUpdateRelaunch(context.Background(), func(context.Context) error { opens++; return nil }, func(context.Context) error { fallbacks++; return nil }, func(context.Context) bool { return fallbacks > 0 }, time.Nanosecond)
	if err != nil || opens != 2 || fallbacks != 1 {
		t.Fatalf("opens=%d fallback=%d err=%v", opens, fallbacks, err)
	}
}

func TestUpdateRelaunchConfirmsExistingUIWithoutDuplicatingIt(t *testing.T) {
	unexpected := func(context.Context) error { t.Fatal("must not launch a duplicate"); return nil }
	if err := confirmUpdateRelaunch(context.Background(), unexpected, unexpected, func(context.Context) bool { return true }, time.Nanosecond); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRelaunchReportsUnconfirmedFallback(t *testing.T) {
	launch := func(context.Context) error { return nil }
	if err := confirmUpdateRelaunch(context.Background(), launch, launch, func(context.Context) bool { return false }, time.Nanosecond); err == nil {
		t.Fatal("launch receipts alone must not report success")
	}
}

func TestUpdateRelaunchPropagatesFallbackFailure(t *testing.T) {
	failed := errors.New("launchd refused")
	err := confirmUpdateRelaunch(context.Background(), func(context.Context) error { return nil }, func(context.Context) error { return failed }, func(context.Context) bool { return false }, time.Nanosecond)
	if !errors.Is(err, failed) {
		t.Fatalf("lost fallback error: %v", err)
	}
}

func TestUpdateRelaunchWorkerIsPrivateInvocation(t *testing.T) {
	if PublicInvocation([]string{"update-relaunch-worker", "com.runta.fennec.update-relaunch.123"}) {
		t.Fatal("the bundled fen must dispatch the worker without the public CLI prefix")
	}
}
