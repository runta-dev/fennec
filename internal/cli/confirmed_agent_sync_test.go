package cli

import (
	"encoding/json"
	"fennec/internal/setup"
	"testing"
)

func TestConfirmedSyncRequiresMatchingAppliedRouteAndReceipt(t *testing.T) {
	route := setup.AgentRoute{Agent: "codex", Model: "codex/gpt-test"}
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"configured", `{"migration":{"received":1},"results":[{"agent":"codex","model":"codex/gpt-test","status":"configured"}]}`, true},
		{"catalog_not_ready", `{"migration":{"received":1},"results":[{"agent":"codex","model":"codex/gpt-test","status":"model_unavailable"}]}`, true},
		{"partial_receipt", `{"migration":{"received":0},"results":[{"agent":"codex","model":"codex/gpt-test","status":"configured"}]}`, false},
		{"different_model", `{"migration":{"received":1},"results":[{"agent":"codex","model":"codex/other","status":"configured"}]}`, false},
		{"different_agent", `{"migration":{"received":1},"results":[{"agent":"claude","model":"codex/gpt-test","status":"configured"}]}`, false},
		{"malformed", `{`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeConfirmedSync(json.RawMessage(tc.body), route, 1)
			if (err == nil) != tc.ok {
				t.Fatal(err)
			}
		})
	}
}
