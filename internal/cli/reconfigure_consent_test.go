package cli

import (
	"fennec/internal/setup"
	"testing"
)

func TestReconfigureRetainsDeniedRoutesInWireInventory(t *testing.T) {
	scope := credentialScope{consent: setup.CloudCredentialConsent{
		Reviewed: true,
		Grants:   map[string]setup.CloudCredentialGrant{"openai": {}},
		Needs: map[string]setup.CloudCredentialNeed{
			"openai":    {Items: []string{"sign_in"}},
			"kimi-code": {Items: []string{"api_key"}},
		},
	}}
	routes := []setup.AgentRoute{{Agent: "codex", Model: "codex/gpt-6-astra"}, {Agent: "claude", Model: "kimi-code/k3"}}
	request := setup.RuntimeConfiguration{
		Accounts: setup.ModelAccountsRequest{Version: 1, Agents: []string{"codex", "claude"}},
		Routes:   routesWithConsent(routes, scope),
	}
	if err := request.Validate(); err != nil {
		t.Fatal("one denied provider rejected the allowed agent:", err)
	}
	if request.Routes[0].Problem != "" || request.Routes[1].Problem != "consent_required" {
		t.Fatalf("wrong consent outcomes: %+v", request.Routes)
	}
	if routes[1].Problem != "" {
		t.Fatal("mutated caller routes")
	}
}
