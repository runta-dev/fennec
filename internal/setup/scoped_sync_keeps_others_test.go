package setup

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// FEN-1264: the cloud's Magpie gateway keeps its catalog for a minute unless
// providers.json moves, so a sign-in received for it moves providers.json's
// time (its bytes stay) and its models are offered at once.
func TestReceivedSignInMovesProvidersStamp(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config/magpie")
	now := time.Now().Unix()
	if _, err := migrateFixture(home, "providers.json", `{"providers":[]}`); err != nil {
		t.Fatal(err)
	}
	providers := filepath.Join(root, "providers.json")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(providers, old, old); err != nil {
		t.Fatal(err)
	}
	login := map[string]any{"agent": "codex", "id": "one", "user": "a", "auth": fakeLoginAuth("one", now)}
	if _, err := migrateFixture(home, "logins.json", loginsJSON(login)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(providers)
	if err != nil || !info.ModTime().After(old.Add(time.Minute)) {
		t.Fatalf("providers.json time did not move: %v %v", info.ModTime(), err)
	}
	if data, _ := os.ReadFile(providers); string(data) != `{"providers":[]}` {
		t.Fatalf("providers.json changed: %s", data)
	}
	// nothing received for the sign-ins: providers.json stays as it was
	if err := os.Chtimes(providers, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := migrateFixture(home, "logins.json", loginsJSON(login)); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(providers); !info.ModTime().Equal(old) {
		t.Fatalf("an unchanged sync moved providers.json: %v", info.ModTime())
	}
}

// A provider no cloud route uses is withheld, yet switching it off on the Mac
// must switch it off on the cloud, and back on again.
func TestWithheldProviderSwitchesFollowTheMac(t *testing.T) {
	home := t.TempDir()
	enc := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	consent := CloudCredentialConsent{Version: 1, Reviewed: true, Grants: map[string]CloudCredentialGrant{"google": {At: "t"}, "devin": {At: "t"}}}
	gateway := []string{"google"} // no cloud route uses devin
	send := func(providers string) {
		t.Helper()
		files, _ := ScopeMagpieStores(map[string]string{"providers.json": enc(providers)}, gateway, consent)
		data, _ := json.Marshal(files)
		if _, err := ReceiveCredentials(home, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(home, ".config/magpie/providers.json")
	devin := func() (map[string]any, bool) {
		t.Helper()
		data, _ := os.ReadFile(path)
		if strings.Contains(string(data), providerSwitchesField) || strings.Contains(string(data), withheldProvidersField) {
			t.Fatalf("sync marker written to the cloud: %s", data)
		}
		var doc struct{ Providers []map[string]any }
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		for _, entry := range doc.Providers {
			if entry["id"] == "devin" {
				return entry, true
			}
		}
		return nil, false
	}
	// The cloud signed in to Devin itself and has no entry for it.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"providers":[{"id":"google","key":"g"},{"id":"jarvis","key":"j"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	send(`{"providers":[{"id":"google","key":"g"},{"id":"devin"}]}`)
	if _, found := devin(); found {
		t.Fatal("a provider that is on gained a cloud entry")
	}
	send(`{"providers":[{"id":"google","key":"g"},{"id":"devin","off":true}]}`)
	if entry, _ := devin(); entry["off"] != true {
		t.Fatalf("switched off on the Mac, cloud entry = %v", entry)
	}
	// Unchanged on the Mac: a switch flipped on the cloud stays.
	data, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(data), `"off": true`, `"off": false`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	send(`{"providers":[{"id":"google","key":"g"},{"id":"devin","off":true}]}`)
	if entry, _ := devin(); entry["off"] != false {
		t.Fatalf("the cloud's own switch was overwritten: %v", entry)
	}
	send(`{"providers":[{"id":"google","key":"g"},{"id":"devin","off":true,"hidden":true}]}`)
	if entry, _ := devin(); entry["off"] != true || entry["hidden"] != true {
		t.Fatalf("a changed switch did not reach the cloud: %v", entry)
	}
	// Switched back on: Magpie drops the entry on the Mac.
	send(`{"providers":[{"id":"google","key":"g"}]}`)
	if entry, found := devin(); found && (entry["off"] != nil || entry["hidden"] != nil) {
		t.Fatalf("switched on again on the Mac, cloud entry = %v", entry)
	}
	data, _ = os.ReadFile(path)
	if !strings.Contains(string(data), `"jarvis"`) || !strings.Contains(string(data), `"google"`) {
		t.Fatalf("other providers were lost: %s", data)
	}
}
