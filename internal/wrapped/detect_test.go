package wrapped

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDetectChecksExistenceOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CURSOR_CONFIG_DIR", "")
	keep := claudeConfigDir
	claudeConfigDir = func() string { return "" }
	defer func() { claudeConfigDir = keep }()
	t.Setenv("GROK_HOME", "")
	if got := Detect(home); len(got) != 0 {
		t.Fatalf("empty home found %v", got)
	}
	mk := func(rel string) string {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// Claude only under a native sign-in, Codex in its default folder with an
	// unreadable log, Cursor's store, and Antigravity's brain folder.
	mk(".local/fennec/native-logins/acct-1/claude/projects")
	sessions := mk(".codex/sessions/2026/11/30")
	locked := filepath.Join(sessions, "rollout-x.jsonl")
	os.WriteFile(locked, []byte("{}\n"), 0000)
	store := filepath.Join(home, cursorStores[1])
	mk(filepath.Dir(cursorStores[1]))
	os.WriteFile(store, nil, 0000)
	mk(".gemini/antigravity-cli/brain")
	// A home folder without a log root is not an agent history.
	mk(".grok")
	before := unreadable.Load()
	got := Detect(home)
	if !slices.Equal(got, []string{"claude", "codex", "cursor", "agy"}) {
		t.Fatalf("found %v", got)
	}
	if unreadable.Load() != before {
		t.Fatal("detection tried to read a file")
	}
}

func TestCollectCountsUnreadableFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".codex", "sessions", "2026", "11", "30")
	os.MkdirAll(dir, 0700)
	os.WriteFile(filepath.Join(dir, "rollout-a.jsonl"), []byte("{}\n"), 0000)
	r := Collect(home, Options{Year: 2026, Location: time.UTC})
	if r.Unreadable["codex"] != 1 || len(r.Agents) != 0 {
		t.Fatalf("unreadable %v agents %d", r.Unreadable, len(r.Agents))
	}
	if r2 := Collect(t.TempDir(), Options{Year: 2026, Location: time.UTC}); r2.Unreadable != nil {
		t.Fatalf("empty home unreadable %v", r2.Unreadable)
	}
}

func TestDetectCursorCLIChats(t *testing.T) {
	t.Setenv("GROK_HOME", "")
	t.Run("default cursor chats", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("CURSOR_CONFIG_DIR", "")
		if err := os.MkdirAll(filepath.Join(home, ".cursor", "chats"), 0700); err != nil {
			t.Fatal(err)
		}
		if got := Detect(home); !slices.Equal(got, []string{"cursor"}) {
			t.Fatalf("found %v, want [cursor]", got)
		}
	})
	t.Run("CURSOR_CONFIG_DIR override", func(t *testing.T) {
		home := t.TempDir()
		cfg := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("CURSOR_CONFIG_DIR", cfg)
		if err := os.MkdirAll(filepath.Join(cfg, "chats"), 0700); err != nil {
			t.Fatal(err)
		}
		if got := Detect(home); !slices.Equal(got, []string{"cursor"}) {
			t.Fatalf("found %v, want [cursor]", got)
		}
	})
	t.Run("native login cursor chats", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, "missing"))
		if err := os.MkdirAll(filepath.Join(home, ".local/fennec/native-logins/acct-1/cursor/chats"), 0700); err != nil {
			t.Fatal(err)
		}
		if got := Detect(home); !slices.Equal(got, []string{"cursor"}) {
			t.Fatalf("found %v, want [cursor]", got)
		}
	})
}
