package owner

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/board"
)

// TestOwnerRefsStayInItsProject: on a board where two projects share a key
// (possible before FEN-553), the owner agent's ref names its own project's
// thread, and a number only the other project has is not its thread.
func TestOwnerRefsStayInItsProject(t *testing.T) {
	s := board.Store{Home: t.TempDir()}
	a, _ := s.CreateProject(board.Project{Name: "Fennec"})
	b, _ := s.CreateProject(board.Project{Name: "Fennec test"})
	for range 2 {
		s.CreateRequest(a.ID, "jordanlee", "a", "")
	}
	s.CreateRequest(b.ID, "jordanlee", "b", "")

	path := filepath.Join(s.Home, ".fen", "board", "projects", b.ID, "project.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	json.Unmarshal(data, &raw)
	raw["key"] = "FEN"
	data, _ = json.Marshal(raw)
	os.WriteFile(path, data, 0o600)

	tools := Tools{Store: s, Author: "jordanlee", Project: b.ID}
	if p, n, err := tools.find("FEN-1"); err != nil || p.ID != b.ID || n != 1 {
		t.Fatalf("find FEN-1 = %s %d %v", p.ID, n, err)
	}
	if _, _, err := tools.find("FEN-2"); err == nil || !strings.Contains(err.Error(), "no thread") {
		t.Fatalf("FEN-2 is the other project's: %v", err)
	}
}
