package fenbase

import (
	"fennec/internal/agentconfig"
	"testing"
)

func TestGatewayConfigurationAllAgents(t *testing.T) {
	const (
		gateway = "http://127.0.0.1:43210"
		model   = "codex/gpt-6-astra"
	)
	for _, id := range []string{"codex", "claude", "pi", "kimi", "zcode", "opencode", "grok"} {
		files, err := gatewayConfiguration(id, gateway, model)
		if err != nil {
			t.Fatalf("%s: gatewayConfiguration failed: %v", id, err)
		}
		cfg, err := agentconfig.Gateway(id, gateway, scopedGatewayToken, model, files)
		if err != nil {
			t.Fatalf("%s: agentconfig.Gateway rejected generated files: %v", id, err)
		}
		if len(cfg.Files) == 0 {
			t.Fatalf("%s: expected generated configuration files", id)
		}
		if id == "zcode" && cfg.SessionModel == nil {
			t.Fatalf("zcode: expected SessionModel selection")
		}
	}
	for _, id := range []string{"agy", "cursor"} {
		if _, err := gatewayConfiguration(id, gateway, model); err == nil {
			t.Fatalf("%s: expected native-only agent to reject gateway configuration", id)
		}
	}
}
