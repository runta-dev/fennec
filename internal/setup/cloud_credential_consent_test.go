package setup

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func encodedFiles(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for name, data := range files {
		out[name] = base64.StdEncoding.EncodeToString([]byte(data))
	}
	return out
}

func decodedFile(t *testing.T, files map[string]string, name string) map[string]any {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(files[name])
	if err != nil {
		t.Fatal(err)
	}
	return jsonObject(raw)
}

const piSecret = "sk-pi-anthropic-secret"

func piGather(t *testing.T) ModelAccountsRequest {
	return ModelAccountsRequest{Version: 1, Native: true, Agents: []string{"pi", "claude"}, Files: encodedFiles(t, map[string]string{
		"pi/settings.json":         `{"defaultProvider":"openai","defaultModel":"gpt-6"}`,
		"pi/auth.json":             `{"openai":{"type":"api_key","key":"sk-openai"},"anthropic":{"type":"api_key","key":"` + piSecret + `"}}`,
		"pi/models.json":           `{"providers":{"openai":{"baseUrl":"https://api.openai.com/v1"},"zai":{"baseUrl":"https://api.z.ai/v1","apiKey":"zai-secret"}}}`,
		"claude/.credentials.json": `{"claudeAiOauth":{"accessToken":"a"}}`,
		"env.json":                 `{"OPENAI_API_KEY":"sk-openai","ANTHROPIC_API_KEY":"sk-ant","AWS_SECRET_ACCESS_KEY":"aws","AWS_REGION":"us-east-1"}`,
	})}
}

// Before the owner reviews, nothing that was not granted leaves the Mac; the
// agents wait for consent, while the cloud keeps the copies it already has.
func TestScopeNativeAccountsPausedSendsNothingUngranted(t *testing.T) {
	scoped, needs, blocked := ScopeNativeAccounts(piGather(t), CloudCredentialConsent{Grants: map[string]CloudCredentialGrant{}})
	if len(scoped.Files) != 0 || !slices.Equal(blocked, []string{"claude", "pi"}) {
		t.Fatalf("paused sync sent %v blocked %v", scoped.Files, blocked)
	}
	providers := []string{}
	for _, need := range needs {
		providers = append(providers, need.Provider)
		for _, item := range need.Items {
			if strings.Contains(item, "secret") || strings.Contains(item, "sk-") {
				t.Fatalf("need carries a value: %q", item)
			}
		}
	}
	// Pi uses openai only; anthropic is Claude Code's. zai is configured in
	// Pi but not used, so it is neither needed nor copied.
	if !slices.Equal(providers, []string{"anthropic", "openai"}) {
		t.Fatalf("needs %v", providers)
	}
}

func TestScopeNativeAccountsKeepsOnlyAllowedProvidersInUse(t *testing.T) {
	consent := CloudCredentialConsent{Reviewed: true, Grants: map[string]CloudCredentialGrant{"openai": {}}}
	scoped, _, blocked := ScopeNativeAccounts(piGather(t), consent)
	auth := decodedFile(t, scoped.Files, "pi/auth.json")
	if _, ok := auth["openai"]; !ok || len(auth) != 1 {
		t.Fatalf("pi auth %v", auth)
	}
	models := decodedFile(t, scoped.Files, "pi/models.json")["providers"].(map[string]any)
	if _, ok := models["zai"]; ok || len(models) != 1 {
		t.Fatalf("pi models %v", models)
	}
	env := decodedFile(t, scoped.Files, "env.json")
	if env["OPENAI_API_KEY"] != "sk-openai" || env["AWS_REGION"] != "us-east-1" || env["ANTHROPIC_API_KEY"] != nil || env["AWS_SECRET_ACCESS_KEY"] != nil {
		t.Fatalf("env %v", env)
	}
	if scoped.Files["claude/.credentials.json"] != "" || !slices.Equal(blocked, []string{"claude"}) {
		t.Fatalf("claude sent without consent: blocked %v", blocked)
	}
	for _, encoded := range scoped.Files {
		raw, _ := base64.StdEncoding.DecodeString(encoded)
		if strings.Contains(string(raw), piSecret) || strings.Contains(string(raw), "zai-secret") {
			t.Fatalf("unused provider secret sent: %s", raw)
		}
	}
}

func TestScopeMagpieStoresPausedAndScoped(t *testing.T) {
	files := encodedFiles(t, map[string]string{
		"providers.json":        `{"providers":[{"id":"zai","key":"zai-secret","baseUrl":"https://api.z.ai"},{"id":"codex","models":["a"]}],"order":["zai"]}`,
		"logins.json":           `[{"agent":"claude","id":"1","auth":{"t":"c"}},{"agent":"codex","id":"2","auth":{"t":"x"}}]`,
		"plugin-auth.json":      `{"devin":{"type":"api"},"grok#2":{"type":"oauth"}}`,
		"migrations.json":       `{"devin":1}`,
		"plugin-providers.json": `[]`,
	})
	paused, needs := ScopeMagpieStores(files, []string{"claude/opus", "zai"}, CloudCredentialConsent{Grants: map[string]CloudCredentialGrant{"anthropic": {}}})
	if paused["providers.json"] != "" || paused["logins.json"] != "" || paused["plugin-auth.json"] != "" || paused["migrations.json"] == "" {
		t.Fatalf("paused Magpie sync %v", paused)
	}
	_ = needs
	gateway := MagpieRouteProviders([]AgentRoute{{Agent: "claude", Model: "claude/opus"}, {Agent: "pi", Model: "zai/glm-5.4"}})
	if !slices.Equal(gateway, []string{"anthropic", "zai"}) {
		t.Fatalf("gateway %v", gateway)
	}
	scoped, needs := ScopeMagpieStores(files, gateway, CloudCredentialConsent{Reviewed: true, Grants: map[string]CloudCredentialGrant{"anthropic": {}}})
	var logins []map[string]any
	raw, _ := base64.StdEncoding.DecodeString(scoped["logins.json"])
	if json.Unmarshal(raw, &logins) != nil || len(logins) != 2 || logins[0]["agent"] != "claude" || logins[0]["auth"] == nil {
		t.Fatalf("logins %s", raw)
	}
	// A withheld account goes as who it is only (FEN-1264), never its sign-in.
	if logins[1]["withheld"] != true || len(logins[1]) != 3 {
		t.Fatalf("withheld login %v", logins[1])
	}
	if providers := decodedFile(t, scoped, "providers.json")["providers"].([]any); len(providers) != 0 {
		t.Fatalf("providers %v", providers)
	}
	if scoped["plugin-auth.json"] != "" {
		t.Fatalf("unused plugin sign-ins sent")
	}
	if len(needs) != 2 || needs[1].Provider != "zai" || !slices.Contains(needs[1].Items, "endpoint:api.z.ai") {
		t.Fatalf("needs %+v", needs)
	}
}

func TestCloudCredentialConsentLifecycle(t *testing.T) {
	dir := t.TempDir()
	if LoadCloudCredentialConsent(dir, "u").PruneDue() {
		t.Fatal("an unreviewed account must never prune")
	}
	if _, err := RecordCloudCredentialNeeds(dir, "u", []CloudCredentialNeed{{Provider: "openai", Agents: []string{"pi"}, Items: []string{"api_key"}}}, nil); err != nil {
		t.Fatal(err)
	}
	consent, err := AllowCloudCredentials(dir, "u", []string{"codex"}, false)
	if err != nil || !consent.Allows("openai") || consent.Reviewed || consent.PruneDue() {
		t.Fatalf("grant before review: %+v %v", consent, err)
	}
	consent, _ = AllowCloudCredentials(dir, "u", nil, true)
	if !consent.PruneDue() || !slices.Equal(consent.Keep(), []string{"openai"}) {
		t.Fatalf("review: %+v", consent)
	}
	if err := ConfirmCloudCredentialPrune(dir, "u", consent.Keep()); err != nil || LoadCloudCredentialConsent(dir, "u").PruneDue() {
		t.Fatal("confirmed keep list is due again")
	}
	consent, _ = RevokeCloudCredentials(dir, "u", []string{"openai"})
	if consent.Allows("openai") || !consent.PruneDue() || len(consent.Keep()) != 0 {
		t.Fatalf("revoke: %+v", consent)
	}
}

func TestPruneCloudCredentialsRemovesOnlyMacCopiesOutsideKeep(t *testing.T) {
	home := t.TempDir()
	magpie := filepath.Join(home, ".config/magpie")
	native := filepath.Join(home, ".local/fennec/native")
	for _, dir := range []string{magpie, filepath.Join(native, "pi"), filepath.Join(native, "claude"), filepath.Join(native, "codex")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, data string) {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	key := func(agent, id string) string {
		return "login:" + credentialHash(legacyCredentialJSON([]any{agent, id}))
	}
	baseline := map[string]any{"v2:" + key("codex", "mac"): map[string]string{"source": "s", "remote": "r"}, "plugin:devin": "h", providerEntryKey("entry", "zai"): "h"}
	raw, _ := json.Marshal(baseline)
	write(filepath.Join(magpie, ".fennec-migration.json"), string(raw))
	write(filepath.Join(magpie, "logins.json"), `[{"agent":"codex","id":"mac","auth":{}},{"agent":"codex","id":"cloud","auth":{}},{"agent":"claude","id":"c","auth":{}}]`)
	write(filepath.Join(magpie, "plugin-auth.json"), `{"devin":{"type":"api"},"grok":{"type":"oauth"}}`)
	write(filepath.Join(magpie, "providers.json"), `{"providers":[{"id":"zai","key":"k"},{"id":"cloudonly","key":"c"}]}`)
	write(filepath.Join(native, "pi/auth.json"), `{"openai":{"key":"a"},"anthropic":{"key":"b"}}`)
	write(filepath.Join(native, "claude/.credentials.json"), `{"claudeAiOauth":{}}`)
	write(filepath.Join(native, "codex/auth.json"), `{"tokens":{}}`)
	write(filepath.Join(native, "env.json"), `{"OPENAI_API_KEY":"a","ANTHROPIC_API_KEY":"b","AWS_REGION":"r"}`)
	write(filepath.Join(native, ".cloud-logins.json"), `{}`)

	report, err := PruneCloudCredentials(context.Background(), home, CloudCredentialScope{Keep: []string{"openai"}, Agents: []string{"claude"}})
	if err != nil {
		t.Fatal(err)
	}
	read := func(path string) string { data, _ := os.ReadFile(path); return string(data) }
	logins := read(filepath.Join(magpie, "logins.json"))
	// The Mac's ChatGPT account is openai and stays; the cloud's own sign-in
	// and the Claude account the Mac never sent stay too.
	if !strings.Contains(logins, `"mac"`) || !strings.Contains(logins, `"cloud"`) || !strings.Contains(logins, `"claude"`) {
		t.Fatalf("logins %s", logins)
	}
	if plugins := read(filepath.Join(magpie, "plugin-auth.json")); strings.Contains(plugins, "devin") || !strings.Contains(plugins, "grok") {
		t.Fatalf("plugin-auth %s", plugins)
	}
	if providers := read(filepath.Join(magpie, "providers.json")); strings.Contains(providers, `"zai"`) || !strings.Contains(providers, "cloudonly") {
		t.Fatalf("providers %s", providers)
	}
	if auth := jsonObject([]byte(read(filepath.Join(native, "pi/auth.json")))); auth["anthropic"] != nil || auth["openai"] == nil {
		t.Fatalf("pi auth %v", auth)
	}
	if _, err := os.Stat(filepath.Join(native, "claude/.credentials.json")); !os.IsNotExist(err) {
		t.Fatal("anthropic sign-in kept outside keep")
	}
	if read(filepath.Join(native, "codex/auth.json")) == "" {
		t.Fatal("allowed openai sign-in removed")
	}
	if env := jsonObject([]byte(read(filepath.Join(native, "env.json")))); env["ANTHROPIC_API_KEY"] != nil || env["OPENAI_API_KEY"] == nil || env["AWS_REGION"] == nil {
		t.Fatalf("env %v", env)
	}
	if report.Removed == 0 || report.NativeReady["claude"] {
		t.Fatalf("report %+v", report)
	}
	again, err := PruneCloudCredentials(context.Background(), home, CloudCredentialScope{Keep: []string{"openai"}})
	if err != nil || again.Removed != 0 {
		t.Fatalf("prune is not idempotent: %+v %v", again, err)
	}
}

func TestCloudConsentRequiresConfirmationForEachTarget(t *testing.T) {
	dir := t.TempDir()
	if err := BindCloudCredentialConsent(dir, "user", "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := AllowCloudCredentials(dir, "user", []string{"codex"}, true); err != nil {
		t.Fatal(err)
	}
	if err := BindCloudCredentialConsent(dir, "user", "first"); err != nil {
		t.Fatal(err)
	}
	if !LoadCloudCredentialConsent(dir, "user").Allows("openai") {
		t.Fatal("reconnect lost confirmed grant")
	}
	if err := BindCloudCredentialConsent(dir, "user", "replacement"); err != nil {
		t.Fatal(err)
	}
	next := LoadCloudCredentialConsent(dir, "user")
	if next.Allows("openai") || next.PruneDue() {
		t.Fatal("replacement silently copied or deleted credentials")
	}
}

func TestRoutingGroupsCannotIntroduceUnconfirmedProviders(t *testing.T) {
	doc := map[string]any{"groups": []any{
		map[string]any{"id": "mixed", "members": []any{"codex/model", "kimi-code/model"}},
		map[string]any{"id": "confirmed", "members": []any{"codex/model"}},
	}}
	scopeRoutingGroups(doc, map[string]bool{"openai": true})
	groups := doc["groups"].([]any)
	if len(groups) != 1 || groups[0].(map[string]any)["id"] != "confirmed" {
		t.Fatalf("unexpected groups: %v", groups)
	}
}
