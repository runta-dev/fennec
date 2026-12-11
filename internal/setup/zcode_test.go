package setup

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type zcodeCatalogTransport struct{ testing *testing.T }

const zcodeSelectionFixture = `{"schemaVersion":1,"config":{
"defaultModelSelection":{"providerId":"magpie","modelId":"zai/glm-5.4"},
"providerConfigRules":{"providerRules":[{"providerId":"native","enabled":true},{"providerId":"magpie","enabled":true,"config":{"api":{"baseUrl":"http://127.0.0.1:3425"},"personalModelIds":["group/never-stuck","zai/glm-5.4","vendor/other"]}}]},
"modelConfigRules":{"manualProviderModelRules":[{"modelId":"keep"}],"providerModelRules":[
{"providerId":"magpie","modelId":"group/never-stuck","config":{"optionSpecs":{"reasoningLevel":{"values":["low","ultra"]}}}},
{"providerId":"magpie","modelId":"zai/glm-5.4","config":{"optionSpecs":{"reasoningLevel":{"values":["low","high","max"]}}}},
{"providerId":"magpie","modelId":"vendor/other","config":{"optionSpecs":{"reasoningLevel":{"values":["off"]}}}}
]}}}`

func (transport zcodeCatalogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method != "GET" || request.URL.String() != "http://127.0.0.1:3425/v1/models" {
		transport.testing.Fatalf("unexpected request: %s %s", request.Method, request.URL)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"vendor/other"},{"id":"zai/glm-5.4"}]}`)), Request: request}, nil
}

func TestZCodeFirstPreparationAndToggleReadback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	t.Setenv("PATH", filepath.Join(home, "bin"))
	previous := http.DefaultTransport
	http.DefaultTransport = zcodeCatalogTransport{testing: t}
	t.Cleanup(func() { http.DefaultTransport = previous })
	nativeFixture(t, home, ".zcode/v2/provider_config.json", `{"schemaVersion":1,"config":{"defaultModelSelection":{"providerId":"native","modelId":"own"}}}`)
	script := "#!/bin/sh\n[ \"$*\" = 'zcode provider magpie' ] || exit 1\n/bin/cat > \"$HOME/.zcode/v2/provider_config.json\" <<'JSON'\n" + zcodeSelectionFixture + "\nJSON\n"
	nativeFixture(t, home, "bin/magpie", script)
	if err := os.Chmod(filepath.Join(home, "bin/magpie"), 0700); err != nil {
		t.Fatal(err)
	}
	routes := []AgentRoute{{Agent: "zcode", Problem: "model_selection_required"}}
	if err := PrepareZCodeRoutes(context.Background(), home, routes); err != nil {
		t.Fatal(err)
	}
	if routes[0].Model != "zai/glm-5.4" || routes[0].Problem != "" {
		t.Fatal(routes)
	}
	for _, model := range []string{"vendor/other", "zai/glm-5.4"} {
		if err := ConfigureZCodeMagpie(context.Background(), home, model); err != nil {
			t.Fatal(err)
		}
		if got, ok := readZCodeMagpieModel(home); !ok || got != model {
			t.Fatal(got, ok)
		}
		_, _, config, _ := zcodeConfig(home)
		selection := config["defaultModelSelection"].(map[string]any)
		options := selection["options"].(map[string]any)
		expected := "max"
		if model == "vendor/other" {
			expected = "off"
		}
		if options["reasoningLevel"] != expected {
			t.Fatalf("ZCode would reject the selected model: %v", selection)
		}
		for _, native := range []bool{true, false} {
			if err := ConfigureAgentMode(home, native); err != nil || NativeAgent(home, "zcode") != native {
				t.Fatal("cloud mode did not switch", err)
			}
		}
	}
	backup, err := os.ReadFile(filepath.Join(home, ".local/fennec/zcode-native-provider.json"))
	if err != nil || !strings.Contains(string(backup), `"modelId":"own"`) {
		t.Fatal("native selection was not preserved", err)
	}
}

func TestZCodeProviderSelectionPreservesNativeRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	nativeFixture(t, home, ".zcode/v2/provider_config.json", strings.Replace(zcodeSelectionFixture, `"providerId":"magpie","modelId":"zai/glm-5.4"`, `"providerId":"native","modelId":"own"`, 1))
	if _, ok := readZCodeMagpieModel(home); ok {
		t.Fatal("native model reported as Magpie")
	}
	if err := writeZCodeModel(home, "zai/glm-5.4"); err != nil {
		t.Fatal(err)
	}
	if model, ok := readZCodeMagpieModel(home); !ok || model != "zai/glm-5.4" {
		t.Fatal(model, ok)
	}
	if err := writeZCodeModel(home, "unknown/model"); err == nil {
		t.Fatal("accepted a model absent from injected provider")
	}
	raw, _ := os.ReadFile(filepath.Join(home, ".zcode/v2/provider_config.json"))
	if !strings.Contains(string(raw), `"keep"`) || !strings.Contains(string(raw), `"native"`) {
		t.Fatal("native settings lost")
	}
	state, err := zcodeModelState(home)
	if err != nil || len(state.Models) != 4 || state.Model != "zai/glm-5.4" {
		t.Fatal(state, err)
	}
}

func TestZCodeSelectionRequiresSupportedReasoning(t *testing.T) {
	for _, reasoning := range []string{"", "ultra", "high"} {
		t.Run(reasoning, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("ZCODE_DATA_BASE_DIR", "")
			fixture := zcodeSelectionFixture
			if reasoning != "" {
				fixture = strings.Replace(fixture, `"modelId":"zai/glm-5.4"}`, `"modelId":"zai/glm-5.4","options":{"reasoningLevel":"`+reasoning+`"}}`, 1)
			}
			nativeFixture(t, home, ".zcode/v2/provider_config.json", fixture)
			if model, ready := readZCodeMagpieModel(home); model != "zai/glm-5.4" || ready != (reasoning == "high") {
				t.Fatalf("incomplete selections must not report configured: %q %v", model, ready)
			}
			if err := writeZCodeModel(home, "zai/glm-5.4"); err != nil {
				t.Fatal(err)
			}
			_, _, config, _ := zcodeConfig(home)
			selection := config["defaultModelSelection"].(map[string]any)
			options := selection["options"].(map[string]any)
			expected := "max"
			if reasoning == "high" {
				expected = reasoning
			}
			if options["reasoningLevel"] != expected {
				t.Fatalf("unsupported reasoning must be repaired and valid reasoning preserved: %v", selection)
			}
			if model, ready := readZCodeMagpieModel(home); model != "zai/glm-5.4" || !ready {
				t.Fatal(model, ready)
			}
		})
	}
}

func TestZCodeCloudReconcileRepairsIncompleteSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	previous := http.DefaultTransport
	http.DefaultTransport = zcodeCatalogTransport{testing: t}
	t.Cleanup(func() { http.DefaultTransport = previous })
	nativeFixture(t, home, ".zcode/v2/provider_config.json", zcodeSelectionFixture)
	results, err := ReconcileLocalRoutes(context.Background(), home, []AgentRoute{{Agent: "zcode", Model: "zai/glm-5.4"}})
	if err != nil || len(results) != 1 || results[0].Status != "configured" {
		t.Fatal(results, err)
	}
	if model, ready := readZCodeMagpieModel(home); model != "zai/glm-5.4" || !ready {
		t.Fatal("cloud reconciliation skipped the incomplete selection", model, ready)
	}
}

func TestZCodeLaunchRepairsSavedSelectionWithoutChangingModel(t *testing.T) {
	previous := http.DefaultTransport
	http.DefaultTransport = zcodeCatalogTransport{testing: t}
	t.Cleanup(func() { http.DefaultTransport = previous })
	for _, location := range []string{"local", "cloud"} {
		t.Run(location, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("ZCODE_DATA_BASE_DIR", "")
			fixture := strings.Replace(zcodeSelectionFixture, `"providerId":"magpie","modelId":"zai/glm-5.4"`, `"providerId":"magpie","modelId":"vendor/other"`, 1)
			nativeFixture(t, home, ".zcode/v2/provider_config.json", fixture)
			launch := ZCodeLocalEnvironment
			if location == "cloud" {
				launch = ZCodeGatewayEnvironment
			}
			if _, err := launch(home); err != nil {
				t.Fatal(err)
			}
			if model, ready := readZCodeMagpieModel(home); model != "vendor/other" || !ready {
				t.Fatal("launch must retain the chosen model when repairing reasoning", model, ready)
			}
		})
	}
}

func TestZCodeRejectsModelWithoutReasoningMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	fixture := strings.ReplaceAll(zcodeSelectionFixture, `"reasoningLevel"`, `"unknown"`)
	nativeFixture(t, home, ".zcode/v2/provider_config.json", fixture)
	if err := writeZCodeModel(home, "zai/glm-5.4"); err == nil {
		t.Fatal("must not write a selection ZCode would silently discard")
	}
	raw, _ := os.ReadFile(filepath.Join(home, ".zcode/v2/provider_config.json"))
	if string(raw) != fixture {
		t.Fatal("failed model change modified the existing configuration")
	}
}

func TestZCodeMagpieUsesProviderCommand(t *testing.T) {
	script, err := GatewayRouteScript(GatewayRoute{Provider: "zai", Model: "glm-5.4", Agents: []string{"zcode"}})
	if err != nil || !strings.Contains(script, "configure-zcode-magpie") || strings.Contains(script, "'zcode' model") {
		t.Fatal(script, err)
	}
	script, err = EnsureAgentScript(Agent{ID: "zcode", Version: "latest"})
	if err != nil || strings.Contains(script, "npm install -g zcode") || !strings.Contains(script, "zai-org/ZCode.git") {
		t.Fatal(script, err)
	}
}

func TestZCodeGatewayCredentialsAreIsolated(t *testing.T) {
	home := t.TempDir()
	values, err := ZCodeGatewayEnvironment(home)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ZCodeGatewayEnvironment(home)
	if err != nil || strings.Join(values, "\n") != strings.Join(again, "\n") {
		t.Fatal(again, err)
	}
	if strings.Contains(strings.Join(values, "\n"), "ZCODE_DATA_BASE_DIR=") {
		t.Fatal("gateway changed provider data root")
	}
	path := strings.TrimPrefix(values[0], "ZCODE_CREDENTIAL_SECRET_FILE=")
	secret, err := os.ReadFile(path)
	if err != nil || len(secret) != 64 {
		t.Fatal("missing private encryption key", err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("encryption key is not private")
	}
	if msg := ZCodeQuotaMessage(`[1113][Insufficient balance or no resource package.]`); !strings.Contains(msg, "Coding Plan") {
		t.Fatal(msg)
	}
	if msg := ZCodeQuotaMessage(`HTTP 429 temporary request limit`); msg != "" {
		t.Fatal("misclassified rate limit")
	}
	raw, _ := json.Marshal(NativeLogin{ID: strings.Repeat("a", 32), Agent: "zcode"})
	var plan NativeLogin
	_ = json.Unmarshal(raw, &plan)
	if err := plan.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestZCodeLocalModeSwitchUsesIndependentCredentials(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	nativeFixture(t, home, ".local/fennec/zcode-native-provider.json", `{"schemaVersion":1,"config":{"defaultModelSelection":{"providerId":"native","modelId":"own"}}}`)
	for _, prefs := range []string{
		`{"magpie":true}`,
		`{"magpie":true,"magpie_off_agents":["zcode"]}`,
		`{"magpie":false}`,
		`{"magpie":true}`,
	} {
		nativeFixture(t, home, ".config/fennec/settings.json", prefs)
		values, err := ZCodeLocalEnvironment(home)
		if err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(values, "\n")
		if prefs == `{"magpie":true}` {
			if !strings.Contains(joined, "ZCODE_CREDENTIALS_FILE=") || strings.Contains(joined, "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE=") {
				t.Fatal("Magpie must use its own credentials and active provider", values)
			}
		} else if !strings.Contains(joined, "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE=") || strings.Contains(joined, "ZCODE_CREDENTIALS_FILE=") {
			t.Fatal("native mode must use the original credentials and saved provider", values)
		}
	}
}

// FEN-1182: the gateway on :3425 lists models, but ZCode's Magpie provider
// stays empty (an isolated HOME whose own Magpie has no accounts). ZCode's
// route needs a model; preparation of every other agent goes on.
func TestZCodeUnreadyProviderIsRouteProblem(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	t.Setenv("PATH", filepath.Join(home, "bin"))
	previous := http.DefaultTransport
	http.DefaultTransport = zcodeCatalogTransport{testing: t}
	t.Cleanup(func() { http.DefaultTransport = previous })
	nativeFixture(t, home, ".zcode/v2/provider_config.json", `{"schemaVersion":1,"config":{"defaultModelSelection":{"providerId":"native","modelId":"own"}}}`)
	nativeFixture(t, home, "bin/magpie", "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(filepath.Join(home, "bin/magpie"), 0700); err != nil {
		t.Fatal(err)
	}
	routes := []AgentRoute{{Agent: "codex", Model: "codex/gpt-6"}, {Agent: "zcode"}}
	if err := PrepareZCodeRoutes(context.Background(), home, routes); err != nil {
		t.Fatalf("ZCode stopped the whole preparation: %v", err)
	}
	if routes[1].Problem != "model_selection_required" || routes[1].Model != "" {
		t.Fatal(routes[1])
	}
	if routes[0].Model != "codex/gpt-6" || routes[0].Problem != "" {
		t.Fatal(routes[0])
	}
}
