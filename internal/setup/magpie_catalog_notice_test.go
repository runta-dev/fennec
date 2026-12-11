package setup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// FEN-1285: a new cloud computer has no providers.json. The gateway must
// still see an imported sign-in and the model list fetched after it.
func TestNoticeModelListsMovesTheCatalogCacheWithoutProviders(t *testing.T) {
	home := t.TempDir()
	cache := filepath.Join(home, ".cache/magpie/models.json")
	lists := filepath.Join(home, ".cache/magpie/models")
	if err := os.MkdirAll(lists, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cache, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	day := time.Now().Add(-20 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(cache, day, day); err != nil {
		t.Fatal(err)
	}
	stamp := func() time.Time {
		info, err := os.Stat(cache)
		if err != nil {
			t.Fatal(err)
		}
		return info.ModTime()
	}
	NoticeModelLists(home)
	first := stamp()
	if !first.After(day) {
		t.Fatal("the first look did not move the catalog cache")
	}
	if first.Sub(day) > time.Second {
		t.Fatalf("the catalog cache lost its age: moved by %s", first.Sub(day))
	}
	NoticeModelLists(home)
	if !stamp().Equal(first) {
		t.Fatal("an unchanged look moved the catalog cache again")
	}
	if err := os.WriteFile(filepath.Join(lists, "codex.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	NoticeModelLists(home)
	if !stamp().After(first) {
		t.Fatal("a newly fetched model list did not move the catalog cache")
	}
	second := stamp()
	codexHome := filepath.Join(home, ".local/fennec/native/codex")
	if err := os.MkdirAll(codexHome, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexHome, "auth.json"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	NoticeModelLists(home)
	if !stamp().After(second) {
		t.Fatal("the agent's own cloud sign-in did not move the catalog cache")
	}
	if got, err := os.ReadFile(cache); err != nil || string(got) != `{}` {
		t.Fatalf("the catalog cache changed: %q %v", got, err)
	}
}

func TestNoticeModelListsPrefersProviders(t *testing.T) {
	home := t.TempDir()
	root := filepath.Join(home, ".config/magpie")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	providers := filepath.Join(root, "providers.json")
	if err := os.WriteFile(providers, []byte(`{"providers":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(providers, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "logins.json"), []byte(`[]`), 0600); err != nil {
		t.Fatal(err)
	}
	NoticeModelLists(home)
	info, err := os.Stat(providers)
	if err != nil || !info.ModTime().After(old.Add(time.Minute)) {
		t.Fatalf("providers.json did not move: %v %v", info, err)
	}
	if got, _ := os.ReadFile(providers); string(got) != `{"providers":[]}` {
		t.Fatalf("providers.json changed: %q", got)
	}
}
