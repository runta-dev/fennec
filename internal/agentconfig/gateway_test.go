package agentconfig

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestGatewayConsumesExistingCatalogAndPreservesMetadata(t *testing.T) {
	files := map[string]string{"kimi/config.toml": base64.StdEncoding.EncodeToString([]byte("[providers.magpie]\nbase_url = 'https://gateway.invalid/v1'\napi_key = 'fixture-key'\n[models.'magpie/vendor/model']\nprovider = 'magpie'\nmodel = 'vendor/model'\nmax_context_size = 123456\n"))}
	config, err := Gateway("kimi", "https://gateway.invalid", "fixture-key", "vendor/model", files)
	if err != nil {
		t.Fatal(err)
	}
	data := string(config.Files[".kimi-code/config.toml"])
	if !strings.Contains(data, "123456") || !strings.Contains(data, "magpie/vendor/model") {
		t.Fatal("gateway adapter rebuilt or lost provider metadata")
	}
	if _, err := Gateway("kimi", "https://gateway.invalid", "fixture-key", "vendor/missing", files); err == nil {
		t.Fatal("invented an unexported model")
	}
	if _, err := Gateway("kimi", "https://other.invalid", "fixture-key", "vendor/model", files); err == nil {
		t.Fatal("accepted configuration for another endpoint")
	}
	files["../outside"] = files["kimi/config.toml"]
	if _, err := Gateway("kimi", "https://gateway.invalid", "fixture-key", "vendor/model", files); err == nil {
		t.Fatal("accepted arbitrary configuration path")
	}
}
