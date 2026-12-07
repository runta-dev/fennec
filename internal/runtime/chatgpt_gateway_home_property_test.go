package runtime

import (
	"bytes"
	"context"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/proptest"

	"github.com/pelletier/go-toml/v2"
)

// ChatGPT's own config takes every routing key from the gateway, keeps its other settings, adds Magpie's catalog only when the gateway names none, and never keeps a Mac-only or missing MCP server, while the gateway loses only Mac-only servers.
func TestPropertyChatGPTConfigTakesRoutingFromGatewayAndDropsDesktopServers(t *testing.T) {
	proptest.Run(t, 150, func(t *testing.T, r *rand.Rand) {
		directory := t.TempDir()
		installed := filepath.Join(directory, "team-mcp")
		os.WriteFile(installed, []byte("#!/bin/sh\n"), 0700)
		desktop := func(command string) bool {
			return strings.HasPrefix(command, "/Applications/ChatGPT.app/") || strings.HasPrefix(command, "/Applications/Codex.app/")
		}
		servers := func() map[string]any {
			result := map[string]any{}
			for count := 1 + r.Intn(4); count > 0; count-- {
				command := proptest.Pick(r, "/Applications/ChatGPT.app/Contents/Resources/node_repl", "/Applications/Codex.app/Contents/Resources/cua_repl", installed, filepath.Join(directory, "missing-mcp"), "npx")
				result[proptest.Word(r, 6)] = map[string]any{"command": command, "enabled": r.Intn(2) == 0}
			}
			return result
		}
		gateway := map[string]any{}
		for _, key := range chatgptRoutingKeys {
			if r.Intn(2) == 0 {
				if key == "model_catalog_json" {
					gateway[key] = proptest.Pick(r, "gateway-"+proptest.Word(r, 5), magpieCatalogName, filepath.Join(directory, magpieCatalogName))
				} else {
					gateway[key] = "gateway-" + proptest.Word(r, 5)
				}
			}
		}
		if r.Intn(3) != 0 {
			gateway["model_providers"] = map[string]any{proptest.Pick(r, "magpie", "magpie", "openai"): map[string]any{"base_url": "http://127.0.0.1:3425/v1"}}
		}
		if r.Intn(2) == 0 {
			gateway["gateway_setting"] = proptest.Word(r, 5)
		}
		if r.Intn(3) != 0 {
			gateway["mcp_servers"] = servers()
		}
		gatewayPath := filepath.Join(directory, "gateway.toml")
		gatewayData, _ := toml.Marshal(gateway)
		os.WriteFile(gatewayPath, gatewayData, 0600)

		path := filepath.Join(directory, "chatgpt.toml")
		own := map[string]any{"approval_policy": proptest.Word(r, 5)}
		for _, key := range chatgptRoutingKeys {
			if r.Intn(3) == 0 {
				own[key] = "stale-" + proptest.Word(r, 5)
			}
		}
		if r.Intn(2) == 0 {
			own["mcp_servers"] = servers()
		}
		existing := proptest.Pick(r, "none", "file", "shared link")
		switch existing {
		case "file":
			data, _ := toml.Marshal(own)
			os.WriteFile(path, data, 0600)
		case "shared link":
			os.Symlink(gatewayPath, path)
		}
		catalogPath := proptest.Pick(r, "", filepath.Join(directory, "magpie-models.json"))
		var catalog func() string
		if r.Intn(4) != 0 {
			catalog = func() string { return catalogPath }
		}
		if err := syncChatGPTConfig(path, gatewayPath, catalog); err != nil {
			t.Fatal(err)
		}

		parse := func(file string) map[string]any {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			parsed := map[string]any{}
			if err := toml.Unmarshal(data, &parsed); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			return parsed
		}
		normalize := func(value map[string]any) map[string]any {
			data, _ := toml.Marshal(value)
			parsed := map[string]any{}
			toml.Unmarshal(data, &parsed)
			return parsed
		}
		filter := func(config map[string]any, drop func(string) bool) map[string]any {
			config = normalize(config)
			if table, ok := config["mcp_servers"].(map[string]any); ok {
				for name, server := range table {
					if command, _ := server.(map[string]any)["command"].(string); drop(command) {
						delete(table, name)
					}
				}
				if len(table) == 0 {
					delete(config, "mcp_servers")
				}
			}
			return config
		}
		wantGateway := filter(gateway, desktop)
		if got := parse(gatewayPath); !reflect.DeepEqual(got, wantGateway) {
			t.Fatalf("gateway file\ngot  %v\nwant %v", got, wantGateway)
		}
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			t.Fatalf("ChatGPT config (was %s) is not its own file: %v", existing, err)
		}
		base := own
		if existing != "file" {
			base = wantGateway
		}
		want := normalize(base)
		for _, key := range chatgptRoutingKeys {
			if value, ok := wantGateway[key]; ok {
				want[key] = value
			} else {
				delete(want, key)
			}
		}
		providers, _ := gateway["model_providers"].(map[string]any)
		namedCatalog, hasNamed := gateway["model_catalog_json"].(string)
		if (!hasNamed || isGatewayMagpieCatalog(gatewayPath, namedCatalog)) && catalog != nil && catalogPath != "" && providers["magpie"] != nil {
			want["model_catalog_json"] = catalogPath
		}
		want = filter(want, func(command string) bool {
			if desktop(command) {
				return true
			}
			_, err := os.Stat(command)
			return filepath.IsAbs(command) && err != nil
		})
		if got := parse(path); !reflect.DeepEqual(got, want) {
			t.Fatalf("ChatGPT config (was %s, catalog %q)\ngot  %v\nwant %v", existing, catalogPath, got, want)
		}
	})
}

// In Magpie mode ChatGPT gets its own CODEX_HOME whose account is the user's synchronized native account, never the gateway's, and preparing it leaves the gateway's credentials alone.
func TestPropertyChatGPTGatewayHomeRunsAsTheUsersOwnAccount(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("PATH", "")
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		os.MkdirAll(filepath.Join(home, ".local/fennec"), 0700)
		os.WriteFile(filepath.Join(home, ".local/fennec/agent-mode.json"), []byte(`{"native":false}`), 0600)
		gateway := filepath.Join(home, ".codex")
		os.MkdirAll(gateway, 0700)
		model := "zai/" + proptest.Word(r, 6)
		os.WriteFile(filepath.Join(gateway, "config.toml"), []byte("model = '"+model+"'\n"), 0600)
		gatewayAuth := `{"account":"gateway-` + proptest.Word(r, 5) + `"}`
		withGatewayAuth := r.Intn(2) == 0
		if withGatewayAuth {
			os.WriteFile(filepath.Join(gateway, "auth.json"), []byte(gatewayAuth), 0600)
		}
		userAuth := `{"account":"user-` + proptest.Word(r, 5) + `"}`
		withUserAuth := r.Intn(3) != 0
		if withUserAuth {
			native := filepath.Join(home, ".local/fennec/native/codex")
			os.MkdirAll(native, 0700)
			os.WriteFile(filepath.Join(native, "auth.json"), []byte(userAuth), 0600)
		}
		for round := 0; round < 1+r.Intn(2); round++ {
			mode, env, codexHome, err := codexAppServerEnvironment(context.Background(), home)
			if err != nil {
				t.Fatal(err)
			}
			if mode != CodexAppServerGateway {
				t.Fatalf("mode %s, want gateway", mode)
			}
			if filepath.Clean(codexHome) == gateway {
				t.Fatalf("ChatGPT shares the gateway home %s", codexHome)
			}
			homes := 0
			for _, entry := range env {
				if strings.HasPrefix(entry, "CODEX_HOME=") {
					homes++
					if entry != "CODEX_HOME="+codexHome {
						t.Fatalf("app-server environment has %s, want %s", entry, codexHome)
					}
				}
			}
			if homes != 1 {
				t.Fatalf("app-server environment sets CODEX_HOME %d times", homes)
			}
			auth, err := os.ReadFile(filepath.Join(codexHome, "auth.json"))
			if withUserAuth && (err != nil || string(auth) != userAuth) {
				t.Fatalf("round %d: ChatGPT account %q (%v), want the user's %s", round, auth, err, userAuth)
			}
			if !withUserAuth && err == nil {
				t.Fatalf("round %d: ChatGPT runs as %s without a synchronized user account", round, auth)
			}
			if config, err := os.ReadFile(filepath.Join(codexHome, "config.toml")); err != nil || !bytes.Contains(config, []byte(model)) {
				t.Fatalf("round %d: ChatGPT config %q does not follow the gateway: %v", round, config, err)
			}
			if data, err := os.ReadFile(filepath.Join(gateway, "auth.json")); withGatewayAuth && (err != nil || string(data) != gatewayAuth) {
				t.Fatalf("round %d: gateway credentials changed to %q (%v)", round, data, err)
			}
		}
	})
}

// ChatGPT's app-server selects Magpie without an OpenAI login exactly when the gateway configuration defines a Magpie provider.
func TestPropertyChatGPTGatewayOverridesFollowMagpieProvider(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		codexHome := t.TempDir()
		var lines []string
		magpie := false
		for count := r.Intn(5); count > 0; count-- {
			line := proptest.Pick(r, "model = 'zai/glm-5.3'", "[model_providers.magpie]", "[model_providers.openai]", "requires_openai_auth = true", "openai_base_url = 'http://127.0.0.1:3425/backend-api/codex'", "[mcp_servers.magpie]")
			magpie = magpie || line == "[model_providers.magpie]"
			lines = append(lines, line)
		}
		if r.Intn(5) != 0 {
			os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(strings.Join(lines, "\n")+"\n"), 0600)
		} else {
			magpie = false
		}
		overrides := gatewayOverrides(codexHome)
		if !magpie {
			if overrides != nil {
				t.Fatalf("config %q: overrides %q without a Magpie provider", lines, overrides)
			}
			return
		}
		options := map[string]bool{}
		for index := 0; index+1 < len(overrides); index += 2 {
			if overrides[index] != "-c" {
				t.Fatalf("overrides %q are not -c pairs", overrides)
			}
			options[overrides[index+1]] = true
		}
		if len(overrides)%2 != 0 || !options[`model_provider="magpie"`] || !options["model_providers.magpie.requires_openai_auth=false"] {
			t.Fatalf("config %q: overrides %q do not select Magpie without an OpenAI login", lines, overrides)
		}
	})
}
