package cli

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fennec/internal/control"
	"fennec/internal/setup"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeImportFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func isolateImportTestEnv(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	for _, key := range []string{
		"XDG_DATA_HOME", "XDG_CONFIG_HOME", "OPENCODE_CONFIG_DIR", "PI_CODING_AGENT_DIR",
		"CODEX_HOME", "CURSOR_CONFIG_DIR", "AGENT_CLI_CREDENTIAL_STORE",
		"CURSOR_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY",
		"OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENROUTER_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY",
		"SHELL",
	} {
		t.Setenv(key, "")
	}
}

func decodeBase64JSON(t *testing.T, encoded string, dst any) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("base64 decode failed: %v", err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		t.Fatalf("json unmarshal failed: %v (raw=%s)", err, string(raw))
	}
}

func TestOpenCodeToMagpieFiles(t *testing.T) {
	home := t.TempDir()
	isolateImportTestEnv(t, home)
	writeImportFixture(t, filepath.Join(home, ".local/share/opencode/auth.json"), `{
		"anthropic": {"type": "oauth", "access": "ant-access", "refresh": "ant-refresh", "expires": 4102444800000},
		"openai": {"type": "api", "key": "sk-openai-fixture"},
		"custom": {"type": "api", "key": "sk-custom-fixture"}
	}`)
	writeImportFixture(t, filepath.Join(home, ".config/opencode/opencode.json"), `{
		"model": "anthropic/claude-sonnet-4-5",
		"provider": {
			"custom": {
				"name": "My Relay",
				"npm": "@ai-sdk/openai-compatible",
				"options": {"baseURL": "https://relay.example.com/v1"},
				"models": {"relay-1": {"name": "Relay 1"}}
			}
		}
	}`)

	source, err := setup.GatherNativeAccounts(context.Background(), home, []string{"opencode"})
	if err != nil {
		t.Fatalf("GatherNativeAccounts: %v", err)
	}
	files := nativeAgentToMagpieFiles("opencode", source)
	if len(files) != 2 {
		t.Fatalf("expected logins.json and providers.json, got %d files: %v", len(files), files)
	}

	var logins []struct {
		Agent string         `json:"agent"`
		ID    string         `json:"id"`
		On    bool           `json:"on"`
		Auth  map[string]any `json:"auth"`
	}
	decodeBase64JSON(t, files["logins.json"], &logins)
	if len(logins) != 1 || logins[0].Agent != "claude" || !logins[0].On {
		t.Fatalf("unexpected logins: %+v", logins)
	}
	oauth, _ := logins[0].Auth["claudeAiOauth"].(map[string]any)
	if oauth["accessToken"] != "ant-access" || oauth["refreshToken"] != "ant-refresh" {
		t.Fatalf("unexpected claudeAiOauth: %+v", oauth)
	}

	var doc struct {
		Providers []map[string]any `json:"providers"`
	}
	decodeBase64JSON(t, files["providers.json"], &doc)
	if len(doc.Providers) != 2 {
		t.Fatalf("expected 2 api providers, got %+v", doc.Providers)
	}
	byID := map[string]map[string]any{}
	for _, p := range doc.Providers {
		byID[importString(p["id"])] = p
	}
	if byID["openai"]["key"] != "sk-openai-fixture" || byID["openai"]["chat"] != "https://api.openai.com/v1" {
		t.Fatalf("unexpected openai provider: %+v", byID["openai"])
	}
	if byID["custom"]["key"] != "sk-custom-fixture" || byID["custom"]["chat"] != "https://relay.example.com/v1" {
		t.Fatalf("unexpected custom provider: %+v", byID["custom"])
	}

	route, err := confirmedAgentRoute(home, "fixture-user", "opencode", []string{"anthropic"}, source)
	if err != nil {
		t.Fatalf("confirmedAgentRoute: %v", err)
	}
	if route.Model != "claude/claude-sonnet-4-5" || route.Problem != "" {
		t.Fatalf("unexpected route: %+v", route)
	}
}

func TestPiToMagpieFiles(t *testing.T) {
	home := t.TempDir()
	isolateImportTestEnv(t, home)
	writeImportFixture(t, filepath.Join(home, ".pi/agent/auth.json"), `{
		"openai-codex": {"type": "oauth", "access": "codex-access", "refresh": "codex-refresh", "accountId": "acct-1"},
		"anthropic": {"type": "api_key", "key": "sk-ant-fixture"},
		"magpie": {"key": "ignore-gateway-key"}
	}`)
	writeImportFixture(t, filepath.Join(home, ".pi/agent/settings.json"), `{"defaultProvider":"openai-codex","defaultModel":"gpt-5.4"}`)
	writeImportFixture(t, filepath.Join(home, ".pi/agent/models.json"), `{
		"providers": {
			"relay": {
				"baseUrl": "https://pi-relay.example.com/v1",
				"apiKey": "sk-relay-fixture",
				"api": "openai-completions",
				"models": [{"id": "relay-model"}]
			}
		}
	}`)

	source, err := setup.GatherNativeAccounts(context.Background(), home, []string{"pi"})
	if err != nil {
		t.Fatalf("GatherNativeAccounts: %v", err)
	}
	files := nativeAgentToMagpieFiles("pi", source)
	if len(files) != 2 {
		t.Fatalf("expected logins.json and providers.json, got %d files", len(files))
	}

	var logins []struct {
		Agent string         `json:"agent"`
		Auth  map[string]any `json:"auth"`
	}
	decodeBase64JSON(t, files["logins.json"], &logins)
	if len(logins) != 1 || logins[0].Agent != "codex" {
		t.Fatalf("unexpected pi logins: %+v", logins)
	}
	tokens, _ := logins[0].Auth["tokens"].(map[string]any)
	if tokens["access_token"] != "codex-access" || tokens["refresh_token"] != "codex-refresh" || tokens["account_id"] != "acct-1" {
		t.Fatalf("unexpected codex tokens: %+v", tokens)
	}

	var doc struct {
		Providers []map[string]any `json:"providers"`
	}
	decodeBase64JSON(t, files["providers.json"], &doc)
	if len(doc.Providers) != 2 {
		t.Fatalf("expected 2 pi api providers (magpie excluded), got %+v", doc.Providers)
	}

	route, err := confirmedAgentRoute(home, "fixture-user", "pi", []string{"openai"}, source)
	if err != nil {
		t.Fatalf("confirmedAgentRoute: %v", err)
	}
	if route.Model != "codex/gpt-5.4" || route.Problem != "" {
		t.Fatalf("unexpected pi route: %+v", route)
	}
}

func TestImportAgentProviderOnDemand(t *testing.T) {
	tests := []struct {
		name          string
		agent         string
		files         map[string]string
		wantNil       bool
		wantFaultCode string
		wantErrSubstr string
		wantAllowed   []string
	}{
		{
			name:  "opencode signed in oauth with configured model",
			agent: "opencode",
			files: map[string]string{
				".local/share/opencode/auth.json": `{"anthropic":{"type":"oauth","access":"fixture-access","refresh":"fixture-refresh","expires":4102444800000}}`,
				".config/opencode/opencode.json":  `{"model":"anthropic/claude-sonnet-4-5"}`,
			},
			wantErrSubstr: "cloud provider import unavailable",
			wantAllowed:   []string{"anthropic"},
		},
		{
			name:  "opencode signed in oauth without model config",
			agent: "opencode",
			files: map[string]string{
				".local/share/opencode/auth.json": `{"anthropic":{"type":"oauth","access":"fixture-access","refresh":"fixture-refresh","expires":4102444800000}}`,
			},
			wantErrSubstr: "cloud provider import unavailable",
			wantAllowed:   []string{"anthropic"},
		},
		{
			name:  "opencode signed in api key only",
			agent: "opencode",
			files: map[string]string{
				".local/share/opencode/auth.json": `{"openai":{"type":"api","key":"sk-fixture"}}`,
			},
			wantErrSubstr: "cloud provider import unavailable",
			wantAllowed:   []string{"openai"},
		},
		{
			name:          "opencode not signed in",
			agent:         "opencode",
			wantFaultCode: "credentials_required",
		},
		{
			name:  "opencode signed in with unsupported provider only",
			agent: "opencode",
			files: map[string]string{
				".local/share/opencode/auth.json": `{"custom-unknown":{"type":"oauth","access":"fixture-token"}}`,
			},
			wantFaultCode: "provider_import_unsupported",
		},
		{
			name:  "pi signed in api key only",
			agent: "pi",
			files: map[string]string{
				".pi/agent/auth.json": `{"openrouter":{"type":"api_key","key":"sk-or-fixture"}}`,
			},
			wantErrSubstr: "cloud provider import unavailable",
			wantAllowed:   []string{"openrouter"},
		},
		{
			name:  "pi signed in oauth with settings",
			agent: "pi",
			files: map[string]string{
				".pi/agent/auth.json":     `{"anthropic":{"type":"oauth","access":"fixture-access","refresh":"fixture-refresh","expires":4102444800000}}`,
				".pi/agent/settings.json": `{"defaultProvider":"anthropic","defaultModel":"claude-sonnet-4-5"}`,
			},
			wantErrSubstr: "cloud provider import unavailable",
			wantAllowed:   []string{"anthropic"},
		},
		{
			name:          "pi not signed in",
			agent:         "pi",
			wantFaultCode: "credentials_required",
		},
		{
			name:  "pi signed in with unknown api provider without base url",
			agent: "pi",
			files: map[string]string{
				".pi/agent/auth.json": `{"mystery-vendor":{"type":"api_key","key":"sk-mystery"}}`,
			},
			wantFaultCode: "provider_import_unsupported",
		},
		{
			name:  "agy signed in uses native sync",
			agent: "agy",
			files: map[string]string{
				".gemini/antigravity-cli/antigravity-oauth-token": `{"token":{"access_token":"agy-access","refresh_token":"agy-refresh"},"auth_method":"consumer","id_token_email":"user@example.com"}`,
			},
			wantNil:     true,
			wantAllowed: []string{"google"},
		},
		{
			name:          "agy not signed in",
			agent:         "agy",
			wantFaultCode: "credentials_required",
		},
		{
			name:  "cursor signed in oauth uses native sync",
			agent: "cursor",
			files: map[string]string{
				".cursor/auth.json": `{"accessToken":"cursor-access","refreshToken":"cursor-refresh"}`,
			},
			wantNil:     true,
			wantAllowed: []string{"cursor"},
		},
		{
			name:  "cursor signed in api key uses native sync",
			agent: "cursor",
			files: map[string]string{
				".cursor/auth.json": `{"apiKey":"cursor-key"}`,
			},
			wantNil:     true,
			wantAllowed: []string{"cursor"},
		},
		{
			name:          "cursor not signed in",
			agent:         "cursor",
			wantFaultCode: "credentials_required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			isolateImportTestEnv(t, home)
			for rel, body := range tc.files {
				writeImportFixture(t, filepath.Join(home, rel), body)
			}
			s := &daemonServices{home: home, user: "fixture-user", epoch: 1}
			err := s.importAgentProviderOnDemand(context.Background(), 1, tc.agent, nil)

			if tc.wantNil {
				if err != nil {
					t.Fatalf("expected nil error, got %T %v", err, err)
				}
			} else if tc.wantFaultCode != "" {
				var fault *control.Fault
				if !errors.As(err, &fault) {
					t.Fatalf("expected *control.Fault(%s), got %T %v", tc.wantFaultCode, err, err)
				}
				if fault.Code != tc.wantFaultCode {
					t.Fatalf("expected fault code %q, got %q (%s)", tc.wantFaultCode, fault.Code, fault.Message)
				}
			} else if tc.wantErrSubstr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErrSubstr) {
					t.Fatalf("expected error containing %q, got %T %v", tc.wantErrSubstr, err, err)
				}
			}

			consent := setup.LoadCloudCredentialConsent(credentialConsentDir(home), "fixture-user")
			for _, provider := range tc.wantAllowed {
				if !consent.Allows(provider) {
					t.Errorf("expected consent to allow %q, grants=%v", provider, consent.Grants)
				}
			}
		})
	}
}
