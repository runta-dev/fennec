package cloudops

import (
	"fennec/internal/setup"
	"testing"
)

func TestEnableAgentSyncValidatesBothPayloads(t *testing.T) {
	valid := Operation{Kind: "enable_agent_sync", Routes: []setup.AgentRoute{{Agent: "codex", Model: "codex/gpt-test"}}, MagpieCredentials: map[string]string{"logins.json": "W10="}}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	missing := valid
	missing.Routes = nil
	if missing.Validate() == nil {
		t.Fatal("missing route accepted")
	}
	missing = valid
	missing.MagpieCredentials = nil
	if missing.Validate() == nil {
		t.Fatal("missing credentials accepted")
	}
	missing = valid
	missing.MagpieCredentials = map[string]string{"../../bad": "W10="}
	if missing.Validate() == nil {
		t.Fatal("unsafe path accepted")
	}
}
