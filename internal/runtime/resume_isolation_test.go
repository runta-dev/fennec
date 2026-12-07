package runtime

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSharedWorkspaceNeverResumesLatestConversation(t *testing.T) {
	home := t.TempDir()
	previous := LocalLaunch{ID: strings.Repeat("a", 32), Agent: "claude", Workspace: "shared", Labels: map[string]string{"fennec.project": "shared", "fennec.request": "1155"}}
	dir := filepath.Join(home, ".local/fennec/launches")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(previous)
	if err := os.WriteFile(filepath.Join(dir, previous.ID+".json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	backend := &LocalRuntime{Home: home}
	request := previous
	request.ID, request.ResumeFrom = strings.Repeat("b", 32), previous.ID
	if _, _, err := backend.resumeArguments(&request, ""); !errors.Is(err, ErrResumeUnavailable) {
		t.Fatalf("unbound shared resume: %v", err)
	}
	request.Labels = map[string]string{"fennec.project": "shared", "fennec.request": "1161"}
	if _, _, err := backend.resumeArguments(&request, ""); err == nil || errors.Is(err, ErrResumeUnavailable) {
		t.Fatalf("foreign launch history: %v", err)
	}
}
