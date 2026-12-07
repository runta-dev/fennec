package agentconfig

import "strings"

func SelectModel(id, model string, config map[string]any) {
	switch id {
	case "codex", "codex-desktop":
		config["model"] = model
	case "claude":
		config["model"] = model
		environment, _ := config["env"].(map[string]any)
		for _, key := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_SMALL_FAST_MODEL"} {
			if _, exists := environment[key]; exists {
				environment[key] = model
			}
		}
	case "pi":
		current, _ := config["defaultModel"].(string)
		if strings.HasPrefix(current, "magpie/") {
			config["defaultModel"] = "magpie/" + model
		} else {
			config["defaultModel"] = model
		}
	case "kimi":
		config["default_model"] = "magpie/" + model
	case "opencode":
		config["model"] = "magpie/" + model
	case "grok":
		defaults, _ := config["models"].(map[string]any)
		if defaults == nil {
			defaults = map[string]any{}
			config["models"] = defaults
		}
		defaults["default"] = "magpie/" + model
		tables, _ := config["model"].(map[string]any)
		selected, _ := tables["magpie/"+model].(map[string]any)
		if effort, _ := defaults["default_reasoning_effort"].(string); effort != "" {
			valid := false
			if efforts, ok := selected["reasoning_efforts"].([]any); ok {
				for _, candidate := range efforts {
					valid = valid || candidate == effort
				}
			}
			if !valid {
				delete(defaults, "default_reasoning_effort")
			}
		}
		features, _ := config["features"].(map[string]any)
		if features == nil {
			features = map[string]any{}
			config["features"] = features
		}
		features["campaigns"] = false
	}
}
