package cli

import (
	"testing"

	"fennec/internal/setup"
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
