package board

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// A knowledge file is listed exactly when it has front matter, whichever
// fields that front matter carries, and keeps its title or falls back to its
// file name.
func TestPropertyKnowledgeListsAnyFrontMatter(t *testing.T) {
	store := testStore(t)
	project, err := store.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		t.Fatal(err)
	}
	proptest.Run(t, 100, func(t *testing.T, r *rand.Rand) {
		name := strings.ToLower(proptest.Word(r, 8))
		id := proptest.Pick(r, "", "notes/") + name
		fields := map[string]string{}
		var lines []string
		for _, key := range []string{"type", "title", "description", "status"} {
			if r.Intn(2) == 0 {
				fields[key] = proptest.Word(r, 8)
				lines = append(lines, key+": "+fields[key])
			}
		}
		if r.Intn(2) == 0 {
			lines = append(lines, "tags: ["+proptest.Word(r, 5)+"]")
		}
		text := proptest.Word(r, 20) + "\n"
		hasFront := r.Intn(4) != 0
		if hasFront {
			text = "---\n" + strings.Join(lines, "\n") + "\n---\n" + text
		}
		path := filepath.Join(store.KnowledgePath(project.ID), id+".md")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(path)
		concepts, err := store.Knowledge(project.ID)
		if err != nil {
			t.Fatal(err)
		}
		var listed *Concept
		for i := range concepts {
			if concepts[i].ID == id {
				listed = &concepts[i]
			}
		}
		if (listed != nil) != hasFront {
			t.Fatalf("front matter %v (%q): listed %v", hasFront, lines, listed != nil)
		}
		if listed == nil {
			return
		}
		want := fields["title"]
		if want == "" {
			want = name
		}
		if listed.Title != want || listed.Type != fields["type"] {
			t.Fatalf("%q: title %q type %q, want %q %q", lines, listed.Title, listed.Type, want, fields["type"])
		}
	})
}
