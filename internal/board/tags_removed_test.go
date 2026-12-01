package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// containsKey reports whether the JSON object data has key at its top level
// or in any of its "channels".
func containsKey(t *testing.T, data []byte, key string) bool {
	t.Helper()
	var value map[string]json.RawMessage
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	if _, ok := value[key]; ok {
		return true
	}
	var channels []map[string]json.RawMessage
	json.Unmarshal(value["channels"], &channels)
	for _, ch := range channels {
		if _, ok := ch[key]; ok {
			return true
		}
	}
	return false
}

// FEN-326: boards written before tags were removed lose them, through the
// journal, so peers drop them too; the requests keep working.
func TestDropTagsRemovesOldTagKeys(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Old", Channels: []Channel{{ID: "discord", Kind: "discord", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(p.ID, "me", "Tagged before FEN-326", "body")
	if err != nil {
		t.Fatal(err)
	}
	// What an older build left: tag keys on the project, its channel and the request.
	projectPath := filepath.Join(s.projectDir(p.ID), "project.json")
	requestPath := s.requestPath(p.ID, r.Number)
	old := func(path string, change func(map[string]any)) {
		var value map[string]any
		if err := readJSON(path, &value); err != nil {
			t.Fatal(err)
		}
		change(value)
		unlock, _ := s.lock()
		defer unlock()
		if err := s.commit(path, value); err != nil {
			t.Fatal(err)
		}
	}
	old(projectPath, func(v map[string]any) {
		v["tags"] = []map[string]string{{"id": "bug", "label": "Bug"}, {"id": "feedback", "label": "Feedback"}}
		v["channels"].([]any)[0].(map[string]any)["tags"] = []string{"feedback"}
	})
	old(requestPath, func(v map[string]any) {
		v["tag"], v["tags"], v["tag_auto"] = "bug", []string{"bug", "feedback"}, true
	})

	n, err := s.DropTags()
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	for _, path := range []string{projectPath, requestPath} {
		data, _ := os.ReadFile(path)
		for _, key := range []string{"tag", "tags", "tag_auto"} {
			if containsKey(t, data, key) {
				t.Fatalf("%s still has %q: %s", path, key, data)
			}
		}
	}
	// The change is in the journal, so a peer replaying it drops them too.
	journal, _ := os.ReadFile(s.replicaPath())
	if compact := strings.Join(strings.Fields(string(journal)), ""); !strings.Contains(compact, `"tag_auto":null`) {
		t.Fatal("tag removal not journaled")
	}
	// Nothing left to do the second time; the request still works.
	if n, err = s.DropTags(); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if got, err := s.Reply(p.ID, r.Number, "me", "", "still here"); err != nil || got.Title != r.Title || len(got.Messages) != 2 {
		t.Fatal(got, err)
	}
	if got, _ := s.Project(p.ID); len(got.Channels) != 1 || !got.Channels[0].On {
		t.Fatal(got.Channels)
	}
}
