package controlplane

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/chatlog"
	"fennec/internal/control"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/sessionid"
	"fennec/internal/telemetry"
	"io"
	"regexp"
	"time"
)

// SessionParams contains client-controlled fields only. Runtime identity and
// authorization always come from daemon-owned account/runtime state.
type SessionParams struct {
	Backend           string   `json:"backend,omitempty"`
	ExpectedRuntimeID string   `json:"expected_runtime_id,omitempty"`
	SessionID         string   `json:"session_id,omitempty"`
	SubagentID        string   `json:"subagent_id,omitempty"`
	Agent             string   `json:"agent,omitempty"`
	Directory         string   `json:"directory,omitempty"`
	Address           string   `json:"address,omitempty"`
	Text              string   `json:"text,omitempty"`
	Arguments         []string `json:"arguments,omitempty"`
}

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
		if params.Backend != "" && params.Backend != "runta" {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid session backend"}
		}
		if operation != "list" && operation != "refresh" && !sessionid.Valid(params.SessionID) {
			return nil, &control.Fault{Code: "invalid_params", Message: "Session identity required"}
		}
		if params.Address != "" && !regexp.MustCompile(`^t[0-9a-z]+$`).MatchString(params.Address) {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid terminal address"}
		}
		if params.SubagentID != "" && (operation != "subagents" || !chatlog.ValidSubagentID(params.SubagentID)) {
			return nil, &control.Fault{Code: "invalid_params", Message: "Invalid sub-agent"}
		}
		if operation == "subagents" && (params.ExpectedRuntimeID == "" || params.Address == "") {
			return nil, &control.Fault{Code: "invalid_params", Message: "Session and computer required"}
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
