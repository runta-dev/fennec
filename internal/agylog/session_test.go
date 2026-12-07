package agylog

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedWorkspaceTranscriptStaysWithOriginalSession(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(Dir(home), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(Dir(home), "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE conversation_summaries (conversation_id TEXT, title TEXT, workspace_uris TEXT, last_modified_time TEXT)`); err != nil {
		t.Fatal(err)
	}
	sessions := []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}
	paths := []string{}
	for index, id := range []string{"conversation-one", "conversation-two", "conversation-file"} {
		if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES (?, '', '["file:///shared"]', ?)`, id, []string{"2026-12-07T09:41:39Z", "2026-12-07T09:57:52Z", "2026-12-07T10:00:00Z"}[index]); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(Dir(home), "brain", id, ".system_generated/logs/transcript_full.jsonl")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		content := "Read /state/files/t3/fennec-prompt-1163.md"
		if index < 2 {
			content = "Handle this request: " + sessions[index]
		}
		first, _ := json.Marshal(map[string]string{"type": "USER_INPUT", "content": content})
		later, _ := json.Marshal(map[string]string{"type": "USER_INPUT", "content": sessions[0]})
		if err := os.WriteFile(path, append(append(first, '\n'), later...), 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	for index, session := range sessions {
		path, err := Transcript(home, "/shared", session, "unused")
		if err != nil || path != paths[index] {
			t.Fatalf("session %s: %q %v", session, path, err)
		}
		if _, err := os.Stat(bindingPath(home, session)); err != nil {
			t.Fatalf("first transcript read did not persist native identity: %v", err)
		}
	}
	if path, err := Transcript(home, "/shared", strings.Repeat("c", 32), "t3"); err != nil || path != paths[2] {
		t.Fatalf("file reference: %q %v", path, err)
	}
	if path, err := Transcript(home, "/shared", strings.Repeat("d", 32), "t4"); err == nil || path != "" {
		t.Fatalf("unbound session used newest: %q %v", path, err)
	}
}
