package setup

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// FEN-1264: disabling Codex and removing its credentials, or any sync scoped
// to fewer providers, must leave every other provider on the cloud.
func TestScopedMagpieSyncKeepsWithheldProviders(t *testing.T) {
	home := t.TempDir()
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	mac := map[string]string{
		"providers.json":   enc(`{"providers":[{"id":"google","key":"g-key"},{"id":"zai","key":"z-key"},{"id":"jarvis","key":"j-key","host":"https://jarvis.example"},{"id":"codex","keepLogin":true}]}`),
		"logins.json":      enc(`[{"agent":"codex","id":"c1","user":"a","auth":{"tokens":{"access_token":"x"}}},{"agent":"claude","id":"k1","user":"b","auth":{"accessToken":"y"}}]`),
		"plugin-auth.json": enc(`{"devin#me":{"token":"d"},"grok#me":{"token":"g"}}`),
	}
	all := CloudCredentialConsent{Version: 1, Reviewed: true, Grants: map[string]CloudCredentialGrant{}}
	for _, p := range []string{"google", "zai", "jarvis", "openai", "anthropic", "devin", "grok", "xai"} {
		all.Grants[p] = CloudCredentialGrant{At: "t"}
	}
	gateway := []string{"google", "zai", "jarvis", "openai", "anthropic", "devin", "grok", "codex", "claude"}
	send := func(consent CloudCredentialConsent) {
		t.Helper()
		files, _ := ScopeMagpieStores(mac, gateway, consent)
		data, _ := json.Marshal(files)
		if _, err := ReceiveCredentials(home, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(home, ".config/magpie", name))
		return string(data)
	}
	send(all)
	for _, id := range []string{`"google"`, `"zai"`, `"jarvis"`} {
		if !strings.Contains(read("providers.json"), id) {
			t.Fatalf("first sync lacks %s: %s", id, read("providers.json"))
		}
	}
	// openai revoked (Codex disabled with its credentials removed): the
	// Mac now withholds everything it is no longer allowed to send.
	onlyOthers := CloudCredentialConsent{Version: 1, Reviewed: true, Grants: map[string]CloudCredentialGrant{"anthropic": {At: "t"}}}
	send(onlyOthers)
	providers := read("providers.json")
	for _, id := range []string{`"google"`, `"zai"`, `"jarvis"`, `"j-key"`} {
		if !strings.Contains(providers, id) {
			t.Fatalf("scoped sync removed %s: %s", id, providers)
		}
	}
	if strings.Contains(providers, withheldProvidersField) {
		t.Fatalf("withheld marker written to the cloud: %s", providers)
	}
	logins := read("logins.json")
	if !strings.Contains(logins, `"c1"`) || !strings.Contains(logins, `"k1"`) || strings.Contains(logins, `"withheld"`) {
		t.Fatalf("logins = %s", logins)
	}
	plugins := read("plugin-auth.json")
	if !strings.Contains(plugins, "devin#me") || !strings.Contains(plugins, "grok#me") || strings.Contains(plugins, withheldPluginKey) {
		t.Fatalf("plugin-auth = %s", plugins)
	}
	// A provider really removed on the Mac still leaves the cloud.
	mac["providers.json"] = enc(`{"providers":[{"id":"google","key":"g-key"},{"id":"jarvis","key":"j-key","host":"https://jarvis.example"},{"id":"codex","keepLogin":true}]}`)
	send(all)
	if strings.Contains(read("providers.json"), `"zai"`) {
		t.Fatalf("provider removed on the Mac stayed: %s", read("providers.json"))
	}
}

func TestScopedPruneRemovesOnlyRevoked(t *testing.T) {
	home := t.TempDir()
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	files := map[string]string{"providers.json": enc(`{"providers":[{"id":"google","key":"g"},{"id":"zai","key":"z"},{"id":"openai","key":"o"}]}`)}
	data, _ := json.Marshal(files)
	if _, err := ReceiveCredentials(home, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	consent := CloudCredentialConsent{Grants: map[string]CloudCredentialGrant{"google": {}}, Confirmed: []string{"google", "openai"}}
	if got := consent.Revoked(); len(got) != 1 || got[0] != "openai" {
		t.Fatalf("revoked = %v", got)
	}
	if _, err := PruneCloudCredentials(t.Context(), home, CloudCredentialScope{Keep: []string{"google"}, Scoped: true, Remove: consent.Revoked()}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(home, ".config/magpie/providers.json"))
	if strings.Contains(string(got), `"openai"`) || !strings.Contains(string(got), `"zai"`) || !strings.Contains(string(got), `"google"`) {
		t.Fatalf("providers after scoped prune = %s", got)
	}
}
