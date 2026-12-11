package cli

import (
	"fennec/internal/setup"
	"fennec/internal/telemetry"
	"strings"
	"time"
)

// credentialImportFields describes, without any credential or account
// name, what one preparation gave the cloud computer's agents and its
// Magpie (FEN-902): how many agents are signed in there now, and whether
// anything at all came from this Mac. "no_credentials" with no accounts is
// the case where the owner agent has no model and asks the person to sign in.
func credentialImportFields(native setup.ModelAccountsRequest, magpieStores int, result setup.ModelAccountsResult) telemetry.Fields {
	gathered := magpieStores
	for name := range native.Files {
		if name != "env.json" && strings.Contains(name, "/") {
			gathered++
		}
	}
	ready := 0
	for _, ok := range result.NativeReady {
		if ok {
			ready++
		}
	}
	step := "imported"
	if gathered == 0 && ready == 0 {
		step = "no_credentials"
	}
	return telemetry.Fields{"step": step, "accounts": ready, "magpie": magpieStores > 0}
}

func recordCredentialImport(started time.Time, err error, native setup.ModelAccountsRequest, magpieStores int, result setup.ModelAccountsResult) {
	fields := telemetry.Fields{}
	if err == nil {
		fields = credentialImportFields(native, magpieStores, result)
	} else {
		// FEN-1319: which failure it was, and whether this device had a
		// sign-in to give at all. Fixed words only.
		telemetry.AddRPCCode(fields, err)
		fields["credential_state"] = preparationCredentialState(native, magpieStores)
	}
	telemetry.Lifecycle("credential_import", started, err, fields)
}

// preparationCredentialState is the credential_state of a failed preparation
// import: signed_in when this device gathered any agent sign-in or Magpie
// store to send, unknown when it found none but could not read some agent's
// credentials, and not_signed_in otherwise.
func preparationCredentialState(native setup.ModelAccountsRequest, magpieStores int) string {
	if magpieStores > 0 {
		return "signed_in"
	}
	for name := range native.Files {
		if name != "env.json" && strings.Contains(name, "/") {
			return "signed_in"
		}
	}
	if len(native.NativeProblems) > 0 {
		return "unknown"
	}
	return "not_signed_in"
}

// agentCredentialState is the credential_state of one agent's failed import
// when Run in cloud is confirmed: what this device recognised of the agent's
// own sign-in. unknown means the sign-in could not be read (unreadable),
// which is not the same as signed out.
func agentCredentialState(status string, unreadable bool) string {
	switch {
	case status == "signed_in":
		return "signed_in"
	case unreadable:
		return "unknown"
	}
	return "not_signed_in"
}
