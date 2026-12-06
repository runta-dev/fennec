package setup

import (
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// Writing any catalog model that has reasoning options saves a selection
// ZCode accepts: it reads back as configured, with a reasoning level the model
// offers, keeping the current level when it is still valid.
func TestPropertyZCodeWrittenSelectionReadsBackConfigured(t *testing.T) {
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	levelPool := []string{"off", "low", "medium", "high", "max", "ultra"}
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		models := []string{}
		for i := 0; i < 1+r.Intn(4); i++ {
			models = append(models, proptest.Word(r, 6)+"/"+proptest.Word(r, 8))
		}
		levels := map[string][]string{}
		var rules []any
		for _, model := range models {
			if r.Intn(4) == 0 {
				continue
			}
			var values []any
			for _, level := range levelPool {
				if r.Intn(2) == 0 {
					values = append(values, level)
					levels[model] = append(levels[model], level)
				}
			}
			if len(values) == 0 {
				values = append(values, "low")
				levels[model] = []string{"low"}
			}
			rules = append(rules, map[string]any{"providerId": "magpie", "modelId": model, "config": map[string]any{"optionSpecs": map[string]any{"reasoningLevel": map[string]any{"values": values}}}})
		}
		model := proptest.Pick(r, models...)
		selection := map[string]any{"providerId": proptest.Pick(r, "magpie", "native"), "modelId": proptest.Pick(r, model, models[0], "other/model")}
		if r.Intn(2) == 0 {
			selection["options"] = map[string]any{"reasoningLevel": proptest.Pick(r, levelPool...)}
		}
		personal := make([]any, len(models))
		for i, m := range models {
			personal[i] = m
		}
		doc := map[string]any{"schemaVersion": 1, "config": map[string]any{
			"defaultModelSelection": selection,
			"providerConfigRules":   map[string]any{"providerRules": []any{map[string]any{"providerId": "magpie", "enabled": true, "config": map[string]any{"api": map[string]any{"baseUrl": "http://127.0.0.1:3425"}, "personalModelIds": personal}}}},
			"modelConfigRules":      map[string]any{"providerModelRules": rules},
			"keep":                  proptest.Word(r, 10),
		}}
		raw, _ := json.Marshal(doc)
		path := filepath.Join(home, ".zcode/v2/provider_config.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		err := writeZCodeModel(home, model)
		if len(levels[model]) == 0 {
			if err == nil {
				t.Fatalf("model %s without reasoning options accepted", model)
			}
			return
		}
		if err != nil {
			t.Fatalf("write %s: %v", model, err)
		}
		if got, ready := readZCodeMagpieModel(home); got != model || !ready {
			t.Fatalf("selection of %s reads back as %q ready=%v", model, got, ready)
		}
		var saved struct{ Config map[string]any }
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &saved) != nil {
			t.Fatalf("saved selection unreadable: %v %q", err, data)
		}
		config := saved.Config
		written, _ := config["defaultModelSelection"].(map[string]any)
		options, _ := written["options"].(map[string]any)
		level, _ := options["reasoningLevel"].(string)
		if !slices.Contains(levels[model], level) {
			t.Fatalf("level %q not offered by %s (%v)", level, model, levels[model])
		}
		previous, _ := selection["options"].(map[string]any)
		if current, _ := previous["reasoningLevel"].(string); selection["providerId"] == "magpie" && selection["modelId"] == model && slices.Contains(levels[model], current) && level != current {
			t.Fatalf("valid level %q replaced by %q", current, level)
		}
		if config["keep"] != doc["config"].(map[string]any)["keep"] {
			t.Fatal("unrelated settings lost")
		}
	})
}
