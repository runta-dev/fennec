package chatlog

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func claudeUser(text string) string {
	return `{"type":"user","timestamp":"2026-11-30T10:00:00Z","message":{"role":"user","content":"` + text + `"}}` + "\n"
}

// FEN-279: Since starts at the log's end, then returns only what was added,
// and reads a new conversation's log from its start.
func TestSinceReadsOnlyNewLines(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.jsonl")
	os.WriteFile(first, []byte(claudeUser("old history")), 0600)
	r := Local()
	key := "t1/0123456789abcdef0123456789abcdef"
	r.paths, r.pathsAt = map[string]string{key: first}, map[string]time.Time{key: time.Now()}

	items, c, err := r.Since("t1", "0123456789abcdef0123456789abcdef", Cursor{})
	if err != nil || len(items) != 0 || c.Path != first || c.Offset == 0 {
		t.Fatal(items, c, err)
	}
	f, _ := os.OpenFile(first, os.O_APPEND|os.O_WRONLY, 0600)
	f.WriteString(claudeUser("typed in the TUI"))
	f.Close()
	items, c, err = r.Since("t1", "0123456789abcdef0123456789abcdef", c)
	if err != nil || len(items) != 1 || items[0].Kind != "user" || items[0].Text != "typed in the TUI" {
		t.Fatalf("%+v %v", items, err)
	}
	items, c, _ = r.Since("t1", "0123456789abcdef0123456789abcdef", c)
	if len(items) != 0 {
		t.Fatalf("read twice: %+v", items)
	}

	second := filepath.Join(dir, "b.jsonl")
	os.WriteFile(second, []byte(claudeUser("after /clear")), 0600)
	r.paths[key], r.pathsAt[key] = second, time.Now()
	items, c, err = r.Since("t1", "0123456789abcdef0123456789abcdef", c)
	if err != nil || len(items) != 1 || items[0].Text != "after /clear" || c.Path != second {
		t.Fatalf("%+v %+v %v", items, c, err)
	}
}
