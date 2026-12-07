package agentconfig

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type Configuration struct {
	Files        map[string][]byte
	Environment  map[string]string
	SessionModel map[string]any
}

var gatewayFiles = map[string]map[string]string{
	"codex":    {"codex/config.toml": "config.toml"},
	"claude":   {"claude/settings.json": ".claude/settings.json"},
	"pi":       {"pi/settings.json": ".pi/agent/settings.json", "pi/models.json": ".pi/agent/models.json"},
	"kimi":     {"kimi/config.toml": ".kimi-code/config.toml"},
	"grok":     {"grok/config.toml": ".grok/config.toml"},
	"opencode": {"opencode/config/opencode/opencode.json": "opencode/opencode.json"},
	"zcode":    {"zcode/.zcode/v2/provider_config.json": ".zcode/v2/provider_config.json"},
}

func Gateway(id, endpoint, token, model string, files map[string]string) (Configuration, error) {
	result := Configuration{Files: map[string][]byte{}, Environment: map[string]string{}}
	if id == "codex-desktop" {
		id = "codex"
	}
	layout, exists := gatewayFiles[id]
	if !exists {
		return result, errors.New("agent requires its native account")
	}
	if len(files) != len(layout) {
		return result, errors.New("complete Magpie-generated agent configuration required")
	}
	wired := false
	for name, encoded := range files {
		target, exists := layout[name]
		if !exists {
			return result, errors.New("unsupported gateway configuration file")
		}
		data, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(data) > 4<<20 {
			return result, errors.New("invalid gateway configuration envelope")
		}
		var config map[string]any
		if strings.HasSuffix(name, ".toml") {
			err = toml.Unmarshal(data, &config)
		} else {
			err = json.Unmarshal(data, &config)
		}
		if err != nil || config == nil {
			return result, errors.New("invalid gateway agent configuration")
		}
		wired = gatewayEndpoint(config, endpoint) || wired
		if id == "zcode" {
			settings, _ := config["config"].(map[string]any)
			if settings == nil {
				return result, errors.New("invalid ZCode provider configuration")
			}
			selection, _ := settings["defaultModelSelection"].(map[string]any)
			if selection == nil || selection["providerId"] != "magpie" || selection["modelId"] != model {
				return result, errors.New("export the selected ZCode model from Magpie")
			}
			result.SessionModel = selection
		} else if id != "pi" || strings.HasSuffix(name, "/settings.json") {
			if !GatewayModelAvailable(id, model, config) {
				return result, errors.New("selected model is missing from Magpie's exported configuration")
			}
			SelectModel(id, model, config)
		} else if !GatewayModelAvailable(id, model, config) {
			return result, errors.New("selected model is missing from Magpie's exported catalog")
		}
		if strings.HasSuffix(name, ".toml") {
			data, err = toml.Marshal(config)
		} else {
			data, err = json.Marshal(config)
		}
		if err != nil {
			return result, err
		}
		result.Files[target] = data
	}
	if !wired {
		return result, errors.New("agent configuration does not reference the approved gateway")
	}
	if id == "codex" {
		result.Environment["OPENAI_API_KEY"] = token
	}
	return result, nil
}

func GatewayModelAvailable(id, model string, config map[string]any) bool {
	switch id {
	case "codex":
		return config["model_provider"] == "magpie"
	case "claude":
		environment, _ := config["env"].(map[string]any)
		return environment["ANTHROPIC_BASE_URL"] != nil
	case "kimi":
		models, _ := config["models"].(map[string]any)
		selected, _ := models["magpie/"+model].(map[string]any)
		return selected["model"] == model
	case "grok":
		models, _ := config["model"].(map[string]any)
		selected, _ := models["magpie/"+model].(map[string]any)
		return selected["model"] == model
	case "opencode":
		providers, _ := config["provider"].(map[string]any)
		provider, _ := providers["magpie"].(map[string]any)
		models, _ := provider["models"].(map[string]any)
		return models[model] != nil
	case "pi":
		providers, hasModels := config["providers"].(map[string]any)
		if !hasModels {
			return config["defaultProvider"] == "magpie"
		}
		provider, _ := providers["magpie"].(map[string]any)
		models, _ := provider["models"].([]any)
		for _, value := range models {
			entry, _ := value.(map[string]any)
			if entry["id"] == model {
				return true
			}
		}
	}
	return false
}

func gatewayEndpoint(value any, endpoint string) bool {
	switch item := value.(type) {
	case map[string]any:
		for key, child := range item {
			switch key {
			case "base_url", "baseUrl", "baseURL", "ANTHROPIC_BASE_URL", "openai_base_url":
				text, _ := child.(string)
				address, err := url.Parse(text)
				base, baseErr := url.Parse(endpoint)
				if err == nil && baseErr == nil && address.Scheme == base.Scheme && address.Host == base.Host && (address.Path == base.Path || strings.HasPrefix(address.Path, strings.TrimRight(base.Path, "/")+"/")) {
					return true
				}
			}
			if gatewayEndpoint(child, endpoint) {
				return true
			}
		}
	case []any:
		for _, child := range item {
			if gatewayEndpoint(child, endpoint) {
				return true
			}
		}
	}
	return false
}
