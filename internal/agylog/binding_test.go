package agylog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestBindingSurvivesResumeWithoutDirectoryLookup(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(Dir(home), "brain", "conversation-original", ".system_generated/logs/transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{"type": "USER_INPUT", "content": "Read /state/files/t1/fennec-prompt-1163.md"})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	binding := Binding{Conversation: "conversation-original", Directory: "/shared", Origin: "original-session", Terminal: "t1"}
	for _, session := range []string{"original-session", "resumed-session", "second-resume"} {
		if err := Save(home, session, binding); err != nil {
			t.Fatal(err)
		}
		got, err := Transcript(home, "/shared", session, "new-terminal")
		if err != nil || got != path {
			t.Fatalf("session %s: got %q, %v", session, got, err)
		}
	}
	if _, err := Resolve(home, "/other", "resumed-session", "t1"); err == nil {
		t.Fatal("accepted another workspace")
	}
	foreign := binding
	foreign.Origin = "foreign-session"
	if err := Save(home, "resumed-session", foreign); err == nil {
		t.Fatal("replaced immutable binding")
	}
	if err := os.WriteFile(path, []byte(`{"type":"USER_INPUT","content":"another thread"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(home, "/shared", "resumed-session", "t1"); err == nil {
		t.Fatal("accepted mismatched native transcript")
	}
}
