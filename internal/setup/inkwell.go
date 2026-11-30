package setup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// inkwell (github.com/shiqimei/inkwell) reads its model server from
// ~/.inkwell/config.json (an OpenAI-compatible base URL, a model id and a key).
// It has no account of its own, so on the cloud computer it runs through the
// local Magpie gateway, which needs no real key ("magpie", as Pi uses).

// inkwellPreferredModel is the local model inkwell is built for; a gateway model
// whose last path segment matches it (e.g. "jarvis/Inkling-2-Mini-oQ4e-mtp") wins.
const inkwellPreferredModel = "Inkling-2-Mini-oQ4e-mtp"

type inkwellConfig struct {
	BaseURL string `json:"baseUrl,omitempty"`
	Model   string `json:"model,omitempty"`
	APIKey  string `json:"apiKey,omitempty"`
}

func inkwellConfigPath(home string) string {
	return filepath.Join(resolveAgentConfigDir(home, "INKWELL_HOME", ".inkwell"), "config.json")
}

// inkwellReady reports whether an inkwell session can start: its config already
// names a server, or Magpie serves agents here and the launch will point it at
// the gateway (PrepareInkwell).
func inkwellReady(home string) bool {
	if _, err := os.Stat(inkwellConfigPath(home)); err == nil {
		return true
	}
	return !NativeAgentMode(home)
}

// PrepareInkwell writes inkwell's config when there is none, pointing it at the
// Magpie gateway with the gateway's local model. An existing config is the
// user's and is left as it is.
func PrepareInkwell(ctx context.Context, home string) error {
	path := inkwellConfigPath(home)
	if _, err := os.Stat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
		return err
	}
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	models, err := LocalGatewayModels(check)
	cancel()
	if err != nil || len(models) == 0 {
		// Without the gateway there is nothing to write; inkwell starts with its
		// defaults and says which server it could not reach.
		return nil
	}
	data, err := json.MarshalIndent(inkwellConfig{
		BaseURL: "http://127.0.0.1:3425/v1",
		Model:   pickInkwellModel(models),
		APIKey:  "magpie",
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeAtomicAgentFile(path, append(data, '\n'))
}

// pickInkwellModel prefers inkwell's own local model, then any Inkling model,
// then the gateway's first model.
func pickInkwellModel(models []string) string {
	for _, id := range models {
		if id == inkwellPreferredModel || strings.HasSuffix(id, "/"+inkwellPreferredModel) {
			return id
		}
	}
	for _, id := range models {
		if strings.Contains(strings.ToLower(id), "inkling") {
			return id
		}
	}
	return models[0]
}
