package setup

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func readLogins(t *testing.T, home string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, ".config/magpie/logins.json"))
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func writeLogins(t *testing.T, home string, entries []map[string]any) {
	t.Helper()
	root := filepath.Join(home, ".config/magpie")
	os.MkdirAll(root, 0700)
	data, _ := json.Marshal(entries)
	if err := os.WriteFile(filepath.Join(root, "logins.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func loginsJSON(entries ...map[string]any) string {
	data, _ := json.Marshal(entries)
	return string(data)
}

// FEN-472 (#764): the cloud's record of a ChatGPT account read from a Codex
// folder of its own (an older layout's copy, ~/.codex) was revoked, because
// the Mac refreshed the one refresh token both held. The Mac's working
// sign-in of that account replaces it, kept access-only, and the dead
// folder's sign-in is set aside so magpie stops reading it.
func TestRevokedCodexCopyTakesTheMacSignIn(t *testing.T) {
	home := t.TempDir()
	now := time.Now().Unix()
	folder := filepath.Join(home, ".codex")
	os.MkdirAll(folder, 0700)
	os.WriteFile(filepath.Join(folder, "auth.json"), []byte(`{"tokens":{}}`), 0600)
	writeLogins(t, home, []map[string]any{
		{"agent": "codex", "id": "pro", "user": "a", "auth": fakeLoginAuth("pro-account", now-50)},
		{"agent": "codex", "id": "biz", "user": "a · d49ffa4c", "home": folder, "on": true,
			"refused": "revoked:abc", "lapsed": "a · d49ffa4c's sign-in was revoked; sign in again", "auth": fakeLoginAuth("biz-account", now-900000)},
	})
	mac := loginsJSON(
		map[string]any{"agent": "codex", "id": "pro", "user": "a", "auth": fakeLoginAuth("pro-account", now-60)},
		map[string]any{"agent": "codex", "id": "biz", "user": "a · d49ffa4c", "on": true, "auth": fakeLoginAuth("biz-account", now-100)},
	)
	report, err := migrateFixture(home, "logins.json", mac)
	if err != nil || report.Revived != 1 {
		t.Fatalf("report %+v, %v", report, err)
	}
	got := readLogins(t, home)
	biz := got[1]
	if _, issued, _, _ := subscriptionTokenMetadata(biz["auth"]); issued != now-100 {
		t.Fatalf("auth not taken: %v", issued)
	}
	if biz["accessOnly"] != true || biz["home"] != nil || biz["lapsed"] != nil || biz["refused"] != nil || biz["on"] != true {
		t.Fatalf("record %+v", biz)
	}
	if _, err := os.Stat(filepath.Join(folder, "auth.json")); !os.IsNotExist(err) {
		t.Fatal("the revoked folder's sign-in is still read")
	}
	if _, err := os.Stat(filepath.Join(folder, "auth.json.revoked")); err != nil {
		t.Fatal("the revoked sign-in wasn't kept aside")
	}
	// The cloud's newer Pro token stays (unchanged rule).
	if _, issued, _, _ := subscriptionTokenMetadata(got[0]["auth"]); issued != now-50 {
		t.Fatal("newer cloud token replaced")
	}
	// A second sync changes nothing.
	if report, err := migrateFixture(home, "logins.json", mac); err != nil || report.Revived != 0 {
		t.Fatalf("again: %+v, %v", report, err)
	}
}

// Only a revoked copy of the same account, in a folder that isn't Fennec's
// own Codex home, with an older token than the Mac's, is replaced.
func TestRevokedCodexCopyIsLeftAloneOtherwise(t *testing.T) {
	now := time.Now().Unix()
	for name, c := range map[string]struct {
		folder  func(home string) string
		lapsed  string
		account string
		issued  int64
	}{
		"fennec's own codex home": {func(h string) string { return filepath.Join(h, ".local/fennec/native/codex") }, "revoked", "biz", now - 100},
		"not revoked":             {func(h string) string { return filepath.Join(h, ".codex") }, "", "biz", now - 100},
		"another account":         {func(h string) string { return filepath.Join(h, ".codex") }, "revoked", "other", now - 100},
		"older mac token":         {func(h string) string { return filepath.Join(h, ".codex") }, "revoked", "biz", now - 1000000},
	} {
		home := t.TempDir()
		folder := c.folder(home)
		os.MkdirAll(folder, 0700)
		os.WriteFile(filepath.Join(folder, "auth.json"), []byte(`{}`), 0600)
		cloud := map[string]any{"agent": "codex", "id": "biz", "user": "a", "home": folder, "auth": fakeLoginAuth("biz", now-900000)}
		if c.lapsed != "" {
			cloud["refused"], cloud["lapsed"] = "revoked:x", "sign-in was revoked"
		}
		writeLogins(t, home, []map[string]any{cloud})
		report, err := migrateFixture(home, "logins.json", loginsJSON(map[string]any{"agent": "codex", "id": "biz", "user": "a", "auth": fakeLoginAuth(c.account, c.issued)}))
		if err != nil || report.Revived != 0 {
			t.Fatalf("%s: %+v %v", name, report, err)
		}
		if readLogins(t, home)[0]["home"] != folder {
			t.Fatalf("%s: record changed", name)
		}
		if _, err := os.Stat(filepath.Join(folder, "auth.json")); err != nil {
			t.Fatalf("%s: folder's sign-in moved", name)
		}
	}
}

// FEN-472 (#764): an account removed on the Mac leaves the cloud at the next
// sync; one the cloud signed in to itself (the Mac never sent it) stays.
func TestAccountsRemovedOnTheMacLeaveTheCloud(t *testing.T) {
	home := t.TempDir()
	now := time.Now().Unix()
	one := map[string]any{"agent": "codex", "id": "one", "user": "a", "auth": fakeLoginAuth("one", now)}
	two := map[string]any{"agent": "codex", "id": "two", "user": "b", "auth": fakeLoginAuth("two", now)}
	if _, err := migrateFixture(home, "logins.json", loginsJSON(one, two)); err != nil {
		t.Fatal(err)
	}
	got := readLogins(t, home)
	got = append(got, map[string]any{"agent": "claude", "id": "cloud-own", "user": "c", "auth": map[string]any{"x": 1}})
	writeLogins(t, home, got)
	report, err := migrateFixture(home, "logins.json", loginsJSON(one))
	if err != nil || report.Removed != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	got = readLogins(t, home)
	if len(got) != 2 || got[0]["id"] != "one" || got[1]["id"] != "cloud-own" {
		t.Fatalf("logins %v", got)
	}
	// An account the Mac keeps but doesn't sync (its own folder) isn't
	// removed by being skipped.
	if _, err := migrateFixture(home, "logins.json", loginsJSON(one, map[string]any{"agent": "codex", "id": "two", "user": "b", "home": "/elsewhere", "auth": fakeLoginAuth("two", now)})); err != nil {
		t.Fatal(err)
	}

	// Plugin sign-ins: grok removed on the Mac, devin kept, a cloud-only one kept.
	if _, err := migrateFixture(home, "plugin-auth.json", `{"grok":{"type":"oauth"},"grok#2":{"type":"oauth"},"devin":{"type":"api"}}`); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".config/magpie")
	data, _ := os.ReadFile(filepath.Join(root, "plugin-auth.json"))
	var plugins map[string]any
	json.Unmarshal(data, &plugins)
	plugins["cursor"] = map[string]any{"type": "oauth"}
	data, _ = json.Marshal(plugins)
	os.WriteFile(filepath.Join(root, "plugin-auth.json"), data, 0600)
	report, err = migrateFixture(home, "plugin-auth.json", `{"devin":{"type":"api"}}`)
	if err != nil || report.Removed != 2 {
		t.Fatalf("%+v %v", report, err)
	}
	data, _ = os.ReadFile(filepath.Join(root, "plugin-auth.json"))
	plugins = map[string]any{}
	json.Unmarshal(data, &plugins)
	if len(plugins) != 2 || plugins["devin"] == nil || plugins["cursor"] == nil {
		t.Fatalf("plugins %v", plugins)
	}
}

// FEN-472: providers.json changed on both computers used to refuse the
// whole sync, so the Mac's accounts never reached the cloud. Now the
// cloud's providers.json stays and the accounts still merge.
func TestProviderConflictDoesNotBlockAccounts(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config/magpie")
	now := time.Now().Unix()
	send := func(providers string, logins string) (CredentialMigrationReport, error) {
		payload, _ := json.Marshal(map[string]string{
			"providers.json": base64.StdEncoding.EncodeToString([]byte(providers)),
			"logins.json":    base64.StdEncoding.EncodeToString([]byte(logins)),
		})
		return ReceiveCredentials(home, bytes.NewReader(payload))
	}
	one := map[string]any{"agent": "codex", "id": "one", "user": "a", "auth": fakeLoginAuth("one", now)}
	two := map[string]any{"agent": "codex", "id": "two", "user": "b", "auth": fakeLoginAuth("two", now)}
	if _, err := send(`{"p":"mac-1"}`, loginsJSON(one)); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "providers.json"), []byte(`{"p":"cloud-edit"}`), 0600)
	report, err := send(`{"p":"mac-2"}`, loginsJSON(one, two))
	if err != nil || report.Preserved != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if data, _ := os.ReadFile(filepath.Join(root, "providers.json")); string(data) != `{"p":"cloud-edit"}` {
		t.Fatalf("cloud providers replaced: %s", data)
	}
	if got := readLogins(t, home); len(got) != 2 {
		t.Fatalf("accounts didn't merge: %v", got)
	}
}

// FEN-472 (#866): Devin switched on on the Mac while the cloud's magpie had
// edited providers.json: the Mac's Devin entry reaches the cloud; an entry
// only the cloud changed and one only the cloud has stay.
func TestProvidersMergeEntryByEntry(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config/magpie")
	if _, err := migrateFixture(home, "providers.json", `{"providers":[{"id":"devin","off":true},{"id":"codex","models":["a"]}],"order":["codex"]}`); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "providers.json"), []byte(`{"providers":[{"id":"devin","off":true},{"id":"codex","models":["a","cloud"]},{"id":"jarvis"}],"order":["codex"]}`), 0600)
	if _, err := migrateFixture(home, "providers.json", `{"providers":[{"id":"devin"},{"id":"codex","models":["a"]},{"id":"zai"}],"order":["codex","devin"]}`); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(root, "providers.json"))
	var doc struct {
		Providers []map[string]any `json:"providers"`
		Order     []string         `json:"order"`
	}
	json.Unmarshal(data, &doc)
	byID := map[string]map[string]any{}
	for _, p := range doc.Providers {
		byID[p["id"].(string)] = p
	}
	if byID["devin"]["off"] != nil {
		t.Fatalf("devin still off: %s", data)
	}
	if m := byID["codex"]["models"].([]any); len(m) != 2 {
		t.Fatalf("the cloud's own codex edit lost: %s", data)
	}
	if byID["jarvis"] == nil || byID["zai"] == nil || len(doc.Order) != 2 {
		t.Fatalf("merge: %s", data)
	}
}

// FEN-472 (#929): Claude Team signed out on the cloud only: its magpie took
// Claude Code switching to another account for a logout and marked the
// saved account lapsed, though the Mac signs in with the same credential.
// The Mac's sync clears that mark; a vendor refusal (refused) stays.
func TestCloudOnlySignOutMarkGoesWithTheMacsCredential(t *testing.T) {
	home := t.TempDir()
	auth := map[string]any{"claudeAiOauth": map[string]any{"refreshToken": "r1", "expiresAt": 1}}
	mac := map[string]any{"agent": "claude", "id": "team", "user": "a", "auth": auth, "on": true}
	if _, err := migrateFixture(home, "logins.json", loginsJSON(mac)); err != nil {
		t.Fatal(err)
	}
	got := readLogins(t, home)
	got[0]["lapsed"] = "Claude Code is no longer signed in; sign in again in magpie"
	writeLogins(t, home, got)
	report, err := migrateFixture(home, "logins.json", loginsJSON(mac))
	if err != nil || report.Revived != 1 {
		t.Fatalf("%+v %v", report, err)
	}
	if l := readLogins(t, home)[0]; l["lapsed"] != nil {
		t.Fatalf("still lapsed: %v", l)
	}
	got = readLogins(t, home)
	got[0]["lapsed"], got[0]["refused"] = "refused", "v1"
	writeLogins(t, home, got)
	if _, err := migrateFixture(home, "logins.json", loginsJSON(mac)); err != nil {
		t.Fatal(err)
	}
	if l := readLogins(t, home)[0]; l["lapsed"] == nil {
		t.Fatal("a vendor refusal was cleared")
	}
}
