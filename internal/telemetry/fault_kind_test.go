package telemetry

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"fennec/internal/control"
)

type codedFailure struct{ code string }

func (f codedFailure) Error() string         { return "operation not confirmed: /Users/alice/.codex/auth.json" }
func (f codedFailure) TelemetryCode() string { return f.code }

// FEN-1319: a control fault's Error() is only its message, so failures of
// enabling an agent were all sent as unknown. Its code now decides the kind.
func TestErrorKindReadsControlFaultCodes(t *testing.T) {
	for code, want := range map[string]string{
		"credentials_required":        "auth",
		"login_required":              "auth",
		"not_signed_in":               "auth",
		"model_unavailable":           "model",
		"model_selection_required":    "model",
		"provider_import_unsupported": "provider",
		"billing_restricted":          "billing",
		"not_ready":                   "unavailable",
		"runtime_unavailable":         "unavailable",
		"unavailable":                 "unavailable",
		"cloud_disabled":              "unavailable",
		"consent_required":            "invalid",
		"invalid_params":              "invalid",
		"not_found":                   "not_found",
		"conflict":                    "conflict",
		// A code without a kind stays unknown, whatever its message says.
		"verification_failed": "unknown",
		"some_new_code":       "unknown",
	} {
		fault := &control.Fault{Code: code, Message: "Sign in to the agent first"}
		if got := ErrorKind(fault); got != want {
			t.Errorf("ErrorKind(fault %s) = %q, want %q", code, got, want)
		}
		if got := ErrorKind(fmt.Errorf("enable: %w", fault)); got != want {
			t.Errorf("ErrorKind(wrapped fault %s) = %q, want %q", code, got, want)
		}
	}
	// The two FEN-1318 cases, with their real messages.
	if got := ErrorKind(&control.Fault{Code: "credentials_required", Message: "Sign in to the agent first"}); got != "auth" {
		t.Errorf("Pi sign-in missing = %q", got)
	}
	if got := ErrorKind(&control.Fault{Code: "model_unavailable", Message: "Sign-in imported, but the cloud computer has not listed its models yet. Try again in a minute"}); got != "model" {
		t.Errorf("Codex models not listed = %q", got)
	}
	// What ended the request still wins over the fault's code, and an
	// unmapped code is classified by its cause.
	if got := ErrorKind(&control.Fault{Code: "not_ready", Message: "Cloud computer is connecting", Cause: context.Canceled}); got != "canceled" {
		t.Errorf("canceled fault = %q", got)
	}
	if got := ErrorKind(&control.Fault{Code: "request_failed", Message: "Request failed", Cause: context.DeadlineExceeded}); got != "timeout" {
		t.Errorf("fault with a timeout cause = %q", got)
	}
}

func TestRPCCodeIsAFixedWord(t *testing.T) {
	for _, c := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{errors.New("exit status 1: /Users/alice/x"), ""},
		{context.DeadlineExceeded, ""},
		{&control.Fault{Code: "credentials_required", Message: "Sign in to the agent first"}, "credentials_required"},
		{fmt.Errorf("enable: %w", &control.Fault{Code: "model_selection_required", Message: "Choose a model"}), "model_selection_required"},
		{&control.Fault{Code: "provider_import_unsupported", Message: "Couldn't import this sign-in automatically"}, "provider_import_unsupported"},
		{&control.Fault{Code: "some_new_code", Message: "/Users/alice/secret"}, "other"},
		{&control.Fault{Code: "/Users/alice/secret", Message: "x"}, "other"},
		{&control.Fault{Message: "no code"}, "other"},
		{codedFailure{"operation_failed"}, "operation_failed"},
		{fmt.Errorf("sync: %w", codedFailure{"operation_outcome_unknown"}), "operation_outcome_unknown"},
		{codedFailure{"alice@example.com"}, "other"},
	} {
		if got := RPCCode(c.err); got != c.want {
			t.Errorf("RPCCode(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

// The client's lists and the receiver's schema must agree, or the receiver
// drops the field.
func TestFaultCodesMatchSchema(t *testing.T) {
	s := loadSchema(t)
	for code, kind := range faultKinds {
		if !slices.Contains(s.Enums["error"], kind) {
			t.Errorf("fault %s: error %q is not in the schema", code, kind)
		}
	}
	want := []string{"other"}
	for code := range rpcCodes {
		want = append(want, code)
	}
	got := slices.Clone(s.Enums["rpc_code"])
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("schema rpc_code = %v\nclient rpcCodes = %v", got, want)
	}
	if got := s.Enums["credential_state"]; !slices.Equal(got, []string{"signed_in", "not_signed_in", "unknown"}) {
		t.Errorf("credential_state = %v", got)
	}
}

func TestFailuresCarryRPCCode(t *testing.T) {
	s := loadSchema(t)
	r, _ := setup(t)
	const account = "11111111-2222-4333-8444-555555555555"
	SetUser(account)
	defer SetUser("")
	Operation("agent_location", time.Now(), &control.Fault{Code: "credentials_required", Message: "Sign in to the agent first"}, Fields{"step": "cloud"})
	Operation("agent_location", time.Now(), errors.New("something odd"), Fields{"step": "cloud"})
	Operation("agent_location", time.Now(), nil, Fields{"step": "cloud"})
	BeginOnboarding("agent_enable", "codex")(&control.Fault{Code: "model_unavailable", Message: "Sign-in imported, but the cloud computer has not listed its models yet. Try again in a minute"})
	BeginOnboarding("sync_accounts", "")(codedFailure{"operation_failed"})
	BeginOnboarding("agent_enable", "pi")(nil)
	Flush(context.Background())
	events := r.take()
	var finished, failed []map[string]any
	for _, e := range events {
		checkEvent(t, s, e)
		switch {
		case e["event"] == "operation_finished":
			finished = append(finished, e)
		case e["event"] == "onboarding_action" && e["action"] != "start":
			failed = append(failed, e)
		}
	}
	if len(finished) != 3 || len(failed) != 3 {
		t.Fatalf("events: %v", events)
	}
	if e := finished[0]; e["error"] != "auth" || e["rpc_code"] != "credentials_required" {
		t.Errorf("fault: %v", e)
	}
	if e := finished[1]; e["error"] != "unknown" || e["rpc_code"] != nil {
		t.Errorf("no code: %v", e)
	}
	if e := finished[2]; e["outcome"] != "ok" || e["rpc_code"] != nil {
		t.Errorf("success: %v", e)
	}
	if e := failed[0]; e["step"] != "agent_enable" || e["action"] != "failed" || e["agent"] != "codex" || e["error"] != "model" || e["rpc_code"] != "model_unavailable" {
		t.Errorf("agent_enable: %v", e)
	}
	if e := failed[1]; e["step"] != "sync_accounts" || e["action"] != "failed" || e["rpc_code"] != "operation_failed" {
		t.Errorf("sync_accounts: %v", e)
	}
	if e := failed[2]; e["action"] != "success" || e["rpc_code"] != nil || e["error"] != nil {
		t.Errorf("success: %v", e)
	}
}
