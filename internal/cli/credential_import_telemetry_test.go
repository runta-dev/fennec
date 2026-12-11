package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/setup"
	"fennec/internal/telemetry/telemetrytest"
)

// FEN-902: preparation reports, without names or credentials, whether any
// sign-in reached the cloud computer, including from a Mac without Magpie.
func TestCredentialImportFields(t *testing.T) {
	native := setup.ModelAccountsRequest{Files: map[string]string{"env.json": "e30=", "claude/.credentials.json": "x", "claude/.claude.json": "y"}}
	got := credentialImportFields(native, 0, setup.ModelAccountsResult{NativeReady: map[string]bool{"claude": true, "codex": false}})
	if got["step"] != "imported" || got["accounts"] != 1 || got["magpie"] != false {
		t.Fatalf("native import: %v", got)
	}
	empty := setup.ModelAccountsRequest{Files: map[string]string{"env.json": "e30="}}
	got = credentialImportFields(empty, 0, setup.ModelAccountsResult{NativeReady: map[string]bool{"claude": false}})
	if got["step"] != "no_credentials" || got["accounts"] != 0 {
		t.Fatalf("nothing to import: %v", got)
	}
	got = credentialImportFields(empty, 2, setup.ModelAccountsResult{})
	if got["step"] != "imported" || got["magpie"] != true {
		t.Fatalf("local Magpie stores: %v", got)
	}
}

// FEN-1319: a failed import says which failure it was and whether this
// device had a sign-in to give, in fixed words only.
func TestCredentialImportFailureFields(t *testing.T) {
	signedIn := setup.ModelAccountsRequest{Files: map[string]string{"env.json": "e30=", "codex/auth.json": "x"}}
	empty := setup.ModelAccountsRequest{Files: map[string]string{"env.json": "e30="}}
	unreadable := setup.ModelAccountsRequest{Files: map[string]string{"env.json": "e30="}, NativeProblems: map[string]string{"pi": "credentials_unavailable"}}
	for _, c := range []struct {
		name   string
		native setup.ModelAccountsRequest
		magpie int
		want   string
	}{
		{"native sign-in", signedIn, 0, "signed_in"},
		{"local Magpie stores", empty, 2, "signed_in"},
		{"nothing", empty, 0, "not_signed_in"},
		{"unreadable", unreadable, 0, "unknown"},
		{"unreadable beside a sign-in", setup.ModelAccountsRequest{Files: signedIn.Files, NativeProblems: unreadable.NativeProblems}, 0, "signed_in"},
	} {
		if got := preparationCredentialState(c.native, c.magpie); got != c.want {
			t.Errorf("%s: preparationCredentialState = %q, want %q", c.name, got, c.want)
		}
	}
	for _, c := range []struct {
		status     string
		unreadable bool
		want       string
	}{
		{"signed_in", false, "signed_in"},
		{"signed_in", true, "signed_in"},
		{"signed_out", false, "not_signed_in"},
		{"", false, "not_signed_in"},
		{"signed_out", true, "unknown"},
	} {
		if got := agentCredentialState(c.status, c.unreadable); got != c.want {
			t.Errorf("agentCredentialState(%q, %v) = %q, want %q", c.status, c.unreadable, got, c.want)
		}
	}

	r := telemetrytest.Start(t)
	recordCredentialImport(time.Now(), &control.Fault{Code: "not_ready", Message: "Cloud computer changed"}, signedIn, 0, setup.ModelAccountsResult{})
	recordCredentialImport(time.Now(), errors.New("model accounts sync failed: /Users/alice/.codex/auth.json"), empty, 0, setup.ModelAccountsResult{})
	recordCredentialImport(time.Now(), nil, signedIn, 0, setup.ModelAccountsResult{NativeReady: map[string]bool{"codex": true}})
	events := r.Take()
	if len(events) != 3 {
		t.Fatalf("events = %v", events)
	}
	if e := events[0]; e["event"] != "credential_import" || e["outcome"] != "failed" || e["error"] != "unavailable" || e["rpc_code"] != "not_ready" || e["credential_state"] != "signed_in" {
		t.Errorf("fault: %v", e)
	}
	if e := events[1]; e["error"] != "unknown" || e["rpc_code"] != nil || e["credential_state"] != "not_signed_in" {
		t.Errorf("no code: %v", e)
	}
	if e := events[2]; e["outcome"] != "ok" || e["step"] != "imported" || e["rpc_code"] != nil || e["credential_state"] != nil {
		t.Errorf("success: %v", e)
	}
	if raw, _ := json.Marshal(events); strings.Contains(string(raw), "alice") || strings.Contains(string(raw), "Cloud computer changed") {
		t.Fatalf("free text sent: %s", raw)
	}
}
