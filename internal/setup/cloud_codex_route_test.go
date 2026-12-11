package setup

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

func TestCloudCodexRouteRepairsModelOnlyConfigWithReasoning(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", "")
	path := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("model='codex/gpt-6.2-astra'\nprofile='work'\n[profiles.work]\nmodel='old'\n[projects.test]\ntrust_level='trusted'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, ok := readConfiguredMagpieModel(home, "codex"); ok {
		t.Fatal("model name alone was accepted as gateway wiring")
	}
	if err := writeCloudCodexRoute(context.Background(), home, "codex/gpt-6.2-astra"); err != nil {
		t.Fatal(err)
	}
	route := AgentRoute{Agent: "codex", Model: "codex/gpt-6.2-astra", Reasoning: &AgentReasoning{Settings: map[string]any{"model_reasoning_effort": "high"}}}
	if err := applyRouteReasoning(context.Background(), home, route); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg["model_provider"] != "magpie" || cfg["model_reasoning_effort"] != "high" || cfg["projects"] == nil {
		t.Fatalf("lost configuration: %v", cfg)
	}
	profile := cfg["profiles"].(map[string]any)["work"].(map[string]any)
	if profile["model_provider"] != "magpie" || profile["model"] != route.Model || profile["model_reasoning_effort"] != "high" {
		t.Fatalf("profile overrides cloud route: %v", profile)
	}
}

func TestCloudCodexRouteCurrentNeedsGatewayWiring(t *testing.T) {
	wired := "model_provider='magpie'\nmodel='codex/gpt-test'\n[model_providers.magpie]\nbase_url='http://127.0.0.1:3425/v1'\n"
	for name, tc := range map[string]struct {
		config string
		want   bool
	}{
		"wired":                    {wired, true},
		"profile keeps the route":  {"profile='work'\n" + wired + "[profiles.work]\nmodel_reasoning_effort='high'\n", true},
		"model name alone":         {"model='codex/gpt-test'\n", false},
		"other model":              {"model_provider='magpie'\nmodel='codex/other'\n[model_providers.magpie]\nbase_url='http://127.0.0.1:3425/v1'\n", false},
		"provider without address": {"model_provider='magpie'\nmodel='codex/gpt-test'\n", false},
		"profile picks a model":    {"profile='work'\n" + wired + "[profiles.work]\nmodel='old'\n", false},
		"profile picks a provider": {"profile='work'\n" + wired + "[profiles.work]\nmodel_provider='openai'\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("CODEX_HOME", "")
			path := filepath.Join(home, ".codex", "config.toml")
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(tc.config), 0600); err != nil {
				t.Fatal(err)
			}
			if got := cloudCodexRouteCurrent(home, "codex/gpt-test"); got != tc.want {
				t.Fatalf("current = %v, want %v", got, tc.want)
			}
		})
	}
}
