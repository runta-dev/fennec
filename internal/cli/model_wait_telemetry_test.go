package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/setup"
	"fennec/internal/telemetry"
	"fennec/internal/telemetry/telemetrytest"
)

type modelWaitSchema struct {
	Enums  map[string][]string `json:"enums"`
	Events map[string]struct {
		Fields  map[string]string `json:"fields"`
		Columns map[string]string `json:"columns"`
	} `json:"events"`
}

func loadModelWaitSchema(t *testing.T) modelWaitSchema {
	t.Helper()
	raw, err := os.ReadFile("../../website/deploy/telemetry-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s modelWaitSchema
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func sameWords(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

// FEN-1346: every word the model wait can send is one the receiver keeps.
func TestModelWaitWordsMatchSchema(t *testing.T) {
	s := loadModelWaitSchema(t)
	if want := append([]string{"unprobed", "probe_failed", "cached"}, providerStates...); !sameWords(s.Enums["provider_state"], want) {
		t.Errorf("schema provider_state = %v\nclient = %v", s.Enums["provider_state"], want)
	}
	if want := append([]string{"idle", "none", "not_running"}, nativeSyncOutcomes...); !sameWords(s.Enums["native_sync"], want) {
		t.Errorf("schema native_sync = %v\nclient = %v", s.Enums["native_sync"], want)
	}
	if !slices.Contains(s.Enums["onboarding_detail"], "model_wait") {
		t.Error("model_wait is not an onboarding step in the schema")
	}
	spec := s.Events["onboarding_action"]
	for field, kind := range map[string]string{"attempts": "number", "calls_completed": "number", "calls_with_usage": "number", "last_completion_ms": "number", "duration_ms": "number", "provider_state": "enum:provider_state", "native_sync": "enum:native_sync", "rpc_code": "enum:rpc_code", "error": "enum:error"} {
		if spec.Fields[field] != kind {
			t.Errorf("onboarding_action.%s = %q, want %q", field, spec.Fields[field], kind)
		}
	}
	if spec.Columns["op"] != "provider_state" || spec.Columns["message_kind"] != "native_sync" {
		t.Errorf("columns = %v", spec.Columns)
	}
	for _, kind := range []string{"no_model", "timeout", "network", "canceled"} {
		if !slices.Contains(s.Enums["error"], kind) {
			t.Errorf("error %q is not in the schema", kind)
		}
	}
}

func TestConfirmedProviderState(t *testing.T) {
	s := loadModelWaitSchema(t)
	since := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct{ name, raw, want string }{
		{"malformed", `{"providers":`, "probe_failed"},
		{"unknown schema", `{}`, "probe_failed"},
		{"cached", `{"last":true,"providers":[{"id":"codex","models":[{"on":true}]}]}`, "cached"},
		{"missing", `{"providers":[]}`, "missing"},
		{"another family", `{"providers":[{"id":"claude","models":[{"on":true}]}]}`, "missing"},
		{"unreadable file", `{"fileError":"unreadable","providers":[]}`, "file_error"},
		{"signed out", `{"providers":[],"excluded":[{"agent":"codex","signedOut":true}]}`, "signed_out"},
		{"keychain pending", `{"providers":[],"excluded":[{"agent":"codex","signedOut":true,"retry":true}]}`, "excluded"},
		{"removed", `{"providers":[],"excluded":[{"agent":"codex"}]}`, "excluded"},
		{"disabled", `{"providers":[{"id":"codex","off":true}]}`, "off"},
		{"select none", `{"providers":[{"id":"codex","noModels":true}]}`, "no_models"},
		{"listed", `{"providers":[{"id":"codex","models":[{"on":true}]}]}`, "listed"},
		{"failed fetch", `{"providers":[{"id":"codex","models":[],"listError":"offline at /Users/alice"}]}`, "list_error"},
		{"fetching", `{"fetching":true,"providers":[{"id":"codex","models":[]}]}`, "fetching"},
		{"empty fetched", `{"providers":[{"id":"codex","models":[],"fetched":"2026-12-09T10:00:01Z"}]}`, "empty"},
		{"old empty", `{"providers":[{"id":"codex","models":[],"fetched":"2026-12-09T09:59:59Z"}]}`, "fetch_pending"},
		{"never fetched", `{"providers":[{"id":"codex"}]}`, "fetch_pending"},
		{"found beside an unreadable file", `{"fileError":"unreadable","providers":[{"id":"codex"}]}`, "fetch_pending"},
		{"another account listed", `{"providers":[{"id":"codex","off":true},{"id":"codex","models":[{"on":true}]}],"excluded":[{"agent":"codex","signedOut":true}]}`, "listed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := confirmedProviderState([]byte(tc.raw), []string{"openai"}, since)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if !slices.Contains(s.Enums["provider_state"], got) {
				t.Fatalf("%q is not in the schema", got)
			}
		})
	}
	// With several confirmed providers, the one nearest to offering models.
	if got := confirmedProviderState([]byte(`{"providers":[{"id":"codex","off":true},{"id":"claude","models":[]}]}`), []string{"anthropic", "openai"}, since); got != "fetch_pending" {
		t.Fatalf("several providers: %q", got)
	}
}

func modelWaitEvents(t *testing.T, r *telemetrytest.Receiver) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, e := range r.Take() {
		if e["event"] == "onboarding_action" && e["step"] == "model_wait" {
			out = append(out, e)
		}
	}
	return out
}

// FEN-1346: the wait reports its reads, what Magpie said and how it ended,
// without changing what waitForConfirmedModels returns.
func TestModelWaitRecordsStages(t *testing.T) {
	r := telemetrytest.Start(t)
	telemetry.SetUser("11111111-2222-4333-8444-555555555555")
	t.Cleanup(func() { telemetry.SetUser("") })
	providers := []string{"openai"}

	// A failed read, an empty catalog, another provider's model, then ours.
	calls := 0
	stages := newModelWait(time.Now(), providers)
	models, err := waitForConfirmedModels(context.Background(), stages.reading(func(context.Context) ([]string, error) {
		calls++
		switch calls {
		case 1:
			return nil, errors.New("connection reset")
		case 2:
			return nil, nil
		case 3:
			return []string{"claude/other"}, nil
		}
		return []string{"claude/other", "codex/model"}, nil
	}), providers, 5*time.Second, time.Millisecond)
	if err != nil || len(models) != 2 || calls != 4 {
		t.Fatal(models, err, calls)
	}
	stages.record("codex", nil, nil, "written")

	// Reads answered until the limit; Magpie has found the provider but not its list.
	pending := newModelWait(time.Now(), providers)
	_, err = waitForConfirmedModels(context.Background(), pending.reading(func(context.Context) ([]string, error) { return nil, nil }), providers, 60*time.Millisecond, 5*time.Millisecond, func(context.Context) bool {
		pending.probed(json.RawMessage(`{"providers":[{"id":"codex","models":[]}]}`))
		return false
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	pending.record("codex", &control.Fault{Code: "model_unavailable", Message: "Sign-in imported, but the cloud computer has not listed its models yet. Try again in a minute"}, err, "queued")

	// Every read fails: the last read's kind, and Magpie was never asked.
	unread := newModelWait(time.Now(), providers)
	_, err = waitForConfirmedModels(context.Background(), unread.reading(func(context.Context) ([]string, error) {
		return nil, errors.New("connection refused by /Users/alice")
	}), providers, 30*time.Millisecond, 5*time.Millisecond, func(context.Context) bool {
		t.Error("asked Magpie before a catalog read was answered")
		return false
	})
	if err == nil {
		t.Fatal("failed reads ended without an error")
	}
	unread.record("codex", &control.Fault{Code: "model_unavailable", Message: "x"}, err, "not_running")

	// Other models are listed, a model has to be chosen, Magpie could not be read.
	others := newModelWait(time.Now(), providers)
	_, _ = others.reading(func(context.Context) ([]string, error) { return []string{"claude/other"}, nil })(context.Background())
	others.probed(nil)
	others.record("codex", &control.Fault{Code: "model_selection_required", Message: "x"}, errConfirmedModelsUnavailable, "failed")
	// The request was canceled, and a code outside the list stays a fixed word.
	newModelWait(time.Now(), providers).record("codex", &control.Fault{Code: "some new problem", Message: "x"}, context.Canceled, "none")

	events := modelWaitEvents(t, r)
	if len(events) != 5 {
		t.Fatalf("events = %v", events)
	}
	number := func(e map[string]any, field string) float64 {
		value, ok := e[field].(float64)
		if !ok {
			return -1
		}
		return value
	}
	if e := events[0]; e["action"] != "success" || e["agent"] != "codex" || number(e, "attempts") != 4 || number(e, "calls_completed") != 3 || number(e, "calls_with_usage") != 2 ||
		number(e, "last_completion_ms") < 0 || number(e, "duration_ms") < number(e, "last_completion_ms") || e["provider_state"] != "unprobed" || e["native_sync"] != "written" || e["error"] != nil || e["rpc_code"] != nil {
		t.Errorf("success: %v", e)
	}
	if e := events[1]; e["action"] != "failed" || e["error"] != "timeout" || e["rpc_code"] != "model_unavailable" || number(e, "attempts") < 1 || number(e, "calls_completed") != number(e, "attempts") ||
		number(e, "calls_with_usage") != 0 || e["last_completion_ms"] != nil || number(e, "duration_ms") < 60 || e["provider_state"] != "fetch_pending" || e["native_sync"] != "queued" {
		t.Errorf("timeout: %v", e)
	}
	if e := events[2]; e["action"] != "failed" || e["error"] != "network" || e["rpc_code"] != "model_unavailable" || number(e, "attempts") < 1 || number(e, "calls_completed") != 0 ||
		e["last_completion_ms"] != nil || e["provider_state"] != "unprobed" || e["native_sync"] != "not_running" {
		t.Errorf("failed reads: %v", e)
	}
	if e := events[3]; e["action"] != "failed" || e["error"] != "no_model" || e["rpc_code"] != "model_selection_required" || number(e, "attempts") != 1 || number(e, "calls_with_usage") != 1 ||
		e["provider_state"] != "probe_failed" || e["native_sync"] != "failed" {
		t.Errorf("selection required: %v", e)
	}
	if e := events[4]; e["action"] != "cancel" || e["error"] != "canceled" || e["rpc_code"] != "other" || number(e, "attempts") != 0 {
		t.Errorf("canceled: %v", e)
	}
	raw, _ := json.Marshal(events)
	for _, secret := range []string{"alice", "claude/other", "codex/model", "openai", "Sign-in", "some new problem", "connection"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%q sent: %s", secret, raw)
		}
	}
	s := loadModelWaitSchema(t)
	common := []string{"event", "schema", "client", "version", "channel", "os", "arch", "install_id", "session_id", "user_id", "occurred_at_ms", "instrumentation", "env"}
	for _, e := range events {
		for field := range e {
			if _, ok := s.Events["onboarding_action"].Fields[field]; !ok && !slices.Contains(common, field) {
				t.Errorf("field %q is not in the schema: %v", field, e)
			}
		}
	}
}

// FEN-1346: the live sync says how an agent's latest push went, in fixed words.
func TestCredentialSyncReportsPushOutcome(t *testing.T) {
	grant := claudeGrant("a1", "r1", 1)
	h := startSyncHarness(t, map[string][]byte{claudeName: grant}, setup.NativeCredentialSyncState{}, false)
	if got := h.sync.outcome("claude"); got != "idle" {
		t.Fatalf("before any push: %q", got)
	}
	if got := h.sync.outcome("no-such-agent"); got != "none" {
		t.Fatalf("agent without native credentials: %q", got)
	}
	h.sync.resend("claude")
	eventually(t, "push held while the channel is down", func() bool { return h.sync.outcome("claude") == "no_link" })
	h.up <- true
	eventually(t, "push written", func() bool { return h.sync.outcome("claude") == "written" })
	if got := h.sync.outcome("codex"); got != "idle" {
		t.Fatalf("another agent: %q", got)
	}

	h.cloud.mu.Lock()
	h.cloud.result = setup.NativeCredentialPushResult{Version: 1, Skipped: true}
	h.cloud.mu.Unlock()
	h.sync.resend("claude")
	eventually(t, "push skipped by the cloud", func() bool { return h.sync.outcome("claude") == "skipped" })

	denied := startSyncHarness(t, map[string][]byte{claudeName: grant}, setup.NativeCredentialSyncState{}, true, func(syncer *credentialSync) {
		syncer.allowPush = func(string) bool { return false }
	})
	denied.sync.resend("claude")
	if got := denied.sync.outcome("claude"); got != "not_allowed" {
		t.Fatalf("without opt-in: %q", got)
	}
	absent := startSyncHarness(t, map[string][]byte{}, setup.NativeCredentialSyncState{}, true)
	absent.sync.resend("claude")
	eventually(t, "nothing to push", func() bool { return absent.sync.outcome("claude") == "empty" })
}
