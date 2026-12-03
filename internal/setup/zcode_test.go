package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestZCodeProviderSelectionPreservesNativeRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ZCODE_DATA_BASE_DIR", "")
	nativeFixture(t, home, ".zcode/v2/provider_config.json", `{"schemaVersion":1,"config":{"defaultModelSelection":{"providerId":"native","modelId":"own"},"providerConfigRules":{"providerRules":[{"providerId":"native","enabled":true},{"providerId":"magpie","enabled":true,"config":{"api":{"baseUrl":"http://127.0.0.1:3425"},"personalModelIds":["zai/glm-5.3","zai/glm-5.4"]}}]},"modelConfigRules":{"manualProviderModelRules":[{"modelId":"keep"}]}}}`)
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
	if err != nil || len(state.Models) != 3 || state.Model != "zai/glm-5.4" {
		t.Fatal(state, err)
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
