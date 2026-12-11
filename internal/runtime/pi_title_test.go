package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writePiLog(t *testing.T, dir, name string, lines ...string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPiTitleUsesTheFirstMessageOfTheNewestLog(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", "")
	home := t.TempDir()
	cwd := "/root/.fen/idle-single"
	dir := filepath.Join(home, ".local/fennec/native/pi/sessions/--root-.fen-idle-single--")
	if got := PiTitle(home, cwd); got != "" {
		t.Fatalf("no log yet: %q", got)
	}
	old := writePiLog(t, dir, "2026-12-09_a.jsonl", `{"type":"message","message":{"role":"user","content":"an older session"}}`)
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	writePiLog(t, dir, "2026-12-10_b.jsonl",
		`{"type":"session","id":"b","cwd":"/root/.fen/idle-single"}`,
		`{"type":"message","message":{"role":"user","content":[{"type":"text","text":"\n   \nCheck   eval issues 23, 17 and 25\nthen report"}]}}`,
		`{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"On it."}],"stopReason":"stop"}}`,
	)
	if got := PiTitle(home, cwd); got != "Check eval issues 23, 17 and 25" {
		t.Fatalf("title %q", got)
	}
}

func TestPiTitleReadsPiDefaultFolderAndCutsLongMessages(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", "")
	home := t.TempDir()
	long := strings.Repeat("word ", 40)
	writePiLog(t, filepath.Join(home, ".pi/agent/sessions/--root-.fen-day-airport--"), "s.jsonl",
		`{"type":"message","message":{"role":"user","content":"`+long+`"}}`)
	got := PiTitle(home, "/root/.fen/day-airport")
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != piTitleRunes {
		t.Fatalf("title %q (%d runes)", got, len([]rune(got)))
	}
}

func TestPiDefaultTitle(t *testing.T) {
	for _, c := range []struct {
		title string
		want  bool
	}{
		{"", true}, {"π", true}, {"pi", true}, {"π - idle-single", true}, {"π – idle-single", true},
		{"π - Fix the login flow", false}, {"Fix the login flow", false}, {"π - other-folder", false},
	} {
		if got := piDefaultTitle(c.title, "/root/.fen/idle-single"); got != c.want {
			t.Errorf("piDefaultTitle(%q) = %v, want %v", c.title, got, c.want)
		}
	}
}
