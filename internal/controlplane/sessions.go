package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/agentservice"
	"fennec/internal/control"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/sessionid"
	"fennec/internal/telemetry"
	"io"
	"regexp"
	"strings"
	"time"
)

// SessionParams contains client-controlled fields only. Runtime identity and
// authorization always come from daemon-owned account/runtime state.
type SessionParams = agentservice.SessionParams

func (c *Controller) sessionHandler(operation string) control.Handler {
	return func(ctx context.Context, raw json.RawMessage) (result any, resultErr error) {
		var params SessionParams
		if len(raw) > 0 && string(raw) != "null" {
			decoder := json.NewDecoder(bytes.NewReader(raw))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&params) != nil {
				return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session parameters"}
			}
			if err := decoder.Decode(new(any)); err != io.EOF {
				return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session parameters"}
			}
		}
		if params.Backend != "" && params.Backend != "runta" && params.Backend != "fenbase" {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session backend"}
		}
		isFenbaseRuntime := strings.HasPrefix(params.ExpectedRuntimeID, "fenbase:")
		if (params.Backend == "fenbase" && params.ExpectedRuntimeID != "" && !isFenbaseRuntime) ||
			(params.Backend == "runta" && isFenbaseRuntime) {
			return nil, &control.Fault{Code: "runtime_mismatch", Message: "Session runtime mismatch"}
		}
		targetsFenbase := params.Backend == "fenbase" || isFenbaseRuntime
		if !targetsFenbase && params.Backend == "" && params.ExpectedRuntimeID == "" && isSessionScopedOperation(operation) && params.SessionID != "" {
			targetsFenbase = c.fenbaseSessionOwned(params.SessionID)
		}
		if targetsFenbase {
			if fenbaseSession := c.fenbaseSessionHandler(); fenbaseSession != nil {
				if value, handled, err := fenbaseSession(ctx, operation, raw); handled {
					return value, err
				}
			}
			return nil, &control.Fault{Code: "fenbase_disabled", Message: "Fenbase is disabled"}
		}
		if operation != "list" && operation != "refresh" && !sessionid.Valid(params.SessionID) {
			return nil, &control.Fault{Code: "invalid_params", Message: "Session identity required"}
		}
		if params.Address != "" && !regexp.MustCompile(`^t[0-9a-z]+$`).MatchString(params.Address) {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid terminal address"}
		}
		if operation == "send" && !cloudruntime.ValidSendInput(params.Text) {
			return nil, &control.Fault{Code: "invalid_params", Message: "Session input must contain 1-16384 bytes without NUL (use a lone newline/CR or --enter to press Enter)"}
		}
		if operation == "send" {
			started := time.Now()
			defer func() {
				telemetry.Operation("message_send", started, resultErr, telemetry.SessionFields(params.SessionID))
			}()
		}
		lifecycle, principal, epoch, ok := c.Account.Session()
		if !ok {
			return nil, &control.Fault{Code: "login_required", Message: "Sign in before accessing sessions"}
		}
		operationCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(lifecycle, cancel)
		defer stop()
		if operation == "launch" {
			if err := c.EnsureStartedForLaunch(operationCtx); err != nil {
				return nil, err
			}
		}
		runtime := c.runtimeSnapshot()
		if runtime.Epoch != epoch || runtime.RuntimeID == "" {
			return nil, &control.Fault{Code: "runtime_unavailable", Message: "Prepare the shared runtime first", Retryable: true}
		}
		if params.ExpectedRuntimeID != "" && params.ExpectedRuntimeID != runtime.RuntimeID {
			return nil, &control.Fault{Code: "runtime_mismatch", Message: "Session runtime mismatch"}
		}
		return c.Session(operationCtx, principal, runtime.RuntimeID, operation, params)
	}
}
