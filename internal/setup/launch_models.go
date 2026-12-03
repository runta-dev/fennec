package setup

import (
	"context"
	"path/filepath"
	"sort"

	"github.com/pelletier/go-toml/v2"
)

// LaunchModels are the models agent can be started on here, and the one it
// starts on without a choice (FEN-743): its own account's when it runs
// natively (NativeModels), else what its Magpie configuration, the one the
// launch reads, offers. A Kimi Code started through Magpie only knows the
// models of ~/.kimi-code/config.toml; Claude Code and Codex pass a model name
// on to the gateway, so they keep their own list with the gateway's default.
func LaunchModels(ctx context.Context, home, agent string) (NativeModelState, error) {
	if agent == "zcode" && !NativeAgent(home, agent) {
		return zcodeModelState(home)
	}
	if NativeAgent(home, agent) {
		return NativeModels(ctx, home, agent, false)
	}
	if agent == "kimi" {
		return magpieKimiModels(home)
	}
	state, err := NativeModels(ctx, home, agent, false)
	state.Model, _ = readConfiguredMagpieModel(home, agent)
	return state, err
}

// magpieKimiModels lists the [models] of the Kimi Code configuration the
// gateway launch reads; Model is the gateway route it starts on.
func magpieKimiModels(home string) (NativeModelState, error) {
	state := NativeModelState{Agent: "kimi", Models: []NativeModelChoice{{ID: "", Name: "Default"}}}
	data, err := readNativeFile(filepath.Join(resolveAgentConfigDir(home, kimiHomeEnv, kimiHomeDefault), "config.toml"))
	if err != nil {
		return state, err
	}
	var cfg struct {
		DefaultModel string `toml:"default_model"`
		Models       map[string]struct {
			Name     string `toml:"display_name"`
			Provider string `toml:"provider"`
		} `toml:"models"`
	}
	if err = toml.Unmarshal(data, &cfg); err != nil {
		return state, err
	}
	names := make([]string, 0, len(cfg.Models))
	for name := range cfg.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if len(state.Models) >= 512 || len(name) > 120 {
			continue
		}
		m := cfg.Models[name]
		if m.Name == "" || len(m.Name) > 256 {
			m.Name = name
		}
		state.Models = append(state.Models, NativeModelChoice{ID: name, Name: m.Name, Provider: m.Provider})
	}
	if _, exists := cfg.Models[cfg.DefaultModel]; exists {
		state.Model = cfg.DefaultModel
	}
	return state, nil
}
