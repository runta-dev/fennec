package terminalstream

import (
	"context"
	"fmt"
	"testing"

	"fennec/internal/telemetry"
)

// FEN-1319: a cloud operation that ends without a result keeps its text for
// the logs and gives telemetry a fixed code and, when the cloud computer
// classified its own failure, that kind.
func TestOperationErrorsCarryTelemetryCodes(t *testing.T) {
	unknown := &operationError{code: "operation_outcome_unknown", message: "operation outcome unknown; inspect before retrying: " + context.DeadlineExceeded.Error(), cause: context.DeadlineExceeded}
	if got := unknown.Error(); got != "operation outcome unknown; inspect before retrying: context deadline exceeded" {
		t.Fatalf("text changed: %q", got)
	}
	if kind, code := telemetry.ErrorKind(unknown), telemetry.RPCCode(unknown); kind != "timeout" || code != "operation_outcome_unknown" {
		t.Fatalf("outcome unknown = %s / %s", kind, code)
	}
	for _, c := range []struct{ remote, message, kind string }{
		{"disk", "operation not confirmed; inspect before retrying: model accounts sync failed", "disk"},
		{"remote_command", "operation not confirmed; inspect before retrying: model accounts sync failed", "remote_command"},
		// An older cloud computer sends no kind, and unknown or unlisted
		// words are not kinds: the text heuristics still apply.
		{"", "operation not confirmed; inspect before retrying: exit status 1", "remote_command"},
		{"unknown", "operation not confirmed; inspect before retrying: model accounts sync failed", "unknown"},
		{"/Users/alice/secret", "operation not confirmed; inspect before retrying: model accounts sync failed", "unknown"},
	} {
		err := error(&remoteOperationError{operationError{code: "operation_failed", message: c.message}, c.remote})
		if err.Error() != c.message {
			t.Fatalf("text changed: %q", err.Error())
		}
		err = fmt.Errorf("sync: %w", err)
		if kind, code := telemetry.ErrorKind(err), telemetry.RPCCode(err); kind != c.kind || code != "operation_failed" {
			t.Errorf("remote %q = %s / %s, want %s / operation_failed", c.remote, kind, code, c.kind)
		}
	}
	plain := &operationError{code: "operation_not_confirmed", message: "operation not confirmed; inspect before retrying"}
	if kind, code := telemetry.ErrorKind(plain), telemetry.RPCCode(plain); kind != "unknown" || code != "operation_not_confirmed" {
		t.Fatalf("not confirmed = %s / %s", kind, code)
	}
}
