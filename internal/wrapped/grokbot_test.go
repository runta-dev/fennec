package wrapped

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type grokBotRow struct {
	table string
	key   string
	value []byte
}

func writeGrokBotSession(t *testing.T, baseDir, folder string, meta map[string]any, rows []grokBotRow, walMode bool) (string, *sql.DB) {
	t.Helper()
	sessionDir := filepath.Join(baseDir, "agent-host-daemon", "sessions", folder)
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	rawMeta, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sessionDir, "meta.json"), rawMeta, 0600); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(sessionDir, "session.sqlite")
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: dbPath}).String())
	if err != nil {
		t.Fatal(err)
	}
	if walMode {
		if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
			db.Close()
			t.Fatal(err)
		}
		if _, err := db.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		"CREATE TABLE ItemTable (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB)",
		"CREATE TABLE cursorDiskKV (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	for _, r := range rows {
		table := r.table
		if table == "" {
			table = "cursorDiskKV"
		}
		if _, err := db.Exec("INSERT INTO "+table+" (key, value) VALUES (?, ?)", r.key, r.value); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if walMode {
		return sessionDir, db
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return sessionDir, nil
}

func TestGrokBotCollect(t *testing.T) {
	home := t.TempDir()
	grokDir := filepath.Join(home, ".grok")

	// Session 1: active in 2026, mixed string/array content, binary rows,
	// tool/system roles, duplicate id, and model fingerprint.
	writeGrokBotSession(t, grokDir, "uuid-1", map[string]any{
		"schemaVersion":       1,
		"sessionId":           "uuid-1",
		"origin":              "desktop",
		"createdAtMs":         ms("2026-06-10 10:00"),
		"updatedAtMs":         ms("2026-06-10 10:20"),
		"title":               "secret-title-one",
		"isArchived":          false,
		"workspacePaths":      []string{"/secret/workspace/repo"},
		"latestRootBlobIdHex": "deadbeef01",
		"marksAtMs":           map[string]int64{"lastRead": ms("2026-06-10 10:20")},
	}, []grokBotRow{
		{table: "ItemTable", key: "agentHost:state", value: []byte(`{"role":"user","content":"should ignore agentHost"}`)},
		{key: "agentKv:blob:00bin", value: []byte{0x00, 0x01, 0x02, 0xff, 0xfe}},
		{key: "agentKv:blob:01badbrace", value: []byte("{not valid json\x00")},
		{key: "agentKv:blob:02sys", value: []byte(`{"id":"m0","role":"system","content":"system prompt","providerOptions":{"cursor":{"systemPromptFingerprint":{"model":"grok-4.7"}}}}`)},
		{key: "agentKv:blob:03sys2", value: []byte(`{"id":"m0b","role":"system","content":"system prompt 2","providerOptions":{"cursor":{"systemPromptFingerprint":{"model":"grok-4.7"}}}}`)},
		{key: "agentKv:blob:04u1", value: []byte(`{"id":"m1","role":"user","content":"alpha bravo charlie"}`)},
		{key: "agentKv:blob:05a1", value: []byte(`{"id":"m2","role":"assistant","content":"reply one"}`)},
		{key: "agentKv:blob:06t1", value: []byte(`{"id":"m3","role":"tool","content":"tool output words"}`)},
		{key: "agentKv:blob:07u2", value: []byte(`{"id":"m4","role":"user","content":[{"type":"text","text":"delta echo"},{"type":"image","image":"secret-image-bytes"},{"type":"text","text":"foxtrot"}]}`)},
		{key: "agentKv:blob:08a2", value: []byte(`{"id":"m5","role":"assistant","content":[{"type":"tool-call","toolName":"bash"}]}`)},
		{table: "ItemTable", key: "agentKv:blob:09dup", value: []byte(`{"id":"m1","role":"user","content":"alpha bravo charlie"}`)},
	}, false)

	// Session 2: active on a second day in 2026, stored in ItemTable, no model.
	writeGrokBotSession(t, grokDir, "uuid-2", map[string]any{
		"schemaVersion":       1,
		"sessionId":           "uuid-2",
		"origin":              "desktop",
		"createdAtMs":         ms("2026-06-15 15:00"),
		"updatedAtMs":         ms("2026-06-15 15:00"),
		"title":               "secret-title-two",
		"isArchived":          false,
		"workspacePaths":      []string{"/secret/workspace/repo"},
		"latestRootBlobIdHex": "deadbeef02",
	}, []grokBotRow{
		{table: "ItemTable", key: "agentKv:blob:10u1", value: []byte(`{"role":"user","content":"golf hotel"}`)},
		{table: "ItemTable", key: "agentKv:blob:11a1", value: []byte(`{"role":"assistant","content":"ok"}`)},
	}, false)

	// Session 3: archived in 2026 -> skipped.
	writeGrokBotSession(t, grokDir, "uuid-archived", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-archived",
		"createdAtMs":   ms("2026-06-20 11:00"),
		"updatedAtMs":   ms("2026-06-20 11:10"),
		"isArchived":    true,
	}, []grokBotRow{
		{key: "agentKv:blob:20u1", value: []byte(`{"role":"user","content":"archived words"}`)},
	}, false)

	// Session 4: out-of-year (2025) -> skipped.
	writeGrokBotSession(t, grokDir, "uuid-old", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-old",
		"createdAtMs":   ms("2025-12-20 11:00"),
		"updatedAtMs":   ms("2025-12-20 11:30"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:30u1", value: []byte(`{"role":"user","content":"old year words"}`)},
	}, false)

	r, first := collect(t, home)
	_, second := collect(t, home)
	if !bytes.Equal(first, second) {
		t.Fatal("output differs between runs")
	}

	gb, ok := r.Agents["grokbot"]
	if !ok {
		t.Fatalf("grokbot missing from report: %+v", r.Agents)
	}
	if gb.Sessions != 2 || gb.ActiveDays != 2 || gb.MessagesFromMe != 3 || gb.WordsFromMe != 8 ||
		gb.Events != 3 || gb.LongestBackAndForth != 4 || gb.LongestFocusMinutes != 20 ||
		gb.FirstDate != "2026-06-10" || gb.LastDate != "2026-06-15" {
		t.Fatalf("grokbot stats %+v", gb)
	}
	if gb.Tokens != nil || gb.TokensByModel != nil || !slices.Contains(gb.Unavailable, "tokens") ||
		!slices.Contains(gb.Unavailable, "token_spread") || !slices.Contains(gb.Unavailable, "attention") {
		t.Fatalf("grokbot unavailable/tokens %+v", gb)
	}
	if gb.Models == nil || gb.Models.Uses != 1 || gb.Models.CountedPer != "session" || gb.Models.Top != "grok-4.7" {
		t.Fatalf("grokbot models %+v", gb.Models)
	}
	if r.Habits == nil || r.Habits.Projects == nil || r.Habits.Projects.Folders != 1 || r.Habits.Projects.Restarted != 1 {
		t.Fatalf("expected hashed workspace folder habit, got %+v", r.Habits)
	}

	out := string(first)
	for _, leak := range []string{"alpha", "bravo", "delta", "golf", "secret", "uuid-1", "uuid-2", "deadbeef", "archived", "/"} {
		if strings.Contains(out, leak) {
			t.Errorf("report leaked %q", leak)
		}
	}
}

func TestGrokBotNoModelLeavesModelsEmpty(t *testing.T) {
	home := t.TempDir()
	writeGrokBotSession(t, filepath.Join(home, ".grok"), "uuid-nomodel", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-nomodel",
		"createdAtMs":   ms("2026-08-01 09:00"),
		"updatedAtMs":   ms("2026-08-01 09:05"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"u1","role":"user","content":"one two","providerOptions":"not-an-object"}`)},
		{key: "agentKv:blob:2", value: []byte(`{"id":"a1","role":"assistant","content":"done","providerOptions":{"cursor":{}}}`)},
	}, false)

	r, _ := collect(t, home)
	gb := r.Agents["grokbot"]
	if gb.Sessions != 1 || gb.MessagesFromMe != 1 || gb.WordsFromMe != 2 || gb.Models != nil || !slices.Contains(gb.Unavailable, "models") {
		t.Fatalf("expected empty/unavailable models, got %+v", gb)
	}
}

func TestGrokBotWALReadOnlyAndNoSidecars(t *testing.T) {
	home := t.TempDir()
	grokDir := filepath.Join(home, ".grok")

	// Active WAL database: writer stays open so -wal/-shm hold uncheckpointed rows.
	walDir, writerDB := writeGrokBotSession(t, grokDir, "uuid-wal", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-wal",
		"createdAtMs":   ms("2026-09-01 10:00"),
		"updatedAtMs":   ms("2026-09-01 10:15"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"w1","role":"user","content":"wal message words"}`)},
		{key: "agentKv:blob:2", value: []byte(`{"id":"w2","role":"assistant","content":"wal reply"}`)},
	}, true)
	defer writerDB.Close()

	walFile := filepath.Join(walDir, "session.sqlite-wal")
	walBefore, err := os.Stat(walFile)
	if err != nil || walBefore.Size() == 0 {
		t.Fatalf("expected non-empty -wal file before read: stat=%v err=%v", walBefore, err)
	}

	// Cleanly closed WAL-mode database: no -wal or -shm files on disk, and
	// none should be created next to it when scanning.
	closedWALDir, closedWALDB := writeGrokBotSession(t, grokDir, "uuid-closed-wal", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-closed-wal",
		"createdAtMs":   ms("2026-09-02 10:00"),
		"updatedAtMs":   ms("2026-09-02 10:05"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"c1","role":"user","content":"clean words"}`)},
	}, true)
	if _, err := closedWALDB.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		t.Fatal(err)
	}
	if err := closedWALDB.Close(); err != nil {
		t.Fatal(err)
	}
	// Ensure no stale sidecars exist before read and verify header is still WAL.
	os.Remove(filepath.Join(closedWALDir, "session.sqlite-wal"))
	os.Remove(filepath.Join(closedWALDir, "session.sqlite-shm"))
	if !sqliteHeaderIsWAL(filepath.Join(closedWALDir, "session.sqlite")) {
		t.Fatal("expected closed WAL fixture to have WAL header")
	}

	listNames := func(dir string) []string {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		return names
	}
	cleanBefore := listNames(closedWALDir)

	r, _ := collect(t, home)
	gb := r.Agents["grokbot"]
	if gb.Sessions != 2 || gb.MessagesFromMe != 2 || gb.WordsFromMe != 5 {
		t.Fatalf("expected WAL + clean sessions collected, got %+v", gb)
	}

	// Verify -wal was not checkpointed/shrunk and clean dir gained no sidecar files.
	walAfter, err := os.Stat(walFile)
	if err != nil || walAfter.Size() != walBefore.Size() {
		t.Fatalf("WAL file modified by read-only scan: before=%d after=%v err=%v", walBefore.Size(), walAfter, err)
	}
	cleanAfter := listNames(closedWALDir)
	if !slices.Equal(cleanBefore, cleanAfter) {
		t.Fatalf("sidecar files created next to db: before=%v after=%v", cleanBefore, cleanAfter)
	}
}

func TestGrokBotSkipsCorruptAndLockedDBs(t *testing.T) {
	keepTimeout := grokBotBusyTimeoutMS
	grokBotBusyTimeoutMS = 50
	defer func() { grokBotBusyTimeoutMS = keepTimeout }()

	home := t.TempDir()
	grokDir := filepath.Join(home, ".grok")

	// Corrupt DB session.
	corruptDir := filepath.Join(grokDir, "agent-host-daemon", "sessions", "uuid-corrupt")
	if err := os.MkdirAll(corruptDir, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(corruptDir, "meta.json"),
		`{"schemaVersion":1,"sessionId":"uuid-corrupt","createdAtMs":1780000000000,"updatedAtMs":1780000060000,"isArchived":false}`)
	if err := os.WriteFile(filepath.Join(corruptDir, "session.sqlite"), []byte("this is not a sqlite database"), 0600); err != nil {
		t.Fatal(err)
	}

	// Exclusively locked DB session.
	lockedDir, _ := writeGrokBotSession(t, grokDir, "uuid-locked", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-locked",
		"createdAtMs":   ms("2026-07-01 10:00"),
		"updatedAtMs":   ms("2026-07-01 10:10"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"l1","role":"user","content":"locked words"}`)},
	}, false)
	locker, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: filepath.Join(lockedDir, "session.sqlite")}).String())
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close()
	if _, err := locker.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer locker.Exec("ROLLBACK")

	// Valid session alongside the corrupt and locked ones.
	writeGrokBotSession(t, grokDir, "uuid-good", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-good",
		"createdAtMs":   ms("2026-07-02 10:00"),
		"updatedAtMs":   ms("2026-07-02 10:05"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"g1","role":"user","content":"still works"}`)},
	}, false)

	r, _ := collect(t, home)
	gb := r.Agents["grokbot"]
	if gb.Sessions != 1 || gb.MessagesFromMe != 1 || gb.WordsFromMe != 2 {
		t.Fatalf("expected only valid session collected, got %+v", gb)
	}
}

func TestGrokBotHomesEnvAndDetect(t *testing.T) {
	home := t.TempDir()
	envGrokHome := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CURSOR_CONFIG_DIR", "")
	t.Setenv("GROK_HOME", envGrokHome)

	// Session in Fennec native grok home.
	writeGrokBotSession(t, filepath.Join(home, ".local/fennec/native/grok"), "uuid-native", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-native",
		"createdAtMs":   ms("2026-04-01 10:00"),
		"updatedAtMs":   ms("2026-04-01 10:05"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"n1","role":"user","content":"native home"}`)},
	}, false)

	// Session in $GROK_HOME, plus a duplicate of uuid-native to verify dedupe.
	writeGrokBotSession(t, envGrokHome, "uuid-env", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-env",
		"createdAtMs":   ms("2026-04-02 10:00"),
		"updatedAtMs":   ms("2026-04-02 10:05"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"e1","role":"user","content":"env home words"}`)},
	}, false)
	writeGrokBotSession(t, envGrokHome, "uuid-native-copy", map[string]any{
		"schemaVersion": 1,
		"sessionId":     "uuid-native",
		"createdAtMs":   ms("2026-04-01 10:00"),
		"updatedAtMs":   ms("2026-04-01 10:05"),
		"isArchived":    false,
	}, []grokBotRow{
		{key: "agentKv:blob:1", value: []byte(`{"id":"n1","role":"user","content":"native home"}`)},
	}, false)

	found := Detect(home)
	if !slices.Equal(found, []string{"grokbot"}) {
		t.Fatalf("Detect found %v, want [grokbot]", found)
	}
	if AgentNames["grok"] != "Grok CLI" || AgentNames["grokbot"] != "Grok Bot" {
		t.Fatalf("AgentNames: grok=%q grokbot=%q", AgentNames["grok"], AgentNames["grokbot"])
	}

	r := Collect(home, Options{Year: 2026, Location: loc})
	gb := r.Agents["grokbot"]
	if gb.Sessions != 2 || gb.MessagesFromMe != 2 || gb.WordsFromMe != 5 {
		t.Fatalf("grokbot across homes %+v", gb)
	}
}
