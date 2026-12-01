package wrapped

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A Cursor workspace resolves to its folder through workspace.json, so it
// groups with other agents' sessions in that folder; the base name is kept
// only with FolderNames, and session IDs carry no path.
func TestCollectSessionsResolvesCursorWorkspaces(t *testing.T) {
	home := t.TempDir()
	cwd := "/Users/fixture-person/area/clientproj"
	write(t, filepath.Join(home, ".claude/projects/p1/sess-aaaa.jsonl"),
		`{"type":"user","uuid":"u1","cwd":"`+cwd+`","timestamp":"`+at("2026-03-02 09:00")+`","message":{"role":"user","content":"alpha bravo 修复"}}`)
	storage := filepath.Join(home, filepath.Dir(filepath.Dir(cursorStores[0])), "workspaceStorage")
	write(t, filepath.Join(storage, "ws-1", "workspace.json"), `{"folder":"file://`+cwd+`"}`)
	if err := os.MkdirAll(filepath.Join(storage, "ws-2"), 0700); err != nil {
		t.Fatal(err)
	}
	cursorStore(t, home, map[string]string{
		"composerData:comp-1": `{"composerId":"comp-1","createdAt":1,"workspaceIdentifier":{"id":"ws-1"}}`,
		"composerData:comp-2": `{"composerId":"comp-2","createdAt":1,"workspaceIdentifier":{"id":"ws-2"}}`,
		"bubbleId:comp-1:b1":  `{"type":1,"createdAt":"` + at("2026-03-03 10:00") + `","text":"charlie"}`,
		"bubbleId:comp-1:b2":  `{"type":2,"createdAt":"` + at("2026-03-03 10:01") + `","text":"reply"}`,
		"bubbleId:comp-2:b1":  `{"type":1,"createdAt":"` + at("2026-03-04 10:00") + `","text":"delta"}`,
	})
	for _, names := range []bool{false, true} {
		got := CollectSessions(home, SessionOptions{Year: 2026, Location: loc, FolderNames: names})
		if len(got) != 3 {
			t.Fatalf("sessions = %+v", got)
		}
		claude, ws1, ws2 := got[0], got[1], got[2]
		if claude.ID != "sess-aaaa" || ws1.ID != "comp-1" || ws2.ID != "comp-2" {
			t.Fatalf("ids = %q %q %q", claude.ID, ws1.ID, ws2.ID)
		}
		if claude.Project == "" || ws1.Project != claude.Project || !ws1.FolderBacked || ws2.FolderBacked || ws2.Project == "" {
			t.Fatalf("projects = %+v", got)
		}
		if claude.UserWords[0] != 4 || len(ws1.Messages) != 1 || ws1.Messages[0].AgentDone == 0 {
			t.Fatalf("words/messages = %v %+v", claude.UserWords, ws1.Messages)
		}
		want := ""
		if names {
			want = "clientproj"
		}
		if claude.FolderName != want || ws1.FolderName != want || ws2.FolderName != "" {
			t.Fatalf("names=%v: %q %q %q", names, claude.FolderName, ws1.FolderName, ws2.FolderName)
		}
		for _, s := range got {
			if strings.Contains(s.ID+s.FolderName+s.Project, "/") {
				t.Fatalf("path leaked: %+v", s)
			}
		}
	}
}
