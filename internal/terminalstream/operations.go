package terminalstream

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fennec/internal/cloudops"
	"fennec/internal/launchprofile"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/telemetry"
	"fmt"
	"time"
)

func (t *Transport) Stop(ctx context.Context, reference cloudruntime.LocalTerminal) (cloudruntime.LocalTerminal, error) {
	started := time.Now()
	if err := ctx.Err(); err != nil {
		return cloudruntime.LocalTerminal{}, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return cloudruntime.LocalTerminal{}, err
	}
	session, err := t.Launch(Frame{Type: "stop", ID: hex.EncodeToString(nonce[:]), Terminal: &reference})
	written := time.Now()
	if err != nil {
		return cloudruntime.LocalTerminal{}, err
	}
	defer session.Close()
	frame, err := session.Next(ctx)
	if err != nil {
		return cloudruntime.LocalTerminal{}, fmt.Errorf("stop outcome unknown; inspect before retrying: %w", err)
	}
	if frame.Type != "result" || frame.Terminal == nil || frame.Terminal.ID != reference.ID || frame.Terminal.State != "finished" {
		return cloudruntime.LocalTerminal{}, fmt.Errorf("stop not confirmed; inspect before retrying")
	}
	if frame.Terminal.Timings == nil {
		frame.Terminal.Timings = map[string]float64{}
	}
	frame.Terminal.Timings["request_write"] = float64(written.Sub(started).Microseconds()) / 1000
	frame.Terminal.Timings["response_wait"] = float64(time.Since(written).Microseconds()) / 1000
	return *frame.Terminal, nil
}

func (t *Transport) Operate(ctx context.Context, operation cloudops.Operation) (json.RawMessage, error) {
	return t.operate(ctx, operation, nil)
}

// OperateMeasured reports local write/wait boundaries without changing the
// protocol or opening another SSH channel. These are nested, not additive to RTT.
func (t *Transport) OperateMeasured(ctx context.Context, operation cloudops.Operation) (json.RawMessage, map[string]float64, error) {
	metrics := map[string]float64{}
	data, err := t.operate(ctx, operation, metrics)
	return data, metrics, err
}
func (t *Transport) operate(ctx context.Context, operation cloudops.Operation, metrics map[string]float64) (_ json.RawMessage, resultErr error) {
	if operation.Kind == "native_accounts" || operation.Kind == "model_accounts" {
		done := telemetry.BeginOnboarding("sync_accounts", "")
		defer func() { done(resultErr) }()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	started := time.Now()
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	session, err := t.Launch(Frame{Type: "operation", ID: hex.EncodeToString(nonce[:]), Operation: &operation})
	if metrics != nil {
		metrics["request_write"] = float64(time.Since(started).Microseconds()) / 1000
	}
	if err != nil {
		return nil, err
	}
	defer session.Close()
	waitStarted := time.Now()
	frame, err := session.Next(ctx)
	if metrics != nil {
		metrics["response_wait"] = float64(time.Since(waitStarted).Microseconds()) / 1000
	}
	if err != nil {
		return nil, &operationError{code: "operation_outcome_unknown", message: "operation outcome unknown; inspect before retrying: " + err.Error(), cause: err}
	}
	if frame.Type != "result" || !json.Valid(frame.Result) {
		if frame.Type == "error" && frame.Message != "" {
			return nil, &remoteOperationError{operationError{code: "operation_failed", message: frame.Message}, frame.ErrorCode}
		}
		return nil, &operationError{code: "operation_not_confirmed", message: "operation not confirmed; inspect before retrying"}
	}
	launchprofile.Record("operation."+operation.Kind+".roundtrip", started, time.Since(started))
	if elapsed, ok := frame.Timings["operation"]; ok {
		if metrics != nil {
			metrics["remote_operation"] = elapsed
		}
		launchprofile.Record("operation."+operation.Kind+".remote", time.Now(), time.Duration(elapsed*float64(time.Millisecond)))
	}
	return frame.Result, nil
}

// operationError is a cloud operation that ended without a result. Its text
// is unchanged from before FEN-1319; code is the fixed word telemetry sends
// as rpc_code, so the text itself never leaves the device.
type operationError struct {
	code    string
	message string
	cause   error
}

func (e *operationError) Error() string         { return e.message }
func (e *operationError) Unwrap() error         { return e.cause }
func (e *operationError) TelemetryCode() string { return e.code }

// remoteOperationError is an operation the cloud computer answered with an
// error. kind is the error kind the cloud computer classified its own
// failure as (the frame's error_code); telemetry.ErrorKind keeps it only
// when it is one of the schema's values.
type remoteOperationError struct {
	operationError
	kind string
}

func (e *remoteOperationError) TelemetryKind() string { return e.kind }
