package runtime

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/agylog"
)

func TestAgySessionResumesFromOriginalDirectoryAcrossRuns(t *testing.T) {
	home := t.TempDir()
	original := strings.Repeat("a", 32)
	cwd := filepath.Join(home, ".fen", original)
	nativeID := "11111111-aaaa-4bbb-8ccc-000000000001"
	if err := os.MkdirAll(agylog.Dir(home), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(agylog.Dir(home), "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE conversation_summaries (conversation_id TEXT, title TEXT, workspace_uris TEXT, last_modified_time TEXT)`); err != nil {
		t.Fatal(err)
	}
	uri := url.URL{Scheme: "file", Path: cwd}
	uris, _ := json.Marshal([]string{uri.String()})
	if _, err := db.Exec(`INSERT INTO conversation_summaries VALUES (?, '', ?, '2026-12-03T10:00:00Z'), ('another-conversation', '', '["file:///other"]', '2026-12-04T10:00:00Z')`, nativeID, string(uris)); err != nil {
		t.Fatal(err)
	}
	launchDir := filepath.Join(home, ".local/fennec/launches")
	if err := os.MkdirAll(launchDir, 0700); err != nil {
		t.Fatal(err)
	}
	previous := LocalLaunch{ID: original, Agent: "agy", Device: "original-device"}
	backend := &LocalRuntime{Home: home}
	for _, nextID := range []string{strings.Repeat("b", 32), strings.Repeat("c", 32)} {
		data, _ := json.Marshal(previous)
		if err := os.WriteFile(filepath.Join(launchDir, previous.ID+".json"), data, 0600); err != nil {
			t.Fatal(err)
		}
		request := previous
		request.ID, request.ResumeFrom = nextID, previous.ID
		request.Arguments = []string{"--model", "fixture"}
		args, directory, err := backend.resumeArguments(&request, "agy")
		if err != nil || directory != cwd || !reflect.DeepEqual(args, []string{"--conversation", nativeID, "--model", "fixture"}) {
			t.Fatalf("resume: %v %s %v", args, directory, err)
		}
		foreign := request
		foreign.Agent = "claude"
		if _, _, err := backend.resumeArguments(&foreign, "agy"); err == nil {
			t.Fatal("resumed another agent's native conversation")
		}
		previous = request
	}
	if _, err := db.Exec(`DELETE FROM conversation_summaries WHERE conversation_id = ?`, nativeID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := backend.resumeArguments(&previous, "agy"); !errors.Is(err, ErrResumeUnavailable) {
		t.Fatalf("missing original conversation: %v", err)
	}
}
