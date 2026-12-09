package setup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"fennec/internal/agentconfig"
	"github.com/pelletier/go-toml/v2"
)

// Cloud Codex consumes the resident gateway catalogue. The CLI's native
// account discovery is a different identity and cannot establish this route.
func configureCloudCodexRoute(ctx context.Context, home, model string) error {
	models, err := LocalGatewayModels(ctx)
	if err != nil {
		return err
	}
	exposed := false
	for _, id := range models {
		exposed = exposed || id == model
	}
	if !exposed {
		return ErrGatewayModelUnavailable
	}
	return writeCloudCodexRoute(ctx, home, model)
}

func writeCloudCodexRoute(ctx context.Context, home, model string) error {
	unlock, err := lockMagpieConfiguration(ctx, home)
	if err != nil {
		return err
	}
	defer unlock()
	path := filepath.Join(resolveAgentConfigDir(home, "CODEX_HOME", ".codex"), "config.toml")
	raw, err := readNativeFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	cfg := map[string]any{}
	if len(raw) > 0 {
		if err := toml.Unmarshal(raw, &cfg); err != nil {
			return err
		}
	}
	providers, _ := cfg["model_providers"].(map[string]any)
	if providers == nil {
		providers = map[string]any{}
		cfg["model_providers"] = providers
	}
	table, _ := providers["magpie"].(map[string]any)
	if table == nil {
		table = map[string]any{}
	}
	for key, value := range map[string]any{
		"name": "magpie", "base_url": "http://127.0.0.1:3425/v1", "wire_api": "responses",
		"requires_openai_auth": false,
	} {
		table[key] = value
	}
	if token, _ := table["experimental_bearer_token"].(string); token == "" {
		table["experimental_bearer_token"] = "magpie"
	}
	headers, _ := table["http_headers"].(map[string]any)
	if headers == nil {
		headers = map[string]any{}
	}
	headers["x-openai-actor-authorization"] = "magpie"
	table["http_headers"] = headers
	providers["magpie"] = table
	cfg["model_provider"] = "magpie"
	agentconfig.SelectModel("codex", model, cfg)
	// A selected profile otherwise overrides these top-level defaults.
	if name, _ := cfg["profile"].(string); name != "" {
		profiles, _ := cfg["profiles"].(map[string]any)
		if profile, _ := profiles[name].(map[string]any); profile != nil {
			profile["model_provider"] = "magpie"
			profile["model"] = model
		}
	}
	data, err := toml.Marshal(cfg)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(home, filepath.Dir(path))
	if err != nil {
		return err
	}
	if err := ensureNativeDirectory(home, relative); err != nil {
		return err
	}
	if err := writeAtomicAgentFile(path, data); err != nil {
		return err
	}
	actual, ok := readConfiguredMagpieModel(home, "codex")
	if !ok || actual != model {
		return fmt.Errorf("cloud Codex gateway configuration not confirmed")
	}
	updateMagpieAppliedModel(home, "codex", model)
	return nil
}
