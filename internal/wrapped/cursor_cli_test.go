package wrapped

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fennec/internal/runtime"
)

// Every fixture below is synthetic.

type cursorCLIFixture struct {
	id         string
	createdAt  int64
	model      string
	name       string
	subagent   bool
	messages   []any
	obsolete   []any
	sidecar    map[string]any
	metaUsage  map[string]any
	noRootBlob bool
}

func md5Bucket(cwd string) string {
	sum := md5.Sum([]byte(cwd))
	return hex.EncodeToString(sum[:])
}

// writeCursorCLIStore creates a cursor-agent store.db using the real schema
// expected by internal/runtime/session_import_cursor.go.
func writeCursorCLIStore(t *testing.T, rootDir, cwd string, fx cursorCLIFixture) string {
	t.Helper()
	chatDir := filepath.Join(rootDir, "chats", md5Bucket(cwd), fx.id)
	if err := os.MkdirAll(chatDir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(chatDir, "store.db")
	db, err := runtime.OpenCursorDB(file, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA user_version=1; CREATE TABLE blobs(id TEXT PRIMARY KEY,data BLOB); CREATE TABLE meta(key TEXT PRIMARY KEY,value TEXT)"); err != nil {
		t.Fatal(err)
	}
	put := func(data []byte) []byte {
		sum := sha256.Sum256(data)
		id := hex.EncodeToString(sum[:])
		if _, err := db.Exec("INSERT OR REPLACE INTO blobs VALUES(?,?)", id, data); err != nil {
			t.Fatal(err)
		}
		return sum[:]
	}
	var rootPayload []byte
	for _, msg := range fx.messages {
		raw, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		hash := put(raw)
		rootPayload = append(rootPayload, 0x0a, byte(len(hash)))
		rootPayload = append(rootPayload, hash...)
	}
	for _, obs := range fx.obsolete {
		raw, err := json.Marshal(obs)
		if err != nil {
			t.Fatal(err)
		}
		put(raw)
	}
	rootHex := ""
	if !fx.noRootBlob && len(rootPayload) > 0 {
		rootHex = hex.EncodeToString(put(rootPayload))
	}
	metaObj := map[string]any{
		"agentId":          fx.id,
		"latestRootBlobId": rootHex,
		"createdAt":        fx.createdAt,
		"name":             fx.name,
		"mode":             "default",
	}
	if fx.model != "" {
		metaObj["lastUsedModel"] = fx.model
	}
	if fx.subagent {
		metaObj["subagentInfo"] = map[string]string{"parentAgentId": "parent-1"}
	}
	if fx.metaUsage != nil {
		metaObj["usage"] = fx.metaUsage
	}
	metaJSON, err := json.Marshal(metaObj)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO meta VALUES('0',?)", hex.EncodeToString(metaJSON)); err != nil {
		t.Fatal(err)
	}
	if fx.sidecar != nil {
		raw, err := json.Marshal(fx.sidecar)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(chatDir, "meta.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return file
}

func TestCursorCLIEmptyAndMissingHomes(t *testing.T) {
	t.Run("missing CURSOR_CONFIG_DIR and empty home", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("CURSOR_CONFIG_DIR", filepath.Join(home, "does-not-exist"))
		r := Collect(home, Options{Year: 2026, Location: loc})
		if _, ok := r.Agents["cursor"]; ok {
			t.Fatalf("expected zero cursor sessions, got %+v", r.Agents["cursor"])
		}
		if r.Unreadable != nil {
			t.Fatalf("unexpected unreadable counts: %+v", r.Unreadable)
		}
	})

	t.Run("empty CURSOR_CONFIG_DIR and empty chats dir and native homes", func(t *testing.T) {
		home := t.TempDir()
		cfg := t.TempDir()
		for _, dir := range []string{
			filepath.Join(cfg, "chats"),
			filepath.Join(home, ".cursor", "chats"),
			filepath.Join(home, ".local/fennec/native/cursor/chats"),
			filepath.Join(home, ".local/fennec/native-logins/acct-1/cursor/chats"),
		} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("CLAUDE_CONFIG_DIR", "")
		t.Setenv("CURSOR_CONFIG_DIR", cfg)
		r := Collect(home, Options{Year: 2026, Location: loc})
		if _, ok := r.Agents["cursor"]; ok {
			t.Fatalf("expected zero cursor sessions, got %+v", r.Agents["cursor"])
		}
		if r.Unreadable != nil {
			t.Fatalf("unexpected unreadable counts: %+v", r.Unreadable)
		}
	})
}

func TestCursorCLIFixtureStoreParsed(t *testing.T) {
	home := t.TempDir()
	created := ms("2026-04-10 14:00")
	updated := ms("2026-04-10 14:25")
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/workspace/secret-project", cursorCLIFixture{
		id:        "chat-cli-1",
		createdAt: created,
		model:     "claude-fixture-1",
		name:      "secret-chat-title",
		messages: []any{
			map[string]any{"role": "system", "content": "system instructions should not count"},
			map[string]any{"id": "m1", "role": "user", "content": "<user_info>OS: linux</user_info>\n<user_query>\nalpha bravo charlie\n</user_query>"},
			map[string]any{
				"id":   "m2",
				"role": "assistant",
				"content": []any{
					map[string]any{"type": "reasoning", "text": "thinking words"},
					map[string]any{"type": "tool-call", "toolCallId": "tc1", "toolName": "Read"},
					map[string]any{"type": "text", "text": "assistant reply text"},
				},
				"usage": map[string]any{
					"inputTokens":              100,
					"outputTokens":             40,
					"cacheReadInputTokens":     20,
					"cacheCreationInputTokens": 10,
				},
			},
			map[string]any{
				"id":   "m3",
				"role": "tool",
				"content": []any{
					map[string]any{"type": "tool-result", "toolCallId": "tc1", "isError": true},
				},
			},
			map[string]any{"id": "m4", "role": "user", "content": "delta echo"},
			map[string]any{
				"id":      "m5",
				"role":    "assistant",
				"model":   "gpt-fixture",
				"content": "foxtrot done",
				"usage": map[string]any{
					"input_tokens":        60,
					"cached_input_tokens": 15,
					"output_tokens":       25,
				},
			},
		},
		obsolete: []any{
			map[string]any{"role": "user", "content": "obsolete unreachable message words"},
		},
		sidecar: map[string]any{
			"isSubagent":      false,
			"hasConversation": true,
			"updatedAtMs":     updated,
		},
	})
	// Subagent and out-of-year chats must be skipped.
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/workspace/secret-project", cursorCLIFixture{
		id:        "chat-subagent",
		createdAt: created,
		subagent:  true,
		messages:  []any{map[string]any{"role": "user", "content": "subagent prompt"}},
	})
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/workspace/secret-project", cursorCLIFixture{
		id:        "chat-sidecar-subagent",
		createdAt: created,
		messages:  []any{map[string]any{"role": "user", "content": "sidecar subagent prompt"}},
		sidecar:   map[string]any{"isSubagent": true},
	})
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/workspace/secret-project", cursorCLIFixture{
		id:        "chat-2025",
		createdAt: ms("2025-12-31 12:00"),
		messages:  []any{map[string]any{"role": "user", "content": "last year words"}},
	})

	r, data := collect(t, home)
	u, ok := r.Agents["cursor"]
	if !ok {
		t.Fatalf("missing cursor stats: %+v", r.Agents)
	}
	if u.Sessions != 1 || u.MessagesFromMe != 2 || u.WordsFromMe != 5 || u.Events != 2 || u.LongestBackAndForth != 4 || u.LongestFocusMinutes != 25 || u.FirstDate != "2026-04-10" {
		t.Fatalf("cursor stats %+v", u)
	}
	if u.Tokens == nil || *u.Tokens != (Tokens{Input: 145, Output: 65, CacheRead: 35, CacheWrite: 10, Total: 255}) {
		t.Fatalf("cursor tokens %+v", u.Tokens)
	}
	if got := u.TokensByModel["claude-fixture-1"]; got != (Tokens{Input: 100, Output: 40, CacheRead: 20, CacheWrite: 10, Total: 170}) {
		t.Fatalf("claude-fixture-1 tokens %+v", got)
	}
	if got := u.TokensByModel["gpt-fixture"]; got != (Tokens{Input: 45, Output: 25, CacheRead: 15, Total: 85}) {
		t.Fatalf("gpt-fixture tokens %+v", got)
	}
	if slices.Contains(u.Unavailable, "tokens") {
		t.Fatalf("tokens should be available when recorded: %+v", u.Unavailable)
	}
	if u.Models == nil || u.Models.Uses != 1 || u.Models.Top != "gpt-fixture" {
		t.Fatalf("models %+v", u.Models)
	}
	if u.Signals[SignalToolCalls] != 1 || u.Signals[SignalToolErrors] != 1 || u.Signals[SignalUnfinished] != 0 {
		t.Fatalf("signals %+v", u.Signals)
	}
	// Privacy: no transcript text, chat id, title, cwd, or paths in JSON output.
	out := string(data)
	for _, leak := range []string{"chat-cli-1", "alpha", "bravo", "delta", "foxtrot", "secret-project", "secret-chat-title", "obsolete", home} {
		if strings.Contains(out, leak) {
			t.Errorf("output leaked %q", leak)
		}
	}
	// Determinism.
	_, second := collect(t, home)
	if !bytes.Equal(data, second) {
		t.Fatal("output not deterministic")
	}
}

func TestCursorCLINoTokensMarksUnavailable(t *testing.T) {
	home := t.TempDir()
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/workspace/a", cursorCLIFixture{
		id:        "chat-no-tokens",
		createdAt: ms("2026-05-01 10:00"),
		model:     "cursor-fixture",
		messages: []any{
			map[string]any{"role": "user", "content": "one two three"},
			map[string]any{"role": "assistant", "content": "ok"},
		},
	})
	r, _ := collect(t, home)
	u := r.Agents["cursor"]
	if u.Sessions != 1 || u.MessagesFromMe != 1 || u.WordsFromMe != 3 {
		t.Fatalf("cursor %+v", u)
	}
	if u.Tokens != nil || !slices.Contains(u.Unavailable, "tokens") {
		t.Fatalf("expected tokens unavailable, got tokens=%+v unavailable=%v", u.Tokens, u.Unavailable)
	}
	if u.Models == nil || u.Models.Top != "cursor-fixture" {
		t.Fatalf("expected fallback model from meta.lastUsedModel, got %+v", u.Models)
	}
}

func TestCursorCLIDedupeAcrossHomesAndIDE(t *testing.T) {
	home := t.TempDir()
	created := ms("2026-06-15 11:00")

	// Same chat in ~/.cursor (shorter copy) and Fennec native home (continued copy,
	// different cwd bucket as happens after cloud migration). Longer copy must win
	// and tokens must be counted once.
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/local/repo", cursorCLIFixture{
		id:        "shared-chat",
		createdAt: created,
		messages: []any{
			map[string]any{"role": "user", "content": "one two"},
			map[string]any{"role": "assistant", "content": "reply one", "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}},
		},
	})
	writeCursorCLIStore(t, filepath.Join(home, ".local/fennec/native/cursor"), "/cloud/workspace", cursorCLIFixture{
		id:        "shared-chat",
		createdAt: created,
		messages: []any{
			map[string]any{"role": "user", "content": "one two"},
			map[string]any{"role": "assistant", "content": "reply one", "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}},
			map[string]any{"role": "user", "content": "three four five"},
			map[string]any{"role": "assistant", "content": "reply two", "usage": map[string]any{"input_tokens": 20, "output_tokens": 10}},
		},
	})
	// Identical copy in native-logins/<acct>/cursor plus a distinct chat there.
	writeCursorCLIStore(t, filepath.Join(home, ".local/fennec/native-logins/acct-a/cursor"), "/cloud/workspace", cursorCLIFixture{
		id:        "shared-chat",
		createdAt: created,
		messages: []any{
			map[string]any{"role": "user", "content": "one two"},
			map[string]any{"role": "assistant", "content": "reply one", "usage": map[string]any{"input_tokens": 10, "output_tokens": 5}},
			map[string]any{"role": "user", "content": "three four five"},
			map[string]any{"role": "assistant", "content": "reply two", "usage": map[string]any{"input_tokens": 20, "output_tokens": 10}},
		},
	})
	writeCursorCLIStore(t, filepath.Join(home, ".local/fennec/native-logins/acct-a/cursor"), "/cloud/other", cursorCLIFixture{
		id:        "native-login-only",
		createdAt: ms("2026-06-16 12:00"),
		messages: []any{
			map[string]any{"role": "user", "content": "six"},
			map[string]any{"role": "assistant", "content": "ok"},
		},
	})

	// Same conversation ID in both IDE state.vscdb and CLI store.db must count once.
	cursorStore(t, home, map[string]string{
		"composerData:ide-and-cli": `{"composerId":"ide-and-cli","createdAt":1}`,
		"bubbleId:ide-and-cli:b1":  `{"type":1,"createdAt":"` + at("2026-06-17 09:00") + `","text":"seven eight"}`,
		"bubbleId:ide-and-cli:b2":  `{"type":2,"createdAt":"` + at("2026-06-17 09:05") + `","text":"ide reply"}`,
	})
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/local/repo", cursorCLIFixture{
		id:        "ide-and-cli",
		createdAt: ms("2026-06-17 09:00"),
		messages: []any{
			map[string]any{"role": "user", "content": "seven eight"},
			map[string]any{"role": "assistant", "content": "ide reply"},
		},
	})

	r, _ := collect(t, home)
	u := r.Agents["cursor"]
	// 3 unique sessions: shared-chat (2 user msgs, 5 words, 45 tokens),
	// native-login-only (1 user msg, 1 word), ide-and-cli (1 user msg, 2 words).
	if u.Sessions != 3 || u.MessagesFromMe != 4 || u.WordsFromMe != 8 {
		t.Fatalf("deduped cursor stats %+v", u)
	}
	if u.Tokens == nil || u.Tokens.Total != 45 || u.Tokens.Input != 30 || u.Tokens.Output != 15 {
		t.Fatalf("deduped cursor tokens %+v", u.Tokens)
	}
}

func TestCursorCLIConfigDirOverride(t *testing.T) {
	home := t.TempDir()
	override := t.TempDir()
	writeCursorCLIStore(t, filepath.Join(home, ".cursor"), "/repo", cursorCLIFixture{
		id:        "default-home-chat",
		createdAt: ms("2026-07-01 10:00"),
		messages: []any{
			map[string]any{"role": "user", "content": "from default home"},
			map[string]any{"role": "assistant", "content": "ok"},
		},
	})
	writeCursorCLIStore(t, override, "/repo", cursorCLIFixture{
		id:        "override-chat",
		createdAt: ms("2026-07-02 10:00"),
		messages: []any{
			map[string]any{"role": "user", "content": "from override dir only"},
			map[string]any{"role": "assistant", "content": "ok"},
		},
	})

	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CURSOR_CONFIG_DIR", override)
	r := Collect(home, Options{Year: 2026, Location: loc})
	u := r.Agents["cursor"]
	if u.Sessions != 1 || u.MessagesFromMe != 1 || u.WordsFromMe != 4 || u.FirstDate != "2026-07-02" {
		t.Fatalf("override cursor stats %+v", u)
	}
}

func TestCursorCLISkipsCorruptLockedAndUnreadableStores(t *testing.T) {
	home := t.TempDir()
	cfg := filepath.Join(home, ".cursor")
	chats := filepath.Join(cfg, "chats", md5Bucket("/repo"))
	// 1. Valid CLI chat.
	writeCursorCLIStore(t, cfg, "/repo", cursorCLIFixture{
		id:        "valid-chat",
		createdAt: ms("2026-08-01 10:00"),
		messages: []any{
			map[string]any{"role": "user", "content": "hello world"},
			map[string]any{"role": "assistant", "content": "hi"},
		},
	})
	// 2. Empty 0-byte store.db.
	emptyDir := filepath.Join(chats, "empty-chat")
	os.MkdirAll(emptyDir, 0700)
	os.WriteFile(filepath.Join(emptyDir, "store.db"), nil, 0600)
	// 3. Corrupt garbage store.db.
	corruptDir := filepath.Join(chats, "corrupt-chat")
	os.MkdirAll(corruptDir, 0700)
	os.WriteFile(filepath.Join(corruptDir, "store.db"), []byte("not a sqlite db"), 0600)
	// 4. Valid SQLite DB with invalid hex metadata.
	badMetaDir := filepath.Join(chats, "bad-meta-chat")
	os.MkdirAll(badMetaDir, 0700)
	badDB, err := runtime.OpenCursorDB(filepath.Join(badMetaDir, "store.db"), false)
	if err != nil {
		t.Fatal(err)
	}
	badDB.Exec("CREATE TABLE meta(key TEXT PRIMARY KEY,value TEXT); CREATE TABLE blobs(id TEXT PRIMARY KEY,data BLOB); INSERT INTO meta VALUES('0','zzzz')")
	badDB.Close()
	// 5. Locked store.db (exclusive transaction held open).
	lockedFile := writeCursorCLIStore(t, cfg, "/repo", cursorCLIFixture{
		id:        "locked-chat",
		createdAt: ms("2026-08-02 10:00"),
		messages:  []any{map[string]any{"role": "user", "content": "locked words"}},
	})
	lockDB, err := sql.Open("sqlite", lockedFile)
	if err != nil {
		t.Fatal(err)
	}
	lockDB.SetMaxOpenConns(1)
	defer lockDB.Close()
	if _, err := lockDB.Exec("PRAGMA journal_mode=DELETE"); err != nil {
		t.Fatal(err)
	}
	if _, err := lockDB.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer lockDB.Exec("ROLLBACK")

	// 6. Unreadable store.db (when not root).
	if os.Geteuid() != 0 {
		unreadableDir := filepath.Join(chats, "unreadable-chat")
		os.MkdirAll(unreadableDir, 0700)
		os.WriteFile(filepath.Join(unreadableDir, "store.db"), []byte("x"), 0000)
		defer os.Chmod(filepath.Join(unreadableDir, "store.db"), 0600)
	}
	// 7. Another agent's source must stay intact.
	write(t, filepath.Join(home, ".claude/projects/p/s1.jsonl"), claudeUser("u1", "2026-08-03 10:00", "claude survives"))

	keepTimeout := cursorStoreTimeout
	cursorStoreTimeout = 150 * time.Millisecond
	defer func() { cursorStoreTimeout = keepTimeout }()

	r, _ := collect(t, home)
	u := r.Agents["cursor"]
	if u.Sessions != 1 || u.MessagesFromMe != 1 || u.WordsFromMe != 2 {
		t.Fatalf("cursor stats %+v", u)
	}
	if c := r.Agents["claude"]; c.Sessions != 1 || c.WordsFromMe != 2 {
		t.Fatalf("claude broken by bad cursor stores: %+v", c)
	}
}
