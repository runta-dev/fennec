package setup

import (
	"encoding/json"
	"math/rand"
	"testing"

	"fennec/internal/proptest"

	"github.com/pelletier/go-toml/v2"
)

// Merging a native settings file carries the Mac's reasoning defaults into the
// cloud copy exactly, including removals, and leaves every other cloud field
// as it was.
func TestPropertyNativeReasoningDefaultsSurviveSettingsMerge(t *testing.T) {
	files := map[string]string{"claude": "claude/settings.json", "codex": "codex/config.toml", "pi": "pi/settings.json"}
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		agent := proptest.Pick(r, "claude", "codex", "pi")
		level := func() any { return proptest.Pick[any](r, "low", "medium", "high", "max", true, false) }
		build := func() map[string]any {
			cfg := map[string]any{"model": proptest.Word(r, 8), "theme": proptest.Word(r, 6)}
			switch agent {
			case "codex":
				if r.Intn(2) == 0 {
					cfg["model_reasoning_effort"] = proptest.Pick(r, "low", "medium", "high")
				}
			case "pi":
				if r.Intn(2) == 0 {
					cfg["defaultThinkingLevel"] = proptest.Pick(r, "off", "low", "high")
				}
			case "claude":
				if r.Intn(2) == 0 {
					cfg["effortLevel"] = level()
				}
				if r.Intn(2) == 0 {
					cfg["alwaysThinkingEnabled"] = r.Intn(2) == 0
				}
				env := map[string]any{"OTHER_" + proptest.Word(r, 4): proptest.Word(r, 6)}
				if r.Intn(2) == 0 {
					env["MAX_THINKING_TOKENS"] = proptest.Word(r, 5)
				}
				cfg["env"] = env
				settings := map[string]any{}
				for range r.Intn(3) {
					entry := map[string]any{"note": proptest.Word(r, 6)}
					if r.Intn(2) == 0 {
						entry["effortLevel"] = level()
					}
					settings[proptest.Pick(r, "opus", "sonnet", "haiku")] = entry
				}
				cfg["modelSettings"] = settings
			}
			return cfg
		}
		encode := func(cfg map[string]any) []byte {
			data, err := json.Marshal(cfg)
			if agent == "codex" {
				data, err = toml.Marshal(cfg)
			}
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		cloud, local := build(), build()
		out, err := syncNativeReasoning(files[agent], encode(cloud), encode(local))
		if err != nil {
			t.Fatal(err)
		}
		merged := map[string]any{}
		if agent == "codex" {
			err = toml.Unmarshal(out, &merged)
		} else {
			err = json.Unmarshal(out, &merged)
		}
		if err != nil {
			t.Fatalf("%s merged into unreadable %q: %v", files[agent], out, err)
		}
		fromMac := map[string][][]string{
			"codex":  {{"model_reasoning_effort"}},
			"pi":     {{"defaultThinkingLevel"}},
			"claude": {{"effortLevel"}, {"alwaysThinkingEnabled"}, {"env", "MAX_THINKING_TOKENS"}},
		}[agent]
		fromCloud := [][]string{{"model"}, {"theme"}}
		if agent == "claude" {
			for key := range cloud["env"].(map[string]any) {
				if key != "MAX_THINKING_TOKENS" {
					fromCloud = append(fromCloud, []string{"env", key})
				}
			}
			for _, model := range []string{"opus", "sonnet", "haiku"} {
				fromMac = append(fromMac, []string{"modelSettings", model, "effortLevel"})
				fromCloud = append(fromCloud, []string{"modelSettings", model, "note"})
			}
		}
		for _, check := range []struct {
			source map[string]any
			paths  [][]string
		}{{local, fromMac}, {cloud, fromCloud}} {
			for _, path := range check.paths {
				got, gotOK := settingAt(merged, path)
				want, wantOK := settingAt(check.source, path)
				if gotOK != wantOK || got != want {
					t.Fatalf("%s %v is %v (set %v), want %v (set %v): %s", files[agent], path, got, gotOK, want, wantOK, out)
				}
			}
		}
	})
}

func settingAt(cfg map[string]any, path []string) (any, bool) {
	for _, key := range path[:len(path)-1] {
		cfg, _ = cfg[key].(map[string]any)
	}
	value, ok := cfg[path[len(path)-1]]
	return value, ok
}
