package agentservice

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/servicescope"
	"fennec/internal/setup"
)

func TestNativePreparationDoesNotInheritHostCredentials(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "host-key-must-not-escape")
	t.Setenv("CODEX_HOME", "/host/codex")
	root := t.TempDir()
	scope, err := servicescope.Open(root, "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Scope: scope}
	ctx := context.Background()
	request := setup.ModelAccountsRequest{Version: 1, Native: true, Agents: []string{"codex"}, Files: map[string]string{"env.json": base64.StdEncoding.EncodeToString([]byte(`{"OPENAI_API_KEY":"alice-key-for-test","ANTHROPIC_API_KEY":"other-agent-key"}`))}}
	if _, err := service.ApplyAccounts(ctx, request); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Configure(Profile{Agent: "codex", Mode: "native"}); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	prepared, err := service.Prepare(ctx, "codex", home, []string{"HOME=" + home, "PATH=/usr/bin:/bin"})
	if err != nil {
		t.Fatal(err)
	}
	environment := strings.Join(prepared.Environment, "\n")
	if !strings.Contains(environment, "alice-key-for-test") || strings.Contains(environment, "host-key") || strings.Contains(environment, "other-agent-key") || strings.Contains(environment, "/host/codex") {
		t.Fatal("provider environment escaped its scope")
	}
	otherScope, err := servicescope.Open(root, "alice", "second")
	if err != nil {
		t.Fatal(err)
	}
	other := Service{Scope: otherScope}
	profile, err := other.Profile("codex")
	if err != nil || profile.Revision != 0 {
		t.Fatal("profile crossed workspaces", err)
	}
	if _, err := os.Stat(filepath.Join(otherScope.Home, ".local/fennec/native/env.json")); !os.IsNotExist(err) {
		t.Fatal("credentials crossed workspaces")
	}
}

func TestProfileRevisionAndPublicResponse(t *testing.T) {
	scope, err := servicescope.Open(t.TempDir(), "alice", "first")
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Scope: scope}
	profile, err := service.Configure(Profile{Agent: "codex-desktop", Mode: "magpie", Model: "openai/test-model", Gateway: "https://gateway.invalid", Token: "private-test-token", GatewayFiles: map[string]string{"codex/config.toml": base64.StdEncoding.EncodeToString([]byte("model_provider = 'magpie'\n[model_providers.magpie]\nbase_url = 'https://gateway.invalid/v1'\n"))}})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Public().Token != "" || profile.Revision != 1 {
		t.Fatal("profile response leaked token or revision")
	}
	reopened, err := service.Profile("codex")
	if err != nil || reopened.Token != profile.Token {
		t.Fatal("profile did not survive reopen", err)
	}
	if _, err := service.Configure(Profile{Agent: "codex", Mode: "disabled"}); err == nil {
		t.Fatal("stale configuration write accepted")
	}
	disabled, err := service.Configure(Profile{Agent: "codex", Mode: "disabled", Revision: profile.Revision})
	if err != nil || disabled.Revision != 2 || disabled.Token != "" {
		t.Fatal("disconnect retained account", err)
	}
	if _, err := service.Prepare(context.Background(), "codex", t.TempDir(), nil); err == nil {
		t.Fatal("disconnected agent launched")
	}
	if _, err := service.Configure(Profile{Agent: "cursor", Mode: "magpie", Model: "openai/test-model", Gateway: "https://gateway.invalid", Token: "private-test-token"}); err == nil {
		t.Fatal("native-only policy bypassed")
	}
}
