package setup

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Scoping keeps a cloud sync to the providers the cloud agents use, of those
// the owner allowed (cloud_credential_consent.go). The same file filters run
// on the cloud computer when it prunes copies (PruneCloudCredentials).

// nativeCredentialProvider names the one provider a whole native file
// belongs to.
var nativeCredentialProvider = map[string]string{
	"claude/.credentials.json": "anthropic",
	"claude/.claude.json":      "anthropic",
	"codex/auth.json":          "openai",
	cursorAuthFile:             "cursor",
	agyAuthFile:                "google",
	grokAuthFile:               "xai",
	kimiCredentialFile:         "kimi-code",
	zcodeCredentials:           "zai",
}

// credentialEnvProvider names the provider of each secret variable in
// nativeEnvKeys. Variables it does not list are settings (AWS_REGION,
// thinking levels) and are not credentials.
var credentialEnvProvider = map[string]string{
	"OPENAI_API_KEY": "openai", "OPENAI_BASE_URL": "openai",
	"AZURE_OPENAI_API_KEY": "azure-openai",
	"ANTHROPIC_API_KEY":    "anthropic", "ANTHROPIC_AUTH_TOKEN": "anthropic", "ANTHROPIC_BASE_URL": "anthropic", "CLAUDE_CODE_OAUTH_TOKEN": "anthropic",
	"GEMINI_API_KEY": "google", "GOOGLE_API_KEY": "google",
	"GROQ_API_KEY": "groq", "OPENROUTER_API_KEY": "openrouter", "XAI_API_KEY": "xai", "MISTRAL_API_KEY": "mistral",
	"CURSOR_API_KEY":    "cursor",
	"AWS_ACCESS_KEY_ID": "amazon-bedrock", "AWS_SECRET_ACCESS_KEY": "amazon-bedrock", "AWS_SESSION_TOKEN": "amazon-bedrock",
}

func credentialHost(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// grokEntryProvider: an entry without its own endpoint, or one at x.ai, is
// the xAI account; any other endpoint is a provider of its own.
func grokEntryProvider(name string, entry map[string]any) string {
	host := credentialHost(stringValue(entry["base_url"]))
	if host == "" || host == "x.ai" || strings.HasSuffix(host, ".x.ai") {
		return "xai"
	}
	return CanonicalCredentialProvider(name)
}

func tomlObject(data []byte) map[string]any {
	var value map[string]any
	if toml.Unmarshal(data, &value) != nil {
		return nil
	}
	return value
}

func providerPrefix(model string) string {
	provider, _, ok := strings.Cut(model, "/")
	if !ok {
		return ""
	}
	return CanonicalCredentialProvider(provider)
}

// nativeAgentProviders returns the providers agent is set to use, from the
// files gathered for it.
func nativeAgentProviders(agent string, files map[string][]byte) []string {
	set := map[string]bool{}
	add := func(provider string) {
		if provider = CanonicalCredentialProvider(provider); provider != "" {
			set[provider] = true
		}
	}
	switch agent {
	case "claude":
		add("anthropic")
	case "codex":
		provider := stringValue(tomlObject(files["codex/config.toml"])["model_provider"])
		if provider == "" {
			provider = "openai"
		}
		add(provider)
	case "cursor":
		add("cursor")
	case "agy":
		add("google")
	case "zcode":
		add("zai")
	case "grok":
		config := tomlObject(files[grokConfigFile])
		models, _ := config["models"].(map[string]any)
		entries, _ := config["model"].(map[string]any)
		name := stringValue(models["default"])
		if entry, ok := entries[name].(map[string]any); ok {
			add(grokEntryProvider(name, entry))
		} else {
			add("xai")
		}
	case "pi":
		add(stringValue(jsonObject(files["pi/settings.json"])["defaultProvider"]))
	case "opencode":
		config := jsonObject(files["opencode/config/opencode/opencode.json"])
		for _, key := range []string{"model", "small_model"} {
			if provider := providerPrefix(stringValue(config[key])); provider != "" {
				set[provider] = true
			}
		}
	case "kimi":
		config := tomlObject(files[kimiConfigFile])
		models, _ := config["models"].(map[string]any)
		if model, ok := models[stringValue(config["default_model"])].(map[string]any); ok {
			add(stringValue(model["provider"]))
		} else if files[kimiCredentialFile] != nil {
			add("kimi-code")
		}
	}
	providers := make([]string, 0, len(set))
	for provider := range set {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	return providers
}

// nativeProviderItems lists, per provider, what the gathered files would
// copy of it. Names only.
func nativeProviderItems(files map[string][]byte) map[string][]string {
	items := map[string][]string{}
	add := func(provider, item string) {
		provider = CanonicalCredentialProvider(provider)
		if provider == "" || item == "" || slices.Contains(items[provider], item) {
			return
		}
		items[provider] = append(items[provider], item)
	}
	endpoint := func(provider, raw string) {
		if host := credentialHost(raw); host != "" {
			add(provider, "endpoint:"+host)
		}
	}
	for name, data := range files {
		if provider := nativeCredentialProvider[name]; provider != "" {
			add(provider, "sign_in")
			continue
		}
		switch name {
		case "pi/auth.json", "opencode/data/opencode/auth.json":
			for key, value := range jsonObject(data) {
				entry, _ := value.(map[string]any)
				if strings.Contains(strings.ToLower(stringValue(entry["type"])), "oauth") {
					add(key, "sign_in")
				} else {
					add(key, "api_key")
				}
			}
		case "pi/models.json":
			providers, _ := jsonObject(data)["providers"].(map[string]any)
			for key, value := range providers {
				entry, _ := value.(map[string]any)
				endpoint(key, stringValue(entry["baseUrl"]))
				if stringValue(entry["apiKey"]) != "" {
					add(key, "api_key")
				}
			}
		case "opencode/config/opencode/opencode.json":
			providers, _ := jsonObject(data)["provider"].(map[string]any)
			for key, value := range providers {
				entry, _ := value.(map[string]any)
				options, _ := entry["options"].(map[string]any)
				endpoint(key, stringValue(options["baseURL"]))
				if stringValue(options["apiKey"]) != "" {
					add(key, "api_key")
				}
			}
		case kimiConfigFile:
			providers, _ := tomlObject(data)["providers"].(map[string]any)
			for key, value := range providers {
				entry, _ := value.(map[string]any)
				endpoint(key, stringValue(entry["base_url"]))
				if stringValue(entry["api_key"]) != "" {
					add(key, "api_key")
				}
			}
		case grokConfigFile:
			entries, _ := tomlObject(data)["model"].(map[string]any)
			for key, value := range entries {
				entry, _ := value.(map[string]any)
				provider := grokEntryProvider(key, entry)
				endpoint(provider, stringValue(entry["base_url"]))
				if stringValue(entry["api_key"]) != "" {
					add(provider, "api_key")
				}
			}
		case "codex/config.toml":
			providers, _ := tomlObject(data)["model_providers"].(map[string]any)
			for key, value := range providers {
				entry, _ := value.(map[string]any)
				endpoint(key, stringValue(entry["base_url"]))
			}
		case "env.json":
			for key, value := range jsonObject(data) {
				if provider := credentialEnvProvider[key]; provider != "" && stringValue(value) != "" {
					add(provider, "env:"+key)
				}
			}
		case "claude/settings.json":
			env, _ := jsonObject(data)["env"].(map[string]any)
			for key, value := range env {
				if provider := credentialEnvProvider[key]; provider != "" && stringValue(value) != "" {
					add(provider, "env:"+key)
				}
			}
		}
	}
	for provider := range items {
		sort.Strings(items[provider])
	}
	return items
}

func filterJSONKeys(object map[string]any, keep func(string) bool) bool {
	changed := false
	for key := range object {
		if !keep(CanonicalCredentialProvider(key)) {
			delete(object, key)
			changed = true
		}
	}
	return changed
}

func filterEnvObject(object map[string]any, keep func(string) bool) bool {
	changed := false
	for key := range object {
		if provider := credentialEnvProvider[key]; provider != "" && !keep(provider) {
			delete(object, key)
			changed = true
		}
	}
	return changed
}

// filterNativeFile keeps of one native file what belongs to providers keep
// accepts. remove is true when the whole file belongs to another provider.
// Files that carry no credentials come back unchanged.
func filterNativeFile(name string, data []byte, keep func(string) bool) (out []byte, remove bool, err error) {
	if provider := nativeCredentialProvider[name]; provider != "" {
		return data, !keep(provider), nil
	}
	editJSON := func(edit func(map[string]any) bool) ([]byte, bool, error) {
		object := jsonObject(data)
		if object == nil {
			return data, false, nil
		}
		if !edit(object) {
			return data, false, nil
		}
		out, err := json.Marshal(object)
		return out, false, err
	}
	editTOML := func(edit func(map[string]any) bool) ([]byte, bool, error) {
		object := tomlObject(data)
		if object == nil {
			return data, false, nil
		}
		if !edit(object) {
			return data, false, nil
		}
		out, err := toml.Marshal(object)
		return out, false, err
	}
	switch name {
	case "pi/auth.json", "opencode/data/opencode/auth.json":
		return editJSON(func(object map[string]any) bool { return filterJSONKeys(object, keep) })
	case "pi/models.json":
		return editJSON(func(object map[string]any) bool {
			providers, ok := object["providers"].(map[string]any)
			return ok && filterJSONKeys(providers, keep)
		})
	case "opencode/config/opencode/opencode.json":
		return editJSON(func(object map[string]any) bool {
			providers, ok := object["provider"].(map[string]any)
			return ok && filterJSONKeys(providers, keep)
		})
	case "env.json":
		return editJSON(func(object map[string]any) bool { return filterEnvObject(object, keep) })
	case "claude/settings.json":
		return editJSON(func(object map[string]any) bool {
			env, ok := object["env"].(map[string]any)
			return ok && filterEnvObject(env, keep)
		})
	case "codex/config.toml":
		return editTOML(func(object map[string]any) bool {
			providers, ok := object["model_providers"].(map[string]any)
			return ok && filterJSONKeys(providers, keep)
		})
	case kimiConfigFile:
		return editTOML(func(object map[string]any) bool {
			providers, ok := object["providers"].(map[string]any)
			if !ok || !filterJSONKeys(providers, keep) {
				return false
			}
			models, _ := object["models"].(map[string]any)
			for key, value := range models {
				model, _ := value.(map[string]any)
				if !keep(CanonicalCredentialProvider(stringValue(model["provider"]))) {
					delete(models, key)
				}
			}
			if _, ok := models[stringValue(object["default_model"])]; !ok {
				delete(object, "default_model")
			}
			return true
		})
	case grokConfigFile:
		return editTOML(func(object map[string]any) bool {
			entries, ok := object["model"].(map[string]any)
			if !ok {
				return false
			}
			changed := false
			for key, value := range entries {
				entry, _ := value.(map[string]any)
				if !keep(grokEntryProvider(key, entry)) {
					delete(entries, key)
					changed = true
				}
			}
			return changed
		})
	}
	return data, false, nil
}

func decodeCredentialFiles(files map[string]string) map[string][]byte {
	decoded := map[string][]byte{}
	for name, encoded := range files {
		if raw, err := base64.StdEncoding.DecodeString(encoded); err == nil {
			decoded[name] = raw
		}
	}
	return decoded
}

func sortedNeeds(needs map[string]*CloudCredentialNeed) []CloudCredentialNeed {
	list := make([]CloudCredentialNeed, 0, len(needs))
	for _, need := range needs {
		sort.Strings(need.Agents)
		sort.Strings(need.Items)
		list = append(list, *need)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Provider < list[j].Provider })
	return list
}

// ScopeNativeAccounts keeps of a native gather only what each agent uses, of
// providers consent allows. blocked lists agents left without any allowed
// provider; they need the owner's consent (callers show it only for agents
// the cloud cannot run). Before the first review the shared environment is
// not sent, so the cloud keeps the copies it has.
func ScopeNativeAccounts(r ModelAccountsRequest, consent CloudCredentialConsent) (scoped ModelAccountsRequest, needs []CloudCredentialNeed, blocked []string) {
	files := decodeCredentialFiles(r.Files)
	byAgent := map[string][]string{}
	for name := range files {
		if name == "env.json" {
			continue
		}
		agent, _, _ := strings.Cut(name, "/")
		byAgent[agent] = append(byAgent[agent], name)
	}
	items := nativeProviderItems(files)
	collected := map[string]*CloudCredentialNeed{}
	uses := map[string][]string{}
	for agent := range byAgent {
		uses[agent] = nativeAgentProviders(agent, files)
		for _, provider := range uses[agent] {
			if len(items[provider]) == 0 {
				continue // Nothing of it on this Mac: nothing to allow.
			}
			need := collected[provider]
			if need == nil {
				need = &CloudCredentialNeed{Provider: provider, Items: append([]string{}, items[provider]...)}
				collected[provider] = need
			}
			need.Agents = append(need.Agents, agent)
		}
	}
	scoped = r
	scoped.Files = map[string]string{}
	needs = sortedNeeds(collected)
	allowed := map[string]bool{}
	for agent, names := range byAgent {
		agentKeep := map[string]bool{}
		for _, provider := range uses[agent] {
			if consent.Allows(provider) || len(items[provider]) == 0 {
				agentKeep[provider] = true
				allowed[provider] = true
			}
		}
		if len(agentKeep) == 0 {
			if len(uses[agent]) > 0 {
				blocked = append(blocked, agent)
			}
			continue
		}
		for _, name := range names {
			data, remove, err := filterNativeFile(name, files[name], func(provider string) bool { return agentKeep[provider] })
			if err != nil || remove {
				continue
			}
			scoped.Files[name] = base64.StdEncoding.EncodeToString(data)
		}
	}
	if env, ok := files["env.json"]; ok && consent.Reviewed {
		if data, _, err := filterNativeFile("env.json", env, func(provider string) bool { return allowed[provider] }); err == nil {
			scoped.Files["env.json"] = base64.StdEncoding.EncodeToString(data)
		}
	}
	sort.Strings(blocked)
	return scoped, needs, blocked
}

// magpieCredentialStores are the Magpie stores that hold credentials;
// migrations.json and plugin-providers.json hold none and always sync.
var magpieCredentialStores = map[string]bool{"providers.json": true, "logins.json": true, "plugin-auth.json": true}

func magpieProviderItems(files map[string][]byte) map[string][]string {
	items := map[string][]string{}
	add := func(provider, item string) {
		provider = CanonicalCredentialProvider(provider)
		if provider != "" && !slices.Contains(items[provider], item) {
			items[provider] = append(items[provider], item)
		}
	}
	if doc, ok := jsonObject(files["providers.json"])["providers"].([]any); ok {
		for _, value := range doc {
			entry, _ := value.(map[string]any)
			id := stringValue(entry["id"])
			for _, key := range []string{"baseUrl", "baseURL", "base_url", "url"} {
				if host := credentialHost(stringValue(entry[key])); host != "" {
					add(id, "endpoint:"+host)
				}
			}
			for _, key := range []string{"key", "apiKey", "api_key", "keys"} {
				if entry[key] != nil {
					add(id, "api_key")
				}
			}
		}
	}
	var logins []map[string]any
	if json.Unmarshal(files["logins.json"], &logins) == nil {
		for _, entry := range logins {
			add(stringValue(entry["agent"]), "sign_in")
		}
	}
	for key, value := range jsonObject(files["plugin-auth.json"]) {
		entry, _ := value.(map[string]any)
		base := strings.SplitN(key, "#", 2)[0]
		if stringValue(entry["type"]) == "api" {
			add(base, "api_key")
		} else {
			add(base, "sign_in")
		}
	}
	return items
}

// ScopeMagpieStores keeps of the Magpie stores only the providers the cloud
// routes use (gateway), of those consent allows. Before the first review no
// credential store is sent: an absent store never removes cloud accounts,
// while a filtered one removes the Mac-originated accounts it no longer has.
func ScopeMagpieStores(files map[string]string, gateway []string, consent CloudCredentialConsent) (map[string]string, []CloudCredentialNeed) {
	decoded := decodeCredentialFiles(files)
	items := magpieProviderItems(decoded)
	collected := map[string]*CloudCredentialNeed{}
	keep := map[string]bool{}
	for _, provider := range gateway {
		provider = CanonicalCredentialProvider(provider)
		if provider == "" {
			continue
		}
		if len(items[provider]) == 0 {
			continue // A cloud-only account: nothing of it leaves this Mac.
		}
		if collected[provider] == nil {
			collected[provider] = &CloudCredentialNeed{Provider: provider, Agents: []string{"magpie"}, Items: append([]string{}, items[provider]...)}
		}
		if consent.Allows(provider) {
			keep[provider] = true
		}
	}
	out := map[string]string{}
	for name, encoded := range files {
		if !magpieCredentialStores[name] {
			out[name] = encoded
			continue
		}
		if !consent.Reviewed {
			continue
		}
		data := decoded[name]
		switch name {
		case "providers.json":
			doc := jsonObject(data)
			list, ok := doc["providers"].([]any)
			if !ok {
				continue // An unknown shape is never sent whole.
			}
			kept := []any{}
			withheld := []string{}
			switches := map[string]any{}
			for _, value := range list {
				entry, ok := value.(map[string]any)
				if ok && keep[CanonicalCredentialProvider(stringValue(entry["id"]))] {
					kept = append(kept, entry)
				} else if ok && stringValue(entry["id"]) != "" {
					withheld = append(withheld, stringValue(entry["id"]))
					// Off and hidden are choices, not credentials: they follow
					// the Mac even for a provider whose entry stays here.
					state := map[string]any{}
					for _, name := range providerSwitchNames {
						state[name] = credentialTruth(entry[name])
					}
					switches[stringValue(entry["id"])] = state
				}
			}
			doc["providers"] = kept
			// Withheld is not removed: the cloud keeps its copy (FEN-1264).
			if len(withheld) > 0 {
				doc[withheldProvidersField] = withheld
				doc[providerSwitchesField] = switches
			}
			scopeRoutingGroups(doc, keep)
			data, _ = json.Marshal(doc)
		case "logins.json":
			var list []map[string]any
			if json.Unmarshal(data, &list) != nil {
				continue
			}
			kept := []map[string]any{}
			for _, entry := range list {
				if keep[CanonicalCredentialProvider(stringValue(entry["agent"]))] {
					kept = append(kept, entry)
				} else if stringValue(entry["id"]) != "" {
					// Only who the account is, no sign-in: the cloud reads it
					// as still on the Mac, so its copy stays (FEN-1264).
					kept = append(kept, map[string]any{"agent": entry["agent"], "id": entry["id"], "withheld": true})
				}
			}
			data, _ = json.Marshal(kept)
		case "plugin-auth.json":
			object := jsonObject(data)
			withheld := []string{}
			for key := range object {
				if !keep[CanonicalCredentialProvider(strings.SplitN(key, "#", 2)[0])] {
					delete(object, key)
					withheld = append(withheld, key)
				}
			}
			if len(object) == 0 {
				continue
			}
			if len(withheld) > 0 {
				sort.Strings(withheld)
				object[withheldPluginKey] = withheld
			}
			data, _ = json.Marshal(object)
		}
		out[name] = base64.StdEncoding.EncodeToString(data)
	}
	return out, sortedNeeds(collected)
}

// MagpieRouteProviders returns the providers of the routes' models.
func MagpieRouteProviders(routes []AgentRoute) []string {
	set := map[string]bool{}
	for _, route := range routes {
		if provider := providerPrefix(route.Model); provider != "" {
			set[provider] = true
		}
	}
	providers := make([]string, 0, len(set))
	for provider := range set {
		providers = append(providers, provider)
	}
	sort.Strings(providers)
	return providers
}

// MergeCloudCredentialNeeds joins native and Magpie needs of one provider.
func MergeCloudCredentialNeeds(lists ...[]CloudCredentialNeed) []CloudCredentialNeed {
	collected := map[string]*CloudCredentialNeed{}
	for _, list := range lists {
		for _, need := range list {
			merged := collected[need.Provider]
			if merged == nil {
				merged = &CloudCredentialNeed{Provider: need.Provider}
				collected[need.Provider] = merged
			}
			for _, agent := range need.Agents {
				if !slices.Contains(merged.Agents, agent) {
					merged.Agents = append(merged.Agents, agent)
				}
			}
			for _, item := range need.Items {
				if !slices.Contains(merged.Items, item) {
					merged.Items = append(merged.Items, item)
				}
			}
		}
	}
	return sortedNeeds(collected)
}

// NativeAgentCredentialProviders returns the providers agent uses in a gather.
func NativeAgentCredentialProviders(r ModelAccountsRequest, agent string) []string {
	return nativeAgentProviders(agent, decodeCredentialFiles(r.Files))
}

// Routing definitions are local preferences, not permission to expose other
// providers on the cloud. Send a group only when every member is allowed.
func scopeRoutingGroups(doc map[string]any, keep map[string]bool) {
	groups, ok := doc["groups"].([]any)
	if !ok {
		delete(doc, "groups")
		return
	}
	allowed := []any{}
	for _, value := range groups {
		group, _ := value.(map[string]any)
		members, _ := group["members"].([]any)
		valid := len(members) > 0
		for _, member := range members {
			valid = valid && keep[providerPrefix(stringValue(member))]
		}
		if valid {
			allowed = append(allowed, value)
		}
	}
	doc["groups"] = allowed
}
