package cursorlog

import (
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/runtime"
)

// Every chat below is synthetic, in the store.db schema that
// internal/runtime ReadCursorStore reads.

const chat = "0b7c5a1e-2f3d-4c5b-8a9e-1d2c3b4a5f6e"

// writeChat (re)writes a chat's database: each message a JSON blob, the root
// a protobuf list of their hashes, meta naming the root.
func writeChat(t *testing.T, config, cwd, id string, messages []any, sidecar map[string]any) string {
	t.Helper()
	sum := md5.Sum([]byte(cwd))
	dir := filepath.Join(config, "chats", hex.EncodeToString(sum[:]), id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "store.db")
	db, err := runtime.OpenCursorDB(file, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE IF NOT EXISTS blobs(id TEXT PRIMARY KEY,data BLOB); CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY,value TEXT)"); err != nil {
		t.Fatal(err)
	}
	put := func(data []byte) []byte {
		sum := sha256.Sum256(data)
		if _, err := db.Exec("INSERT OR REPLACE INTO blobs VALUES(?,?)", hex.EncodeToString(sum[:]), data); err != nil {
			t.Fatal(err)
		}
		return sum[:]
	}
	var root []byte
	for _, message := range messages {
		raw, _ := json.Marshal(message)
		hash := put(raw)
		root = append(append(root, 0x0a, byte(len(hash))), hash...)
	}
	meta, _ := json.Marshal(map[string]any{"agentId": id, "latestRootBlobId": hex.EncodeToString(put(root)), "createdAt": 1796489842355, "name": "Git Pull Linux"})
	if _, err := db.Exec("INSERT OR REPLACE INTO meta VALUES('0',?)", hex.EncodeToString(meta)); err != nil {
		t.Fatal(err)
	}
	if sidecar != nil {
		raw, _ := json.Marshal(sidecar)
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return file
}

func lines(t *testing.T, path string) []map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]json.RawMessage
	for _, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
		var record map[string]json.RawMessage
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		out = append(out, record)
	}
	return out
}

func TestExportAppendsNewMessagesAndStartsOverOnRewrite(t *testing.T) {
	home, config, cwd := t.TempDir(), t.TempDir(), "/root/.fen/center-bush"
	first := []any{
		map[string]any{"role": "system", "content": "instructions"},
		map[string]any{"id": "m1", "role": "user", "content": "<user_query>git pull</user_query>"},
		map[string]any{"id": "m2", "role": "assistant", "content": []any{map[string]any{"type": "tool-call", "toolName": "Shell", "args": map[string]any{"command": "git pull"}}}},
		map[string]any{"id": "m3", "role": "tool", "content": []any{map[string]any{"type": "tool-result", "toolCallId": "t1"}}},
	}
	writeChat(t, config, cwd, chat, first, nil)
	path, err := Transcript(home, config, cwd)
	if err != nil || path != filepath.Join(Dir(home), chat+".0.jsonl") || !IsExport(path) {
		t.Fatal(path, err)
	}
	got := lines(t, path)
	if len(got) != 2 || string(got[0]["type"]) != `"cursor.message"` || got[0]["timestamp"] != nil {
		t.Fatalf("first export: %v", got)
	}
	before, _ := os.ReadFile(path)

	// The reply comes in: appended, stamped when it was first seen.
	time.Sleep(10 * time.Millisecond)
	writeChat(t, config, cwd, chat, append(first, map[string]any{"id": "m4", "role": "assistant", "content": "Already up to date."}), nil)
	if err := Refresh(home, path); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	if !bytes.HasPrefix(after, before) {
		t.Fatalf("the export was not appended to:\n%s\n%s", before, after)
	}
	got = lines(t, path)
	if len(got) != 3 || got[2]["timestamp"] == nil || !strings.Contains(string(got[2]["message"]), "Already up to date.") {
		t.Fatalf("after the reply: %v", got)
	}
	// Nothing changed: the same file, as it was.
	if again, err := Transcript(home, config, cwd); err != nil || again != path {
		t.Fatal(again, err)
	}

	// Cursor rewrote an earlier message: a new file, and the old one is gone.
	time.Sleep(10 * time.Millisecond)
	writeChat(t, config, cwd, chat, []any{map[string]any{"id": "m1", "role": "user", "content": "<user_query>git pull --rebase</user_query>"}}, nil)
	if err := Refresh(home, path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("the old export is still there: %v", err)
	}
	next, err := Transcript(home, config, cwd)
	if err != nil || next != filepath.Join(Dir(home), chat+".1.jsonl") {
		t.Fatal(next, err)
	}
	if got = lines(t, next); len(got) != 1 || !strings.Contains(string(got[0]["message"]), "--rebase") {
		t.Fatalf("second generation: %v", got)
	}
}

func TestNewestChatOfTheFolder(t *testing.T) {
	config, cwd := t.TempDir(), "/root/.fen/cubby-echo"
	if Newest(config, cwd) != "" {
		t.Fatal("a folder without chats has one")
	}
	old := writeChat(t, config, cwd, "11111111-aaaa", []any{map[string]any{"role": "user", "content": "old"}}, nil)
	newer := writeChat(t, config, cwd, "22222222-bbbb", []any{map[string]any{"role": "user", "content": "new"}}, nil)
	sub := writeChat(t, config, cwd, "33333333-cccc", []any{map[string]any{"role": "user", "content": "subagent"}}, map[string]any{"isSubagent": true})
	past := time.Now().Add(-time.Hour)
	os.Chtimes(old, past, past)
	os.Chtimes(newer, past.Add(time.Minute), past.Add(time.Minute))
	_ = sub // newest of all, but a subagent's
	if got := Newest(config, cwd); got != newer {
		t.Fatalf("got %s, want %s", got, newer)
	}
	if got := Newest(config, "/root/.fen/other"); got != "" {
		t.Fatalf("another folder's chat: %s", got)
	}
	if Newest("relative", cwd) != "" || Newest(config, "relative") != "" {
		t.Fatal("relative paths accepted")
	}
}

func TestRefreshOnlyTouchesExports(t *testing.T) {
	home := t.TempDir()
	for _, path := range []string{"/etc/passwd", filepath.Join(Dir(home), "x.jsonl"), filepath.Join(home, "elsewhere", chat+".0.jsonl")} {
		if Refresh(home, path) == nil {
			t.Fatalf("refreshed %s", path)
		}
	}
	// An export nobody made yet has nothing to refresh.
	if err := Refresh(home, filepath.Join(Dir(home), chat+".0.jsonl")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]bool{
		"/root/.local/fennec/cursor-transcripts/" + chat + ".0.jsonl":    true,
		"/root/.local/fennec/cursor-transcripts/" + chat + ".jsonl":      false,
		"/root/.local/fennec/cursor-transcripts/../" + chat + ".0.jsonl": false,
		"relative/.local/fennec/cursor-transcripts/" + chat + ".0.jsonl": false,
	} {
		if IsExport(path) != want {
			t.Fatalf("IsExport(%s) = %v", path, !want)
		}
	}
}
