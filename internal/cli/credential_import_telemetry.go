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
	}
	telemetry.Lifecycle("credential_import", started, err, fields)
}
