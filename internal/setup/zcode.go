package setup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const zcodeCredentials = "zcode/.zcode/v2/credentials.json"

func zcodeDirectory(home string) string {
	base := home
	if value := os.Getenv("ZCODE_DATA_BASE_DIR"); filepath.IsAbs(value) {
		base = value
	} else {
		raw, _ := readNativeFile(filepath.Join(home, ".zcode/v2/setting.json"))
		if value := stringValue(jsonObject(raw)["dataBaseDir"]); filepath.IsAbs(value) {
			base = value
		}
	}
	return filepath.Join(base, ".zcode/v2")
}

func zcodeConfig(home string) (string, map[string]any, map[string]any, error) {
	path := filepath.Join(zcodeDirectory(home), "provider_config.json")
	raw, err := readNativeFile(path)
	if err != nil {
		return path, nil, nil, err
	}
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return path, nil, nil, fmt.Errorf("cannot read ZCode model settings")
	}
	config, ok := doc["config"].(map[string]any)
	if !ok {
		return path, nil, nil, fmt.Errorf("cannot read ZCode model settings")
	}
	return path, doc, config, nil
}

func zcodeMagpieModels(config map[string]any) []string {
	rules, _ := config["providerConfigRules"].(map[string]any)
	providers, _ := rules["providerRules"].([]any)
	for _, value := range providers {
		provider, _ := value.(map[string]any)
		if provider["providerId"] != "magpie" || provider["enabled"] == false {
			continue
		}
		settings, _ := provider["config"].(map[string]any)
		api, _ := settings["api"].(map[string]any)
		if !isLocalMagpieGatewayURL(stringValue(api["baseUrl"])) {
			continue
		}
		values, _ := settings["personalModelIds"].([]any)
		models := []string{}
		for _, value := range values {
			if id, ok := value.(string); ok {
				models = append(models, id)
			}
		}
		return models
	}
	return nil
}

func readZCodeMagpieModel(home string) (string, bool) {
	_, _, config, err := zcodeConfig(home)
	if err != nil {
		return "", false
	}
	selection, _ := config["defaultModelSelection"].(map[string]any)
	if selection["providerId"] != "magpie" {
		return "", false
	}
	model := stringValue(selection["modelId"])
	for _, id := range zcodeMagpieModels(config) {
		if id == model {
			options, _ := selection["options"].(map[string]any)
			return model, slices.Contains(zcodeMagpieReasoningLevels(config, model), stringValue(options["reasoningLevel"]))
		}
	}
	return "", false
}

func zcodeMagpieReasoningLevels(config map[string]any, model string) []string {
	rules, _ := config["modelConfigRules"].(map[string]any)
	var levels []string
	for _, key := range []string{"manualProviderModelRules", "providerModelRules"} {
		entries, _ := rules[key].([]any)
		for _, entry := range entries {
			rule, _ := entry.(map[string]any)
			if rule["providerId"] != "magpie" || rule["modelId"] != model {
				continue
			}
			settings, _ := rule["config"].(map[string]any)
			specs, _ := settings["optionSpecs"].(map[string]any)
			reasoning, _ := specs["reasoningLevel"].(map[string]any)
			values, ok := reasoning["values"].([]any)
			if !ok {
				continue
			}
			levels = nil
			for _, value := range values {
				if level, ok := value.(string); ok && strings.TrimSpace(level) != "" {
					levels = append(levels, level)
				}
			}
		}
	}
	return levels
}

func writeZCodeModel(home, model string) error {
	path, doc, config, err := zcodeConfig(home)
	if err != nil {
		return err
	}
	found := false
	for _, id := range zcodeMagpieModels(config) {
		found = found || id == model
	}
	if !found {
		return fmt.Errorf("selected model is not available in ZCode's Magpie provider")
	}
	levels := zcodeMagpieReasoningLevels(config, model)
	if len(levels) == 0 {
		return fmt.Errorf("selected model's reasoning options are unavailable in ZCode's Magpie provider")
	}
	level := levels[len(levels)-1]
	selection, _ := config["defaultModelSelection"].(map[string]any)
	if selection["providerId"] == "magpie" && selection["modelId"] == model {
		options, _ := selection["options"].(map[string]any)
		if current := stringValue(options["reasoningLevel"]); slices.Contains(levels, current) {
			level = current
		}
	}
	config["defaultModelSelection"] = map[string]any{"providerId": "magpie", "modelId": model, "options": map[string]any{"reasoningLevel": level}}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomicAgentFile(path, raw)
}

func ConfigureZCodeMagpie(ctx context.Context, home, model string) error {
	if err := VerifyGatewayModel(ctx, model); err != nil {
		return err
	}
	_, _, config, _ := zcodeConfig(home)
	selection, _ := config["defaultModelSelection"].(map[string]any)
	if selection["providerId"] != "magpie" {
		_, doc, _, readErr := zcodeConfig(home)
		if os.IsNotExist(readErr) {
			doc = map[string]any{"schemaVersion": 1, "config": map[string]any{}}
			readErr = nil
		}
		if readErr == nil {
			if err := os.MkdirAll(filepath.Join(home, ".local/fennec"), 0700); err != nil {
				return err
			}
			raw, err := json.Marshal(doc)
			if err != nil {
				return err
			}
			if err := writeAtomicAgentFile(filepath.Join(home, ".local/fennec/zcode-native-provider.json"), raw); err != nil {
				return err
			}
		}
	}
	found := false
	for _, id := range zcodeMagpieModels(config) {
		found = found || id == model
	}
	if !found {
		if _, err := localMagpieCommand(ctx, home, "zcode", "provider", "magpie"); err != nil {
			return err
		}
	}
	handled, err := writeConfiguredMagpieModel(ctx, home, "zcode", model)
	if !handled {
		return fmt.Errorf("ZCode's Magpie provider is not ready")
	}
	return err
}

// PrepareZCodeRoutes wires the Mac's ZCode to Magpie for its route. A ZCode
// that cannot be wired is that one route's problem: it must never stop the
// cloud computer, and every other agent, from being prepared (FEN-1182).
func PrepareZCodeRoutes(ctx context.Context, home string, routes []AgentRoute) error {
	for index := range routes {
		route := &routes[index]
		if route.Agent != "zcode" {
			continue
		}
		if err := prepareZCodeRoute(ctx, home, route); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			log.Printf("ZCode route needs a model: %v", err)
			route.Model = ""
			route.Problem = "model_selection_required"
			continue
		}
		route.Problem = ""
	}
	return nil
}

func prepareZCodeRoute(ctx context.Context, home string, route *AgentRoute) error {
	if route.Model == "" {
		route.Model, _ = readZCodeMagpieModel(home)
	}
	if route.Model == "" {
		models, err := LocalGatewayModels(ctx)
		if err != nil {
			return err
		}
		if len(models) == 0 {
			return fmt.Errorf("connect a model account in Magpie to use ZCode")
		}
		route.Model = models[0]
		for _, model := range models {
			if strings.HasPrefix(model, "zai/glm-") {
				route.Model = model
				break
			}
		}
	}
	return ConfigureZCodeMagpie(ctx, home, route.Model)
}

func ZCodeLocalEnvironment(home string) ([]string, error) {
	model, gateway := readZCodeMagpieModel(home)
	gateway = gateway || model != ""
	var prefs struct {
		Magpie bool     `json:"magpie"`
		Off    []string `json:"magpie_off_agents"`
	}
	if raw, err := readNativeFile(filepath.Join(home, ".config/fennec/settings.json")); err == nil && json.Unmarshal(raw, &prefs) == nil {
		gateway = prefs.Magpie && !slices.Contains(prefs.Off, "zcode")
	}
	if gateway {
		return ZCodeGatewayEnvironment(home)
	}
	path := filepath.Join(home, ".local/fennec/zcode-native-provider.json")
	if _, err := readNativeFile(path); err == nil {
		return []string{"ZCODE_PERSONAL_PROVIDER_CONFIG_FILE=" + path}, nil
	}
	return nil, nil
}

func zcodeNativeEnvironment(root string) ([]string, error) {
	base := filepath.Join(root, "zcode")
	if err := os.MkdirAll(base, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(base, "credential-secret")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		secret := make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			return nil, err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil && !os.IsExist(err) {
			return nil, err
		}
		if err == nil {
			_, writeErr := file.WriteString(hex.EncodeToString(secret))
			closeErr := file.Close()
			if writeErr != nil {
				return nil, writeErr
			}
			if closeErr != nil {
				return nil, closeErr
			}
		}
	} else if err != nil {
		return nil, err
	}
	return []string{"ZCODE_DATA_BASE_DIR=" + base, "ZCODE_CREDENTIAL_SECRET_FILE=" + path}, nil
}

func ZCodeQuotaMessage(text string) string {
	if strings.Contains(text, "1113") && (strings.Contains(strings.ToLower(text), "insufficient balance") || strings.Contains(text, "PROVIDER_BUSINESS_ERROR")) {
		return "ZCode's account has no available model credits. Use Magpie or sign in with an account that has an active Coding Plan."
	}
	return ""
}

func ZCodeGatewayEnvironment(home string) ([]string, error) {
	if model, ready := readZCodeMagpieModel(home); model != "" && !ready {
		if err := ConfigureZCodeMagpie(context.Background(), home, model); err != nil {
			return nil, err
		}
	}
	root := filepath.Join(home, ".local/fennec/magpie-credentials")
	values, err := zcodeNativeEnvironment(root)
	if err != nil {
		return nil, err
	}
	return []string{values[1], "ZCODE_CREDENTIALS_FILE=" + filepath.Join(root, zcodeCredentials)}, nil
}

func zcodeModelState(home string) (NativeModelState, error) {
	state := NativeModelState{Agent: "zcode", Models: []NativeModelChoice{{ID: "", Name: "Default"}}}
	_, _, config, err := zcodeConfig(home)
	if err != nil {
		return state, err
	}
	for _, model := range zcodeMagpieModels(config) {
		state.Models = append(state.Models, NativeModelChoice{ID: model, Name: model, Provider: "magpie"})
	}
	state.Model, _ = readZCodeMagpieModel(home)
	return state, nil
}
