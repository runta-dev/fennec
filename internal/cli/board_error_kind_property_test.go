package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/control"
	"fennec/internal/proptest"
	"fennec/internal/telemetry/telemetrytest"
)

// Whatever a failed board request is wrapped in, its operation event reaches
// the telemetry receiver with the error kind the board gives that failure.
func TestPropertyBoardErrorKindSurvivesTelemetry(t *testing.T) {
	receiver := telemetrytest.Start(t)
	failures := []struct {
		err  error
		kind string
	}{
		{errBoardDecode, "decode"},
		{&json.SyntaxError{Offset: 3}, "decode"},
		{board.ErrNotFound, "not_found"},
		{board.ErrConflict, "conflict"},
		{board.ErrInvalid, "invalid"},
		{&control.Fault{Code: "invalid_params", Message: "Invalid board request"}, "invalid"},
		{&control.Fault{Code: "invalid_params", Message: "Check the values and try again"}, "http_4xx"},
		{&control.Fault{Code: "conflict"}, "conflict"},
		{&control.Fault{Code: board.KeyTaken}, "conflict"},
		{&control.Fault{Code: "board_changed"}, "conflict"},
		{&control.Fault{Code: "board_failed"}, "http_5xx"},
		{&control.Fault{Code: "login_required"}, "auth"},
		{&control.Fault{Code: "not_ready", Cause: context.DeadlineExceeded}, "timeout"},
		{&control.Fault{Code: "unavailable"}, "unavailable"},
		{&control.Fault{Code: "not_ready", Cause: errors.New("no cloud channel")}, "unavailable"},
		{&control.Fault{Code: "not_ready", Cause: io.EOF}, "network"},
		{&control.Fault{Code: "unavailable", Cause: io.ErrUnexpectedEOF}, "network"},
	}
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		f := proptest.Pick(r, failures...)
		err := f.err
		for range r.Intn(3) {
			err = fmt.Errorf("%s: %w", proptest.Word(r, 8), err)
		}
		recordBoardOperationResult(t.TempDir(), "threads_load", "/v1/projects/p/requests", nil, time.Now(), err)
		if events := receiver.Take(); len(events) != 1 || events[0]["error"] != f.kind {
			t.Fatalf("%v: sent %v, want error %q", err, events, f.kind)
		}
	})
}
