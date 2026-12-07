package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fennec/internal/agylog"
)

func TestAgySharedWorkspaceResumesBoundConversationAcrossRuns(t *testing.T) {
	home := t.TempDir()
	original := strings.Repeat("a", 32)
	cwd := WorkspaceDir(home, "shared")
	nativeID := "11111111-aaaa-4bbb-8ccc-000000000001"
	path := filepath.Join(agylog.Dir(home), "brain", nativeID, ".system_generated/logs/transcript_full.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]string{"type": "USER_INPUT", "content": "initial session " + original})
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := agylog.Save(home, original, agylog.Binding{Conversation: nativeID, Directory: cwd, Origin: original}); err != nil {
		t.Fatal(err)
	}
	launchDir := filepath.Join(home, ".local/fennec/launches")
	if err := os.MkdirAll(launchDir, 0700); err != nil {
		t.Fatal(err)
	}
	previous := LocalLaunch{ID: original, Workspace: "shared", Agent: "agy", Device: "original-device", Labels: map[string]string{"fennec.project": "shared", "fennec.request": "1163"}}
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
		binding, err := agylog.Resolve(home, cwd, nextID, "")
		if err != nil || binding.Conversation != nativeID || binding.Origin != original {
			t.Fatalf("lost native binding: %+v %v", binding, err)
		}
		foreign := request
		foreign.Labels = map[string]string{"fennec.project": "shared", "fennec.request": "1165"}
		if _, _, err := backend.resumeArguments(&foreign, "agy"); err == nil {
			t.Fatal("resumed another thread's native conversation")
		}
		previous = request
	}
}
