package cloudops

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/runtime"
	"fennec/internal/setup"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type syncedCatalogTransport struct {
	testing *testing.T
	home    string
}

func (transport syncedCatalogTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	data, err := os.ReadFile(filepath.Join(transport.home, ".config/magpie/providers.json"))
	if err != nil || !strings.Contains(string(data), "k3.1-pro") {
		transport.testing.Fatal("model checked before the local catalog reached the cloud", err)
	}
	if request.Method != "GET" || request.URL.String() != "http://127.0.0.1:3425/v1/models" {
		transport.testing.Fatalf("unexpected request: %s %s", request.Method, request.URL)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"kimi-code/k3.1-pro"}]}`)), Request: request}, nil
}

func TestModelSwitchSyncsCatalogBeforeVerification(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("KIMI_CODE_HOME", "")
	t.Setenv("PATH", t.TempDir())
	dir := filepath.Join(home, ".kimi-code")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	config := `default_model = 'magpie/vendor/old'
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
`
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	previous := http.DefaultTransport
	http.DefaultTransport = syncedCatalogTransport{testing: t, home: home}
	t.Cleanup(func() { http.DefaultTransport = previous })
	operation := Operation{
		Kind:              "reconcile_routes",
		Routes:            []setup.AgentRoute{{Agent: "kimi", Model: "kimi-code/k3.1-pro"}},
		MagpieCredentials: map[string]string{"providers.json": base64.StdEncoding.EncodeToString([]byte(`{"providers":[{"id":"kimi-code","key":"fixture-secret","models":["k3.1-pro"]}]}`))},
	}
	raw, err := Operate(context.Background(), &runtime.LocalRuntime{Home: home}, operation)
	var results []setup.RouteResult
	if err != nil || json.Unmarshal(raw, &results) != nil || len(results) != 1 || results[0].Status != "configured" {
		t.Fatalf("model switch: %s, %v", raw, err)
	}
	if strings.Contains(string(raw), "fixture-secret") {
		t.Fatal("response disclosed credentials")
	}
	operation.MagpieCredentials = map[string]string{"../outside": base64.StdEncoding.EncodeToString([]byte(`{}`))}
	if _, err := Operate(context.Background(), &runtime.LocalRuntime{Home: home}, operation); err == nil {
		t.Fatal("accepted an unsupported credential file")
	}
}
