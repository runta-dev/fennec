package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/pelletier/go-toml/v2"
)

type NativeModelChoice struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Provider    string   `json:"provider,omitempty"`
	Efforts     []string `json:"efforts,omitempty"`
}
type NativeModelSelection struct {
	Refresh bool   `json:"refresh,omitempty"`
	Agent   string `json:"agent"`
	Model   string `json:"model"`
	Effort  string `json:"effort,omitempty"`
}
type NativeModelState struct {
	Agent  string              `json:"agent"`
	Model  string              `json:"model"`
	Effort string              `json:"effort,omitempty"`
	Models []NativeModelChoice `json:"models"`
}

func NativeModelFamily(agent, model string) bool {
	if model == "" {
		return true
	}
	if len(model) > 256 || strings.ContainsAny(model, "\x00\r\n\t ") {
		return false
	}
	switch agent {
	case "codex":
		return regexp.MustCompile(`^(gpt-|chatgpt-|codex-|o[1-9](?:-|$))[a-zA-Z0-9._-]*$`).MatchString(model)
	case "claude":
		base := strings.TrimSuffix(model, "[1m]")
		return base == "sonnet" || base == "opus" || base == "haiku" || base == "opusplan" || base == "fable" || regexp.MustCompile(`^claude-[a-zA-Z0-9._-]+$`).MatchString(base)
	case "pi":
		provider, id, ok := strings.Cut(model, "/")
		return ok && provider != "" && provider != "magpie" && id != ""
	case "cursor":
		return cursorModelFamily(model)
	case "kimi":
		// A key of config.toml's [models] table, e.g. "kimi-code/k3.1-pro".
		return !strings.HasPrefix(model, "magpie/") && regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]*$`).MatchString(model)
	}
	return false
}
func nativeModelID(agent, model string) string {
	for _, prefix := range map[string][]string{"codex": {"codex/", "openai/"}, "claude": {"claude/", "anthropic/"}}[agent] {
		model = strings.TrimPrefix(model, prefix)
	}
	if !NativeModelFamily(agent, model) {
		return ""
	}
	return model
}
func jsonObject(data []byte) map[string]any {
	var value map[string]any
	_ = json.Unmarshal(data, &value)
	if value == nil {
		value = map[string]any{}
	}
	return value
}
func stringValue(value any) string { s, _ := value.(string); return s }

// Native mode owns only the vendor-native model namespace. Invalid inherited
// gateway models are removed, letting the native agent choose its default.
func sanitizeNativeModelFile(name string, data []byte) ([]byte, error) {
	switch name {
	case "codex/config.toml":
		var cfg map[string]any
		if toml.Unmarshal(data, &cfg) != nil {
			return nil, fmt.Errorf("invalid Codex configuration")
		}
		model := nativeModelID("codex", stringValue(cfg["model"]))
		if model == "" {
			delete(cfg, "model")
			delete(cfg, "model_reasoning_effort")
			delete(cfg, "model_reasoning_summary")
			delete(cfg, "model_verbosity")
		} else {
			cfg["model"] = model
		}
		return toml.Marshal(cfg)
	case "claude/settings.json":
		var cfg map[string]any
		if json.Unmarshal(data, &cfg) != nil || cfg == nil {
			return nil, fmt.Errorf("invalid native model settings")
		}
		model := nativeModelID("claude", stringValue(cfg["model"]))
		if model == "" {
			delete(cfg, "model")
		} else {
			cfg["model"] = model
		}
		env, _ := cfg["env"].(map[string]any)
		for _, key := range []string{"ANTHROPIC_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "CLAUDE_CODE_SUBAGENT_MODEL"} {
			if value, ok := env[key]; ok {
				model := nativeModelID("claude", stringValue(value))
				if model == "" {
					delete(env, key)
				} else {
					env[key] = model
				}
			}
		}
		return json.Marshal(cfg)
	}
	return data, nil
}

func nativeModelFile(agent string) string {
	return map[string]string{"codex": "codex/config.toml", "claude": "claude/settings.json", "pi": "pi/settings.json", "kimi": kimiConfigFile, "cursor": cursorModelFile}[agent]
}
func nativeSettings(root, agent string) (map[string]any, []byte, error) {
	name := nativeModelFile(agent)
	if name == "" {
		return nil, nil, fmt.Errorf("native model settings unavailable for this agent")
	}
	raw, err := readNativeFile(filepath.Join(root, name))
	if os.IsNotExist(err) {
		return map[string]any{}, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if strings.HasSuffix(name, ".toml") {
		var value map[string]any
		if toml.Unmarshal(raw, &value) != nil {
			return nil, nil, fmt.Errorf("invalid native model settings")
		}
		if value == nil {
			value = map[string]any{}
		}
		return value, raw, nil
	}
	var value map[string]any
	if json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, nil, fmt.Errorf("invalid native model settings")
	}
	return value, raw, nil
}
func NativeModels(ctx context.Context, home, agent string, refresh bool) (NativeModelState, error) {
	return nativeModels(ctx, home, agent, refresh, true)
}

func StoredNativeModels(ctx context.Context, home, agent string) (NativeModelState, error) {
	return nativeModels(ctx, home, agent, false, false)
}

func nativeModels(ctx context.Context, home, agent string, refresh, execute bool) (NativeModelState, error) {
	state := NativeModelState{Agent: agent, Models: []NativeModelChoice{{ID: "", Name: "Default"}}}
	if agent == "zcode" {
		return state, nil
	}
	root, _, err := NativeAccountRoot(home, agent)
	if err != nil {
		return state, err
	}
	cfg, _, err := nativeSettings(root, agent)
	if err != nil {
		return state, err
	}
	state.Model = stringValue(cfg["model"])
	if agent == "codex" {
		state.Model = nativeModelID(agent, state.Model)
		state.Effort = stringValue(cfg["model_reasoning_effort"])
	}
	if agent == "claude" {
		state.Model = nativeModelID(agent, state.Model)
	}
	if agent == "pi" {
		provider, model := stringValue(cfg["defaultProvider"]), stringValue(cfg["defaultModel"])
		if provider != "" && model != "" {
			state.Model = provider + "/" + model
		}
	}
	if agent == "kimi" {
		state.Model = stringValue(cfg["default_model"])
		if !NativeModelFamily(agent, state.Model) {
			state.Model = ""
		}
	}
	if agent == "cursor" {
		state.Model = stringValue(cfg["model"])
		if !NativeModelFamily(agent, state.Model) {
			state.Model = ""
		}
	}
	add := func(choice NativeModelChoice) {
		if !NativeModelFamily(agent, choice.ID) {
			return
		}
		for _, prior := range state.Models {
			if prior.ID == choice.ID {
				return
			}
		}
		if len(state.Models) >= 512 {
			return
		}
		if choice.Name == "" || len(choice.Name) > 256 {
			choice.Name = choice.ID
		}
		state.Models = append(state.Models, choice)
	}
	// A scoped service can publish its signed-in provider's catalog without
	// starting a disposable agent or copying any client credentials.
	if raw, err := readNativeFile(filepath.Join(root, agent, "fennec-models.json")); err == nil {
		var catalog []NativeModelChoice
		if json.Unmarshal(raw, &catalog) == nil {
			for _, choice := range catalog {
				add(choice)
			}
		}
	}
	switch agent {
	case "codex":
		raw, _ := readNativeFile(filepath.Join(root, "codex/models_cache.json"))
		var cache struct {
			Models []struct {
				Slug       string `json:"slug"`
				Name       string `json:"display_name"`
				Visibility string `json:"visibility"`
				Levels     []struct {
					Effort string `json:"effort"`
				} `json:"supported_reasoning_levels"`
			} `json:"models"`
		}
		if json.Unmarshal(raw, &cache) == nil {
			for _, m := range cache.Models {
				if m.Visibility == "hide" {
					continue
				}
				choice := NativeModelChoice{ID: m.Slug, Name: m.Name, Provider: "openai"}
				for _, level := range m.Levels {
					if regexp.MustCompile(`^[a-z]{1,16}$`).MatchString(level.Effort) {
						choice.Efforts = append(choice.Efforts, level.Effort)
					}
				}
				add(choice)
			}
		}
	case "claude":
		raw, _ := readNativeFile(filepath.Join(root, "claude/.claude.json"))
		for _, choice := range claudeNativeModels(cfg, raw) {
			add(choice)
		}
	case "pi":
		providers := nativePiProviders(root)
		provider, _, _ := strings.Cut(state.Model, "/")
		if !providers[provider] || !NativeModelFamily(agent, state.Model) {
			state.Model = ""
			state.Effort = ""
		}
		raw, _ := readNativeFile(filepath.Join(root, "pi/models.json"))
		var custom struct {
			Providers map[string]struct {
				Models []struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"models"`
			} `json:"providers"`
		}
		_ = json.Unmarshal(raw, &custom)
		for provider, cfg := range custom.Providers {
			if providers[provider] {
				for _, model := range cfg.Models {
					add(NativeModelChoice{ID: provider + "/" + model.ID, Name: model.Name, Provider: provider})
				}
			}
		}
		if refresh {
			for _, choice := range piListedModels(ctx, home) {
				if providers[choice.Provider] {
					add(choice)
				}
			}
		}
	case "cursor":
		// Effort is part of a Cursor model's id (e.g. -high), so none carry one.
		if !execute {
			break
		}
		listed, err := cursorListedModels(ctx, home, refresh)
		if err != nil {
			return state, err
		}
		for _, choice := range listed {
			add(choice)
		}
	case "kimi":
		models, _ := cfg["models"].(map[string]any)
		names := make([]string, 0, len(models))
		for name := range models {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			model, _ := models[name].(map[string]any)
			add(NativeModelChoice{ID: name, Name: stringValue(model["display_name"]), Provider: stringValue(model["provider"])})
		}
		if state.Model != "" && models[state.Model] == nil {
			state.Model = ""
		}
	}
	return state, nil
}

type claudeModelInfo struct {
	id, family, variant   string
	major, minor, date    int
	hasMinor, ctx1M, okay bool
}

var (
	claudeDateSuffix      = regexp.MustCompile(`-(\d{8})$`)
	claudeModernIDPattern = regexp.MustCompile(`^claude-([a-z]+)-(\d{1,2})(?:[.-](\d{1,2}))?(?:-([a-z0-9-]+))?$`)
	claudeLegacyIDPattern = regexp.MustCompile(`^claude-(\d{1,2})(?:[.-](\d{1,2}))?-([a-z]+)(?:-([a-z0-9-]+))?$`)
	claudeContextPattern  = regexp.MustCompile(`(?i)\b\d+[km]\b`)
	claudeVersionPattern  = regexp.MustCompile(`\b\d+(?:\.\d+)?\b`)
	claudeLabelIDPattern  = regexp.MustCompile(`\bclaude-[a-zA-Z0-9._-]+(?:\[1m\])?`)
)

func parseClaudeModelID(id string) claudeModelInfo {
	base := strings.TrimSuffix(id, "[1m]")
	info := claudeModelInfo{id: id, ctx1M: base != id}
	if !strings.HasPrefix(base, "claude-") {
		info.family = strings.ToLower(base)
		return info
	}
	if m := claudeDateSuffix.FindStringSubmatch(base); m != nil {
		info.date, _ = strconv.Atoi(m[1])
		base = strings.TrimSuffix(base, m[0])
	}
	var maj, min string
	if m := claudeModernIDPattern.FindStringSubmatch(strings.ToLower(base)); m != nil {
		info.family, maj, min, info.variant = m[1], m[2], m[3], m[4]
	} else if m := claudeLegacyIDPattern.FindStringSubmatch(strings.ToLower(base)); m != nil {
		maj, min, info.family, info.variant = m[1], m[2], m[3], m[4]
	} else {
		return info
	}
	if info.major, _ = strconv.Atoi(maj); info.major <= 0 {
		return claudeModelInfo{id: id, ctx1M: info.ctx1M}
	}
	if min != "" {
		info.minor, _ = strconv.Atoi(min)
		info.hasMinor = true
	}
	info.okay = true
	return info
}

func claudeTitle(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}

func claudeHasVersion(label string) bool {
	return claudeVersionPattern.MatchString(claudeContextPattern.ReplaceAllString(label, ""))
}

func claudeWith1M(label string, ctx1M bool) string {
	if ctx1M && !strings.Contains(strings.ToLower(label), "1m") {
		return label + " (1M)"
	}
	return label
}

func claudeLabelModelID(label string, ctx1M bool) string {
	id := nativeModelID("claude", strings.TrimRight(claudeLabelIDPattern.FindString(label), "."))
	if !strings.HasPrefix(id, "claude-") {
		return ""
	}
	if ctx1M && !strings.HasSuffix(id, "[1m]") {
		id += "[1m]"
	}
	return id
}

func claudeModelDisplayName(id, label string) string {
	label, info := strings.TrimSpace(label), parseClaudeModelID(id)
	if label != "" && claudeHasVersion(label) {
		return claudeWith1M(label, info.ctx1M)
	}
	if info.okay {
		name := fmt.Sprintf("%s %d", claudeTitle(info.family), info.major)
		if info.hasMinor {
			name = fmt.Sprintf("%s.%d", name, info.minor)
		}
		for _, w := range strings.Split(info.variant, "-") {
			if w != "" {
				name += " " + claudeTitle(w)
			}
		}
		return claudeWith1M(name, info.ctx1M)
	}
	if label != "" {
		return claudeWith1M(label, info.ctx1M)
	}
	return id
}

func claudeNativeModels(cfg map[string]any, raw []byte) []NativeModelChoice {
	type opt struct {
		Value, Label, Description string
		Disabled                  bool
	}
	type acc struct {
		Name        string `json:"apiName"`
		Label       string `json:"label"`
		DisplayName string `json:"displayName"`
		Description string `json:"description"`
		Entitled    bool   `json:"entitled"`
	}
	var top map[string]json.RawMessage
	var options []opt
	var access []acc
	if len(raw) > 0 && json.Unmarshal(raw, &top) == nil {
		_ = json.Unmarshal(top["additionalModelOptionsCache"], &options)
		if data := top["modelAccessCache"]; len(data) > 0 && json.Unmarshal(data, &access) != nil {
			var byID map[string]acc
			if json.Unmarshal(data, &byID) == nil {
				keys := make([]string, 0, len(byID))
				for k := range byID {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					e := byID[k]
					if e.Name == "" {
						e.Name = k
					}
					access = append(access, e)
				}
			}
		}
	}

	env, _ := cfg["env"].(map[string]any)
	denied, entitledSet := map[string]bool{}, map[string]bool{}
	labels, descs := map[string]string{}, map[string]string{}
	optionLabels, optionDescs := map[string]string{}, map[string]string{}
	var entitledIDs, optionIDs []string
	for _, a := range access {
		id := nativeModelID("claude", a.Name)
		if id == "" {
			continue
		}
		if !a.Entitled {
			denied[id] = true
			continue
		}
		entitledSet[id] = true
		entitledIDs = append(entitledIDs, id)
		if a.Label != "" && labels[id] == "" {
			labels[id] = a.Label
		} else if a.DisplayName != "" && labels[id] == "" {
			labels[id] = a.DisplayName
		}
		if d := strings.TrimSpace(a.Description); d != "" && descs[id] == "" {
			descs[id] = d
		}
	}
	isDenied := func(id string) bool {
		base := strings.TrimSuffix(id, "[1m]")
		return denied[id] || (base != id && denied[base] && !entitledSet[id])
	}
	for _, m := range options {
		id := nativeModelID("claude", m.Value)
		if id == "" || m.Disabled || isDenied(id) {
			continue
		}
		optionIDs = append(optionIDs, id)
		if m.Label != "" {
			labels[id] = m.Label
			optionLabels[id] = m.Label
		}
		if d := strings.TrimSpace(m.Description); d != "" {
			descs[id] = d
			optionDescs[id] = d
		}
	}

	allIDs := append(optionIDs, entitledIDs...)
	seen, deduped := map[string]bool{}, map[string]bool{}
	resolveAlias := func(alias string) NativeModelChoice {
		base := strings.TrimSuffix(alias, "[1m]")
		ctx1M, title := base != alias, claudeTitle(base)
		pinned := nativeModelID("claude", stringValue(env["ANTHROPIC_DEFAULT_"+strings.ToUpper(base)+"_MODEL"]))
		if !strings.HasPrefix(pinned, "claude-") {
			pinned = ""
		}
		if pinned != "" {
			resolved := pinned
			if ctx1M && !strings.HasSuffix(resolved, "[1m]") {
				resolved += "[1m]"
			}
			deduped[resolved] = true
			name, desc := claudeModelDisplayName(resolved, labels[resolved]), resolved
			if parseClaudeModelID(resolved).family != base {
				name = fmt.Sprintf("%s (%s)", title, claudeWith1M(name, ctx1M))
			}
			if descs[resolved] != "" {
				desc = descs[resolved]
			}
			return NativeModelChoice{ID: alias, Name: name, Description: desc, Provider: "anthropic"}
		}
		if label := strings.TrimSpace(optionLabels[alias]); label != "" {
			resolved := claudeLabelModelID(label, ctx1M)
			if resolved != "" {
				deduped[resolved] = true
			}
			if resolved != "" || claudeHasVersion(label) {
				return NativeModelChoice{ID: alias, Name: claudeWith1M(label, ctx1M), Description: optionDescs[alias], Provider: "anthropic"}
			}
		}
		if ctx1M {
			return NativeModelChoice{ID: alias, Name: title + " (1M) · latest", Description: optionDescs[alias], Provider: "anthropic"}
		}
		return NativeModelChoice{ID: alias, Name: title + " · latest", Description: optionDescs[alias], Provider: "anthropic"}
	}

	var choices []NativeModelChoice
	addAlias := func(id string) {
		if !seen[id] && !isDenied(id) {
			seen[id] = true
			choices = append(choices, resolveAlias(id))
		}
	}
	for _, alias := range []string{"sonnet", "opus", "haiku"} {
		addAlias(alias)
	}
	for _, id := range allIDs {
		switch strings.TrimSuffix(id, "[1m]") {
		case "sonnet", "opus", "haiku", "fable":
			addAlias(id)
		}
	}
	for _, id := range allIDs {
		if seen[id] || deduped[id] {
			continue
		}
		seen[id] = true
		name, desc := claudeModelDisplayName(id, labels[id]), descs[id]
		if desc == "" && strings.HasPrefix(id, "claude-") && name != id {
			desc = id
		}
		choices = append(choices, NativeModelChoice{ID: id, Name: name, Description: desc, Provider: "anthropic"})
	}
	return choices
}
func nativePiProviders(root string) map[string]bool {
	return nativePiProviderFiles(func(name string) []byte { data, _ := readNativeFile(filepath.Join(root, name)); return data })
}
func nativePiProviderFiles(read func(string) []byte) map[string]bool {

	connected := map[string]bool{}
	raw := read("pi/auth.json")
	for provider, value := range jsonObject(raw) {
		entry, _ := value.(map[string]any)
		if stringValue(entry["key"]) != "" || stringValue(entry["access"]) != "" {
			connected[provider] = true
		}
	}
	raw = read("env.json")
	env := jsonObject(raw)
	for key, provider := range map[string]string{"OPENAI_API_KEY": "openai", "ANTHROPIC_API_KEY": "anthropic", "GEMINI_API_KEY": "google", "GOOGLE_API_KEY": "google", "OPENROUTER_API_KEY": "openrouter", "GROQ_API_KEY": "groq", "XAI_API_KEY": "xai", "MISTRAL_API_KEY": "mistral"} {
		if stringValue(env[key]) != "" {
			connected[provider] = true
		}
	}
	raw = read("pi/models.json")
	cfg := jsonObject(raw)
	providers, _ := cfg["providers"].(map[string]any)
	for provider, value := range providers {
		entry, _ := value.(map[string]any)
		if nativeProviderKey(entry, mapStringValues(env)) {
			connected[provider] = true
		}
	}
	delete(connected, "magpie")
	return connected
}
func mapStringValues(m map[string]any) map[string]string {
	r := map[string]string{}
	for k, v := range m {
		if s, ok := v.(string); ok {
			r[k] = s
		}
	}
	return r
}

type modelOutput struct{ bytes.Buffer }

func (b *modelOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 1<<20 {
		return 0, fmt.Errorf("model list too large")
	}
	return b.Buffer.Write(p)
}
func piListedModels(ctx context.Context, home string) []NativeModelChoice {
	step, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	command := exec.CommandContext(step, "pi", "--no-extensions", "--no-skills", "--list-models")
	root, _, err := NativeAccountRoot(home, "pi")
	if err != nil {
		return nil
	}
	command.Dir = filepath.Join(root, "pi")
	env, err := nativeAgentEnvironment(home, "pi")
	if err != nil {
		return nil
	}
	command.Env = append(env, "NO_COLOR=1", "TERM=dumb")
	output := &modelOutput{}
	command.Stdout = output
	command.WaitDelay = time.Second
	if command.Run() != nil {
		return nil
	}
	var choices []NativeModelChoice
	for _, line := range strings.Split(output.String(), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] == "provider" || !regexp.MustCompile(`^[a-z0-9_-]+$`).MatchString(fields[0]) {
			continue
		}
		id := fields[0] + "/" + fields[1]
		if NativeModelFamily("pi", id) {
			choices = append(choices, NativeModelChoice{ID: id, Name: fields[1], Provider: fields[0]})
		}
	}
	return choices
}
func ValidateNativeSelection(choice NativeModelSelection, state NativeModelState) error {
	if choice.Agent != state.Agent || !NativeModelFamily(choice.Agent, choice.Model) {
		return fmt.Errorf("choose a native model supported by this agent")
	}
	if choice.Agent == "cursor" && choice.Effort != "" {
		return fmt.Errorf("Cursor models carry their effort in the model id (for example claude-opus-5-5-high); choose that model and leave the effort out")
	}
	for _, model := range state.Models {
		if model.ID == choice.Model {
			if choice.Effort == "" {
				return nil
			}
			for _, effort := range model.Efforts {
				if effort == choice.Effort {
					return nil
				}
			}
			return fmt.Errorf("reasoning effort is not supported by this model")
		}
	}
	return fmt.Errorf("model is not in this agent's native model list")
}
func writeNativeSelection(home string, choice NativeModelSelection) error {
	root, _, err := NativeAccountRoot(home, choice.Agent)
	if err != nil {
		return err
	}
	cfg, previous, err := nativeSettings(root, choice.Agent)
	if err != nil {
		return err
	}
	switch choice.Agent {
	case "codex":
		if choice.Model == "" {
			delete(cfg, "model")
		} else {
			cfg["model"] = choice.Model
		}
		if choice.Effort == "" {
			delete(cfg, "model_reasoning_effort")
		} else {
			cfg["model_reasoning_effort"] = choice.Effort
		}
	case "claude":
		if choice.Model == "" {
			delete(cfg, "model")
		} else {
			cfg["model"] = choice.Model
		}
	case "pi":
		if choice.Model == "" {
			delete(cfg, "defaultModel")
			delete(cfg, "defaultProvider")
		} else {
			provider, id, _ := strings.Cut(choice.Model, "/")
			cfg["defaultProvider"], cfg["defaultModel"] = provider, id
		}
	case "cursor":
		if choice.Model == "" {
			delete(cfg, "model")
		} else {
			cfg["model"] = choice.Model
		}
	case "kimi":
		if choice.Model == "" {
			delete(cfg, "default_model")
		} else {
			models, _ := cfg["models"].(map[string]any)
			if models[choice.Model] == nil {
				return fmt.Errorf("unsupported native model")
			}
			cfg["default_model"] = choice.Model
		}
	}
	var data []byte
	if strings.HasSuffix(nativeModelFile(choice.Agent), ".toml") {
		data, err = toml.Marshal(cfg)
	} else {
		data, err = json.Marshal(cfg)
	}
	if err != nil {
		return err
	}
	path := filepath.Join(root, nativeModelFile(choice.Agent))
	relative, err := filepath.Rel(home, filepath.Dir(path))
	if err != nil {
		return err
	}
	if err = ensureNativeDirectory(home, relative); err != nil {
		return err
	}
	marker := filepath.Join(root, ".baseline.json")
	baseline := map[string]credentialPair{}
	raw, readErr := readNativeFile(marker)
	if readErr == nil {
		if json.Unmarshal(raw, &baseline) != nil || baseline == nil {
			return fmt.Errorf("invalid native baseline")
		}
	} else if !os.IsNotExist(readErr) {
		return readErr
	}
	if err = atomicCredential(path, data, credentialWrite{previous: previous, existed: previous != nil}); err != nil {
		return err
	}
	value := baseline[nativeModelFile(choice.Agent)]
	value.Remote = credentialHash(data)
	baseline[nativeModelFile(choice.Agent)] = value
	raw, _ = json.Marshal(baseline)
	return atomicCredential(marker, raw)
}
func SetNativeModel(ctx context.Context, home string, choice NativeModelSelection) (NativeModelState, error) {
	return SetNativeModelWithRefresh(ctx, home, choice, true)
}

func SetNativeModelWithRefresh(ctx context.Context, home string, choice NativeModelSelection, refresh bool) (NativeModelState, error) {
	if !NativeAgent(home, choice.Agent) {
		return NativeModelState{}, fmt.Errorf("native model settings require native mode")
	}
	var state NativeModelState
	var err error
	root := filepath.Join(home, ".local/fennec/native")
	if err = ensureNativeDirectory(home, ".local/fennec/native"); err != nil {
		return state, err
	}
	lock, err := os.OpenFile(filepath.Join(root, ".lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return state, err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK {
			return state, err
		}
		select {
		case <-ctx.Done():
			return state, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if !NativeAgent(home, choice.Agent) {
		return state, fmt.Errorf("native mode changed")
	}
	state, err = nativeModels(ctx, home, choice.Agent, false, refresh)
	if err != nil {
		return state, err
	}
	if err = ValidateNativeSelection(choice, state); err != nil {
		if !refresh {
			return state, err
		}
		state, err = NativeModels(ctx, home, choice.Agent, true)
		if err != nil {
			return state, err
		}
		if err = ValidateNativeSelection(choice, state); err != nil {
			return state, err
		}
	}
	if err = writeNativeSelection(home, choice); err != nil {
		return state, err
	}
	state.Model = choice.Model
	state.Effort = choice.Effort
	return state, nil
}

// ApplyNativeSessionModel writes a validated choice into one session's private
// copy of the agent configuration; the stored default stays as it is.
func ApplyNativeSessionModel(home string, choice NativeModelSelection, state NativeModelState) error {
	if err := ValidateNativeSelection(choice, state); err != nil {
		return err
	}
	return writeNativeSelection(home, choice)
}

// Only model fields may be reconciled across a policy upgrade. Credentials and
// unrelated configuration retain the normal conflict checks.
func compatibleNativeNonModel(name string, a, b []byte) bool {
	decode := func(data []byte) (map[string]any, bool) {
		var cfg map[string]any
		var err error
		if name == "codex/config.toml" {
			err = toml.Unmarshal(data, &cfg)
		} else {
			err = json.Unmarshal(data, &cfg)
		}
		if err != nil || cfg == nil {
			return nil, false
		}
		switch name {
		case "codex/config.toml":
			for _, k := range []string{"model", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity"} {
				delete(cfg, k)
			}
		case "claude/settings.json":
			delete(cfg, "model")
		default:
			return nil, false
		}
		return cfg, true
	}
	x, ok := decode(a)
	if !ok {
		return false
	}
	y, ok := decode(b)
	if !ok {
		return false
	}
	// Cloud agents add their own TUI state. Preserve those extra keys; only
	// overlapping exported non-model fields must agree.
	for key := range x {
		if _, exists := y[key]; !exists && !(name == "codex/config.toml" && (key == "tui" || key == "notice" || key == "projects")) {
			return false
		}
	}
	for key, value := range y {
		ax, _ := json.Marshal(x[key])
		by, _ := json.Marshal(value)
		if !bytes.Equal(ax, by) {
			return false
		}
	}
	return true
}

func sanitizeNativePiSettings(data []byte, providers map[string]bool) ([]byte, error) {
	var cfg map[string]any
	if json.Unmarshal(data, &cfg) != nil || cfg == nil {
		return nil, fmt.Errorf("invalid Pi settings")
	}
	if provider := stringValue(cfg["defaultProvider"]); provider != "" && !providers[provider] {
		delete(cfg, "defaultProvider")
		delete(cfg, "defaultModel")
		delete(cfg, "defaultThinkingLevel")
	}
	return json.Marshal(cfg)
}

// nativeSettingsModelKeys lists the per-file keys owned by the cloud agent's
// explicit model choice. Everything else in these files is user preference.
func nativeSettingsModelKeys(name string) ([]string, bool) {
	switch name {
	case "codex/config.toml":
		return []string{"model", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity"}, true
	case "claude/settings.json":
		return []string{"model"}, true
	case "pi/settings.json":
		return []string{"defaultProvider", "defaultModel", "defaultThinkingLevel"}, true
	case kimiConfigFile:
		return []string{"default_model", "thinking"}, true
	case grokConfigFile:
		return []string{"models", "model"}, true
	case "opencode/config/opencode/opencode.json":
		return []string{"model", "small_model", "provider"}, true
	case "claude/.claude.json":
		// The Mac sends only the account identity; Claude Code keeps its own
		// runtime state (projects, counters, tips) in the cloud copy.
		return nil, true
	}
	return nil, false
}

// mergeNativeSettings resolves a settings file that changed on both computers
// without blocking preparation: local preference edits win, while the cloud
// keeps its own model choice and keys that only exist in the cloud copy.
// Credential files are not settings and never merge here.
func mergeNativeSettings(name string, cloud, local []byte) ([]byte, bool) {
	modelKeys, ok := nativeSettingsModelKeys(name)
	if !ok {
		return nil, false
	}
	decode := func(data []byte) (map[string]any, bool) {
		var cfg map[string]any
		var err error
		if strings.HasSuffix(name, ".toml") {
			err = toml.Unmarshal(data, &cfg)
		} else {
			err = json.Unmarshal(data, &cfg)
		}
		return cfg, err == nil && cfg != nil
	}
	cloudCfg, ok := decode(cloud)
	if !ok {
		return nil, false
	}
	merged, ok := decode(local)
	if !ok {
		return nil, false
	}
	for key, value := range cloudCfg {
		if _, exists := merged[key]; !exists {
			merged[key] = value
		}
	}
	if name == kimiConfigFile {
		// Providers and models are tables of named entries: the Mac's
		// entries win, and entries only the cloud has (the cloud Magpie
		// gateway's) stay.
		for _, table := range []string{"providers", "models"} {
			cloudTable, _ := cloudCfg[table].(map[string]any)
			localTable, _ := merged[table].(map[string]any)
			if cloudTable == nil || localTable == nil {
				continue
			}
			for key, value := range cloudTable {
				if _, exists := localTable[key]; !exists {
					localTable[key] = value
				}
			}
		}
	}
	for _, key := range modelKeys {
		if value, exists := cloudCfg[key]; exists {
			merged[key] = value
		}
	}
	var out []byte
	var err error
	if strings.HasSuffix(name, ".toml") {
		out, err = toml.Marshal(merged)
	} else {
		out, err = json.Marshal(merged)
	}
	return out, err == nil
}
