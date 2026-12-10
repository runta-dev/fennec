package cli

import (
	"encoding/base64"
	"encoding/json"
	"fennec/internal/setup"
	"sort"
	"strconv"
	"strings"
)

type magpieAPIPreset struct {
	ID        string
	Name      string
	Preset    string
	Chat      string
	Responses string
	Anthropic string
	Gemini    string
}

var magpieAPIPresets = map[string]magpieAPIPreset{
	"anthropic":       {ID: "anthropic", Name: "Anthropic", Preset: "anthropic", Anthropic: "https://api.anthropic.com"},
	"openai":          {ID: "openai", Name: "OpenAI", Preset: "openai", Chat: "https://api.openai.com/v1", Responses: "https://api.openai.com/v1"},
	"google":          {ID: "google", Name: "Google Gemini", Preset: "google", Chat: "https://generativelanguage.googleapis.com/v1beta/openai"},
	"deepseek":        {ID: "deepseek", Name: "DeepSeek", Preset: "deepseek", Chat: "https://api.deepseek.com/v1", Responses: "https://api.deepseek.com/v1", Anthropic: "https://api.deepseek.com/anthropic"},
	"xai":             {ID: "xai", Name: "xAI", Preset: "xai", Chat: "https://api.x.ai/v1", Responses: "https://api.x.ai/v1", Anthropic: "https://api.x.ai"},
	"openrouter":      {ID: "openrouter", Name: "OpenRouter", Preset: "openrouter", Chat: "https://openrouter.ai/api/v1"},
	"groq":            {ID: "groq", Name: "Groq", Preset: "groq", Chat: "https://api.groq.com/openai/v1"},
	"mistral":         {ID: "mistral", Name: "Mistral", Preset: "mistral", Chat: "https://api.mistral.ai/v1"},
	"together":        {ID: "together", Name: "Together AI", Preset: "together", Chat: "https://api.together.xyz/v1"},
	"togetherai":      {ID: "together", Name: "Together AI", Preset: "together", Chat: "https://api.together.xyz/v1"},
	"fireworks":       {ID: "fireworks", Name: "Fireworks", Preset: "fireworks", Chat: "https://api.fireworks.ai/inference/v1"},
	"fireworks-ai":    {ID: "fireworks", Name: "Fireworks", Preset: "fireworks", Chat: "https://api.fireworks.ai/inference/v1"},
	"siliconflow":     {ID: "siliconflow", Name: "SiliconFlow", Preset: "siliconflow", Chat: "https://api.siliconflow.com/v1"},
	"moonshot":        {ID: "moonshot", Name: "Kimi", Preset: "moonshot", Chat: "https://api.moonshot.ai/v1", Anthropic: "https://api.moonshot.ai/anthropic"},
	"moonshotai":      {ID: "moonshot", Name: "Kimi", Preset: "moonshot", Chat: "https://api.moonshot.ai/v1", Anthropic: "https://api.moonshot.ai/anthropic"},
	"moonshot-cn":     {ID: "moonshot-cn", Name: "Kimi (China)", Preset: "moonshot-cn", Chat: "https://api.moonshot.cn/v1", Anthropic: "https://api.moonshot.cn/anthropic"},
	"moonshotai-cn":   {ID: "moonshot-cn", Name: "Kimi (China)", Preset: "moonshot-cn", Chat: "https://api.moonshot.cn/v1", Anthropic: "https://api.moonshot.cn/anthropic"},
	"kimi-code":       {ID: "kimi-code", Name: "Kimi Code", Preset: "kimi-code", Chat: "https://api.kimi.ai/coding/v1", Anthropic: "https://api.kimi.ai/coding"},
	"kimi-for-coding": {ID: "kimi-code", Name: "Kimi Code", Preset: "kimi-code", Chat: "https://api.kimi.ai/coding/v1", Anthropic: "https://api.kimi.ai/coding"},
	"zhipu":           {ID: "zhipu", Name: "Zhipu GLM", Preset: "zhipu", Chat: "https://open.bigmodel.cn/api/paas/v4", Anthropic: "https://open.bigmodel.cn/api/anthropic"},
	"zhipuai":         {ID: "zhipu", Name: "Zhipu GLM", Preset: "zhipu", Chat: "https://open.bigmodel.cn/api/paas/v4", Anthropic: "https://open.bigmodel.cn/api/anthropic"},
	"bigmodel":        {ID: "zhipu", Name: "Zhipu GLM", Preset: "zhipu", Chat: "https://open.bigmodel.cn/api/paas/v4", Anthropic: "https://open.bigmodel.cn/api/anthropic"},
	"zai":             {ID: "zai", Name: "Z.ai", Preset: "zai", Chat: "https://api.z.ai/api/paas/v4", Anthropic: "https://api.z.ai/api/anthropic"},
	"minimax":         {ID: "minimax", Name: "MiniMax", Preset: "minimax", Chat: "https://api.minimax.io/v1", Anthropic: "https://api.minimax.io/anthropic"},
	"minimax-cn":      {ID: "minimax-cn", Name: "MiniMax (China)", Preset: "minimax-cn", Chat: "https://api.minimaxi.com/v1", Anthropic: "https://api.minimaxi.com/anthropic"},
	"qwen":            {ID: "qwen", Name: "Qwen", Preset: "qwen", Chat: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"},
	"alibaba":         {ID: "qwen", Name: "Qwen", Preset: "qwen", Chat: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1"},
	"nvidia":          {ID: "nvidia", Name: "NVIDIA NIM", Preset: "nvidia", Chat: "https://integrate.api.nvidia.com/v1"},
	"opencode":        {ID: "opencode", Name: "OpenCode Zen", Preset: "opencode-zen", Chat: "https://opencode.ai/zen/v1", Responses: "https://opencode.ai/zen/v1", Anthropic: "https://opencode.ai/zen"},
	"opencode-zen":    {ID: "opencode-zen", Name: "OpenCode Zen", Preset: "opencode-zen", Chat: "https://opencode.ai/zen/v1", Responses: "https://opencode.ai/zen/v1", Anthropic: "https://opencode.ai/zen"},
	"opencode-go":     {ID: "opencode-go", Name: "OpenCode Go", Preset: "opencode-go", Chat: "https://opencode.ai/inference/go/openai/v1", Responses: "https://opencode.ai/inference/go/openai/v1", Anthropic: "https://opencode.ai/inference/go/anthropic", Gemini: "https://opencode.ai/inference/go/google/v1beta"},
}

func importString(value any) string {
	s, _ := value.(string)
	return strings.TrimSpace(s)
}

func importInt64(value any) (int64, bool) {
	switch v := value.(type) {
	case float64:
		return int64(v), true
	case int64:
		return v, true
	case int:
		return int64(v), true
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}

func importJSONObject(encoded string) map[string]any {
	if strings.TrimSpace(encoded) == "" {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) == 0 {
		return nil
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	return obj
}

func importEnvMap(source setup.ModelAccountsRequest) map[string]string {
	raw := importJSONObject(source.Files["env.json"])
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		if s := importString(v); s != "" {
			out[k] = s
		}
	}
	return out
}

func resolveConfigAPIKey(raw string, env map[string]string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "!") {
		return ""
	}
	if strings.HasPrefix(raw, "{env:") && strings.HasSuffix(raw, "}") {
		name := strings.TrimSpace(raw[len("{env:") : len(raw)-1])
		return strings.TrimSpace(env[name])
	}
	if v := strings.TrimSpace(env[raw]); v != "" {
		return v
	}
	return raw
}

func jwtEmailFromToken(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	if email := importString(claims["email"]); strings.Contains(email, "@") {
		return email
	}
	if profile, ok := claims["https://api.openai.com/profile"].(map[string]any); ok {
		if email := importString(profile["email"]); strings.Contains(email, "@") {
			return email
		}
	}
	return ""
}

// oauthEntryToMagpieLogin converts a multi-provider OAuth entry (OpenCode or Pi)
// into a Magpie logins.json record for providers Magpie natively supports.
func oauthEntryToMagpieLogin(agentID, providerID string, entry map[string]any) (map[string]any, bool) {
	access := importString(entry["access"])
	if access == "" {
		return nil, false
	}
	refresh := importString(entry["refresh"])
	expires, hasExpires := importInt64(entry["expires"])
	canonical := setup.CanonicalCredentialProvider(providerID)
	switch canonical {
	case "anthropic":
		oauth := map[string]any{"accessToken": access}
		if refresh != "" {
			oauth["refreshToken"] = refresh
		}
		if hasExpires && expires > 0 {
			oauth["expiresAt"] = expires
		}
		return map[string]any{
			"agent": "claude",
			"on":    true,
			"id":    "local-" + agentID + "-" + providerID,
			"user":  "claude",
			"auth":  map[string]any{"claudeAiOauth": oauth},
		}, true
	case "openai":
		tokens := map[string]any{"access_token": access}
		if refresh != "" {
			tokens["refresh_token"] = refresh
		}
		if idToken := importString(entry["id_token"]); idToken != "" {
			tokens["id_token"] = idToken
		}
		accountID := importString(entry["accountId"])
		if accountID == "" {
			accountID = importString(entry["account_id"])
		}
		if accountID != "" {
			tokens["account_id"] = accountID
		}
		user := jwtEmailFromToken(importString(entry["id_token"]))
		if user == "" {
			user = jwtEmailFromToken(access)
		}
		if user == "" {
			user = "codex"
		}
		return map[string]any{
			"agent": "codex",
			"on":    true,
			"id":    "local-" + agentID + "-" + providerID,
			"user":  user,
			"auth":  map[string]any{"auth_mode": "chatgpt", "tokens": tokens},
		}, true
	default:
		return nil, false
	}
}

func lookupMagpieAPIPreset(providerID string) (magpieAPIPreset, bool) {
	key := strings.ToLower(strings.TrimSpace(providerID))
	if preset, ok := magpieAPIPresets[key]; ok {
		return preset, true
	}
	canonical := setup.CanonicalCredentialProvider(key)
	if preset, ok := magpieAPIPresets[canonical]; ok {
		return preset, true
	}
	return magpieAPIPreset{}, false
}

func buildMagpieAPIProvider(providerID, apiKey, baseURL, displayName, protocolHint string, models []string) (map[string]any, bool) {
	apiKey = strings.TrimSpace(apiKey)
	baseURL = strings.TrimSpace(baseURL)
	if apiKey == "" {
		return nil, false
	}
	id := strings.ToLower(strings.TrimSpace(providerID))
	if id == "" || id == "magpie" {
		return nil, false
	}
	preset, hasPreset := lookupMagpieAPIPreset(id)
	if !hasPreset && baseURL == "" {
		return nil, false
	}
	entry := map[string]any{
		"id":  id,
		"key": apiKey,
	}
	if hasPreset {
		entry["id"] = preset.ID
		entry["name"] = preset.Name
		entry["preset"] = preset.Preset
		if baseURL == "" {
			if preset.Chat != "" {
				entry["chat"] = preset.Chat
			}
			if preset.Responses != "" {
				entry["responses"] = preset.Responses
			}
			if preset.Anthropic != "" {
				entry["anthropic"] = preset.Anthropic
			}
			if preset.Gemini != "" {
				entry["gemini"] = preset.Gemini
			}
		}
	}
	if displayName != "" {
		entry["name"] = displayName
	} else if _, ok := entry["name"]; !ok {
		entry["name"] = id
	}
	if baseURL != "" {
		hint := strings.ToLower(protocolHint)
		switch {
		case strings.Contains(hint, "anthropic") || setup.CanonicalCredentialProvider(id) == "anthropic":
			entry["anthropic"] = baseURL
		case strings.Contains(hint, "responses"):
			entry["responses"] = baseURL
		case strings.Contains(hint, "gemini") || strings.Contains(hint, "google-generative-ai"):
			entry["gemini"] = baseURL
		default:
			entry["chat"] = baseURL
		}
	}
	if len(models) > 0 {
		sort.Strings(models)
		entry["models"] = models
	}
	return entry, true
}

func encodeMagpieImportFiles(logins []map[string]any, providers []map[string]any) map[string]string {
	out := map[string]string{}
	if len(logins) > 0 {
		if data, err := json.Marshal(logins); err == nil {
			out["logins.json"] = base64.StdEncoding.EncodeToString(data)
		}
	}
	if len(providers) > 0 {
		if data, err := json.Marshal(map[string]any{"providers": providers}); err == nil {
			out["providers.json"] = base64.StdEncoding.EncodeToString(data)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func openCodeToMagpieFiles(source setup.ModelAccountsRequest) map[string]string {
	auth := importJSONObject(source.Files["opencode/data/opencode/auth.json"])
	cfg := importJSONObject(source.Files["opencode/config/opencode/opencode.json"])
	cfgProviders, _ := cfg["provider"].(map[string]any)
	env := importEnvMap(source)

	ids := map[string]bool{}
	for id := range auth {
		ids[id] = true
	}
	for id := range cfgProviders {
		ids[id] = true
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		if strings.ToLower(strings.TrimSpace(id)) == "magpie" {
			continue
		}
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)

	var logins []map[string]any
	var providers []map[string]any
	for _, id := range ordered {
		entry, _ := auth[id].(map[string]any)
		cfgEntry, _ := cfgProviders[id].(map[string]any)
		options, _ := cfgEntry["options"].(map[string]any)
		baseURL := importString(options["baseURL"])
		if baseURL == "" {
			baseURL = importString(options["baseUrl"])
		}
		displayName := importString(cfgEntry["name"])
		protocolHint := importString(cfgEntry["npm"])
		var models []string
		if modelMap, ok := cfgEntry["models"].(map[string]any); ok {
			for modelID := range modelMap {
				if m := strings.TrimSpace(modelID); m != "" {
					models = append(models, m)
				}
			}
		}

		kind := strings.ToLower(importString(entry["type"]))
		if kind == "oauth" || (kind == "" && importString(entry["access"]) != "") {
			if login, ok := oauthEntryToMagpieLogin("opencode", id, entry); ok {
				logins = append(logins, login)
			}
			continue
		}

		apiKey := ""
		if kind == "api" || kind == "api_key" || kind == "" {
			apiKey = importString(entry["key"])
		}
		if apiKey == "" {
			apiKey = resolveConfigAPIKey(importString(options["apiKey"]), env)
		}
		if provider, ok := buildMagpieAPIProvider(id, apiKey, baseURL, displayName, protocolHint, models); ok {
			providers = append(providers, provider)
		}
	}
	return encodeMagpieImportFiles(logins, providers)
}

func piToMagpieFiles(source setup.ModelAccountsRequest) map[string]string {
	auth := importJSONObject(source.Files["pi/auth.json"])
	modelsCfg := importJSONObject(source.Files["pi/models.json"])
	cfgProviders, _ := modelsCfg["providers"].(map[string]any)
	env := importEnvMap(source)

	ids := map[string]bool{}
	for id := range auth {
		ids[id] = true
	}
	for id := range cfgProviders {
		ids[id] = true
	}
	ordered := make([]string, 0, len(ids))
	for id := range ids {
		if strings.ToLower(strings.TrimSpace(id)) == "magpie" {
			continue
		}
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)

	var logins []map[string]any
	var providers []map[string]any
	for _, id := range ordered {
		entry, _ := auth[id].(map[string]any)
		cfgEntry, _ := cfgProviders[id].(map[string]any)
		baseURL := importString(cfgEntry["baseUrl"])
		if baseURL == "" {
			baseURL = importString(cfgEntry["baseURL"])
		}
		displayName := importString(cfgEntry["name"])
		protocolHint := importString(cfgEntry["api"])
		var models []string
		if list, ok := cfgEntry["models"].([]any); ok {
			for _, item := range list {
				if m, ok := item.(map[string]any); ok {
					if modelID := importString(m["id"]); modelID != "" {
						models = append(models, modelID)
					}
				}
			}
		}

		kind := strings.ToLower(importString(entry["type"]))
		if importString(entry["access"]) != "" && kind != "api_key" && kind != "api" {
			if login, ok := oauthEntryToMagpieLogin("pi", id, entry); ok {
				logins = append(logins, login)
			}
			continue
		}

		apiKey := importString(entry["key"])
		if apiKey == "" {
			apiKey = resolveConfigAPIKey(importString(cfgEntry["apiKey"]), env)
		}
		if provider, ok := buildMagpieAPIProvider(id, apiKey, baseURL, displayName, protocolHint, models); ok {
			providers = append(providers, provider)
		}
	}
	return encodeMagpieImportFiles(logins, providers)
}

// hasImportableMagpieCredentials reports whether files carry at least one
// non-withheld login, API provider, or plugin credential.
func hasImportableMagpieCredentials(files map[string]string) bool {
	if raw := files["logins.json"]; raw != "" {
		if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil {
			var list []map[string]any
			if json.Unmarshal(decoded, &list) == nil {
				for _, entry := range list {
					if withheld, _ := entry["withheld"].(bool); !withheld && importString(entry["agent"]) != "" {
						return true
					}
				}
			}
		}
	}
	if obj := importJSONObject(files["providers.json"]); obj != nil {
		if list, ok := obj["providers"].([]any); ok && len(list) > 0 {
			return true
		}
	}
	if obj := importJSONObject(files["plugin-auth.json"]); obj != nil {
		for key := range obj {
			if key != "fennec:withheld" {
				return true
			}
		}
	}
	return false
}

// nativeConfiguredGatewayModel maps an agent's locally configured native model
// (for OpenCode or Pi) to the provider/model identifier Magpie serves after
// importing that agent's credentials.
func nativeConfiguredGatewayModel(agentID string, source setup.ModelAccountsRequest) string {
	var providerID, modelID string
	var auth map[string]any
	switch agentID {
	case "opencode":
		cfg := importJSONObject(source.Files["opencode/config/opencode/opencode.json"])
		rawModel := importString(cfg["model"])
		var ok bool
		providerID, modelID, ok = strings.Cut(rawModel, "/")
		if !ok {
			return ""
		}
		auth = importJSONObject(source.Files["opencode/data/opencode/auth.json"])
	case "pi":
		cfg := importJSONObject(source.Files["pi/settings.json"])
		providerID = importString(cfg["defaultProvider"])
		modelID = importString(cfg["defaultModel"])
		auth = importJSONObject(source.Files["pi/auth.json"])
	default:
		return ""
	}
	providerID = strings.TrimSpace(providerID)
	modelID = strings.TrimSpace(modelID)
	if providerID == "" || modelID == "" || strings.EqualFold(providerID, "magpie") {
		return ""
	}
	if entry, ok := auth[providerID].(map[string]any); ok {
		kind := strings.ToLower(importString(entry["type"]))
		if importString(entry["access"]) != "" && kind != "api" && kind != "api_key" {
			switch setup.CanonicalCredentialProvider(providerID) {
			case "anthropic":
				return "claude/" + modelID
			case "openai":
				return "codex/" + modelID
			}
		}
	}
	if preset, ok := lookupMagpieAPIPreset(providerID); ok {
		return preset.ID + "/" + modelID
	}
	return strings.ToLower(providerID) + "/" + modelID
}
