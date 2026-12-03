package setup

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

const kimiSwitchFixture = `default_model = 'magpie/vendor/old'
default_thinking = true
[providers.magpie]
type = 'kimi'
base_url = 'http://127.0.0.1:3425/v1'
api_key = 'fixture'
[models.'magpie/vendor/old']
provider = 'magpie'
model = 'vendor/old'
[models.'magpie/kimi-code/k3.1-pro']
provider = 'magpie'
model = 'kimi-code/k3.1-pro'
max_context_size = 1048576
capabilities = ['thinking', 'image_in', 'tool_use']
[models.'kimi-code/k3.1-pro']
provider = 'native'
model = 'k3.1-pro'
[providers.native]
base_url = 'https://example.invalid/v1'
api_key = 'native-fixture'
`

type kimiCatalogTransport struct{ testing *testing.T }

func (transport kimiCatalogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method != "GET" || request.URL.String() != "http://127.0.0.1:3425/v1/models" {
		transport.testing.Fatalf("unexpected request: %s %s", request.Method, request.URL)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"kimi-code/k3.1-pro"},{"id":"vendor/old"}]}`)), Request: request}, nil
}

func TestKimiModelSwitchReconcilesWithoutCLI(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KIMI_CODE_HOME", "")
	t.Setenv("PATH", t.TempDir())
	nativeFixture(t, home, ".kimi-code/config.toml", kimiSwitchFixture)
	previousTransport := http.DefaultTransport
	http.DefaultTransport = kimiCatalogTransport{testing: t}
	t.Cleanup(func() { http.DefaultTransport = previousTransport })
	var original map[string]any
	if err := toml.Unmarshal([]byte(kimiSwitchFixture), &original); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"kimi-code/k3.1-pro", "kimi-code/k3.1-pro", "vendor/old"} {
		results, err := ReconcileLocalRoutes(context.Background(), home, []AgentRoute{{Agent: "kimi", Model: model}})
		if err != nil || len(results) != 1 || results[0].Status != "configured" {
			t.Fatalf("reconcile %s: %+v, %v", model, results, err)
		}
		data, err := os.ReadFile(filepath.Join(home, ".kimi-code/config.toml"))
		var actual map[string]any
		if err != nil || toml.Unmarshal(data, &actual) != nil {
			t.Fatal("cannot read updated configuration", err)
		}
		original["default_model"] = "magpie/" + model
		if !reflect.DeepEqual(actual, original) {
			t.Fatal("switch changed model capabilities, credentials or unrelated settings")
		}
	}
	results, err := ReconcileLocalRoutes(context.Background(), home, []AgentRoute{{Agent: "kimi", Model: "vendor/missing"}})
	if err != nil || len(results) != 1 || results[0].Status != "model_unavailable" {
		t.Fatalf("missing model: %+v, %v", results, err)
	}
	if model, ok := readConfiguredMagpieModel(home, "kimi"); !ok || model != "vendor/old" {
		t.Fatal("unavailable model replaced the working model")
	}
}

func TestKimiModelSwitchRequiresGatewayTable(t *testing.T) {
	t.Setenv("KIMI_CODE_HOME", "")
	for _, change := range []struct{ name, old, replacement string }{
		{"missing", "[models.'magpie/kimi-code/k3.1-pro']", "[models.'magpie/other/model']"},
		{"native", "model = 'kimi-code/k3.1-pro'", "model = 'k3.1-pro'"},
		{"remote", "http://127.0.0.1:3425/v1", "https://example.invalid/v1"},
		{"credentials", "api_key = 'fixture'", "api_key = ''"},
	} {
		t.Run(change.name, func(t *testing.T) {
			home := t.TempDir()
			fixture := strings.ReplaceAll(kimiSwitchFixture, change.old, change.replacement)
			nativeFixture(t, home, ".kimi-code/config.toml", fixture)
			if handled, err := writeConfiguredKimiModel(home, "kimi-code/k3.1-pro"); handled || err != nil {
				t.Fatalf("invalid table accepted: %v %v", handled, err)
			}
			data, _ := os.ReadFile(filepath.Join(home, ".kimi-code/config.toml"))
			if string(data) != fixture {
				t.Fatal("fallback changed configuration")
			}
		})
	}
}

func TestKimiNativeModelDoesNotConfirmMagpieRoute(t *testing.T) {
	home := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", "")
	nativeFixture(t, home, ".kimi-code/config.toml", strings.Replace(kimiSwitchFixture, "default_model = 'magpie/vendor/old'", "default_model = 'kimi-code/k3.1-pro'", 1))
	if output, err := readModelWithLock(context.Background(), home, "kimi"); err == nil {
		t.Fatalf("native route was confirmed: %s", output)
	}
}

func TestKimiFallbackSelectsMagpieDespiteNativeNameCollision(t *testing.T) {
	home := t.TempDir()
	nativeFixture(t, home, ".local/bin/magpie", "#!/bin/sh\nif [ $# -eq 2 ]; then echo 'Kimi Code model kimi-code/k3.1-pro'; else printf '%s' \"$3\" > \"$HOME/selected\"; fi\n")
	if err := os.Chmod(filepath.Join(home, ".local/bin/magpie"), 0700); err != nil {
		t.Fatal(err)
	}
	script, err := gatewayRouteScript(GatewayRoute{Provider: "kimi-code", Model: "k3.1-pro", Agents: []string{"kimi"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("sh", "-s")
	command.Env = append(os.Environ(), "HOME="+home)
	command.Stdin = strings.NewReader(script)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("fallback failed: %v %s", err, output)
	}
	selected, err := os.ReadFile(filepath.Join(home, "selected"))
	if err != nil || string(selected) != "magpie/kimi-code/k3.1-pro" {
		t.Fatalf("wrong route: %q, %v", selected, err)
	}
}
