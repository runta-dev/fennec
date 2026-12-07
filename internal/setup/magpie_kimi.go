package setup

import (
	"fennec/internal/agentconfig"
	"path/filepath"

	"github.com/pelletier/go-toml/v2"
)

func writeConfiguredKimiModel(home, model string) (bool, error) {
	path := filepath.Join(resolveAgentConfigDir(home, kimiHomeEnv, kimiHomeDefault), "config.toml")
	data, err := readNativeFile(path)
	var cfg map[string]any
	if err != nil || toml.Unmarshal(data, &cfg) != nil {
		return false, nil
	}
	models, _ := cfg["models"].(map[string]any)
	selected, _ := models["magpie/"+model].(map[string]any)
	providers, _ := cfg["providers"].(map[string]any)
	provider, _ := providers[stringValue(selected["provider"])].(map[string]any)
	if !agentconfig.GatewayModelAvailable("kimi", model, cfg) || !isLocalMagpieGatewayURL(stringValue(provider["base_url"])) || stringValue(provider["api_key"]) == "" {
		return false, nil
	}
	agentconfig.SelectModel("kimi", model, cfg)
	updated, err := toml.Marshal(cfg)
	if err != nil {
		return true, err
	}
	if err := writeAtomicAgentFile(path, updated); err != nil {
		return true, err
	}
	updateMagpieAppliedModel(home, "kimi", "magpie/"+model)
	return true, nil
}

func magpieCLIModel(agent, model string) string {
	if agent == "kimi" {
		return "magpie/" + model
	}
	return model
}
