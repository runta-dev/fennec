package setup

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveCloudProviderCredentialsDeletesHiddenAccountProvider(t *testing.T) {
	home := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := "login:" + credentialHash(legacyCredentialJSON([]any{"codex", "a1"}))
	write(".config/magpie/logins.json", `[{"agent":"codex","id":"a1","user":"me@example.com","tokens":{"x":"y"}},{"agent":"claude","id":"c1","user":"me@example.com"}]`)
	write(".config/magpie/providers.json", `{"providers":[{"id":"codex","hidden":true,"keepLogin":true},{"id":"deepseek","key":"k"}]}`)
	write(".config/magpie/plugin-auth.json", `{"codex#me":{"t":1},"other#me":{"t":2}}`)
	write(".config/magpie/.fennec-migration.json", `{"v2:`+key+`":"1","`+key+`":"1","keep":"1"}`)
	write(".local/fennec/native/codex/auth.json", `{"tokens":{}}`)
	write(".local/fennec/native/codex/config.toml", `model = "x"`)
	write(".local/fennec/native/claude/.credentials.json", `{}`)
	write(".local/fennec/native/.baseline.json", `{"codex/auth.json":{},"claude/.credentials.json":{}}`)
	write(".codex/auth.json", `{"tokens":{}}`)

	report, err := RemoveCloudProviderCredentials(context.Background(), home, CloudProviderRemoval{Providers: []string{"codex"}, Agents: []string{"codex"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Removed) == 0 {
		t.Fatal("nothing reported removed")
	}
	read := func(rel string) string {
		data, err := os.ReadFile(filepath.Join(home, rel))
		if err != nil {
			return ""
		}
		return string(data)
	}
	if got := read(".config/magpie/logins.json"); strings.Contains(got, `"codex"`) || !strings.Contains(got, `"claude"`) {
		t.Fatalf("logins = %s", got)
	}
	if got := read(".config/magpie/providers.json"); strings.Contains(got, "codex") || strings.Contains(got, "hidden") || !strings.Contains(got, "deepseek") {
		t.Fatalf("providers = %s", got)
	}
	if got := read(".config/magpie/plugin-auth.json"); strings.Contains(got, "codex#") || !strings.Contains(got, "other#") {
		t.Fatalf("plugin-auth = %s", got)
	}
	var baseline map[string]any
	_ = json.Unmarshal([]byte(read(".config/magpie/.fennec-migration.json")), &baseline)
	if _, ok := baseline[key]; ok || baseline["keep"] == nil {
		t.Fatalf("magpie baseline = %v", baseline)
	}
	for _, gone := range []string{".local/fennec/native/codex/auth.json", ".codex/auth.json"} {
		if _, err := os.Stat(filepath.Join(home, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s still exists", gone)
		}
	}
	if read(".local/fennec/native/claude/.credentials.json") == "" {
		t.Fatal("another agent's credentials were removed")
	}
	if got := read(".local/fennec/native/.baseline.json"); strings.Contains(got, "codex/") || !strings.Contains(got, "claude/") {
		t.Fatalf("native baseline = %s", got)
	}
	// Idempotent.
	if _, err := RemoveCloudProviderCredentials(context.Background(), home, CloudProviderRemoval{Providers: []string{"codex"}, Agents: []string{"codex"}}); err != nil {
		t.Fatal(err)
	}
}

func TestValidateCloudProviderRemoval(t *testing.T) {
	for _, bad := range []CloudProviderRemoval{{}, {Providers: []string{"../x"}}, {Providers: []string{"a/b"}}, {Providers: []string{"codex"}, Agents: []string{".."}}} {
		if ValidateCloudProviderRemoval(bad) == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}
