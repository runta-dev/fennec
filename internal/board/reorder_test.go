package board

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func projectIDs(t *testing.T, s Store) []string {
	t.Helper()
	list, err := s.Projects()
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, p := range list {
		ids = append(ids, p.ID)
	}
	return ids
}

// FEN-281: dragging a project in the rail reorders the list, the order
// survives other edits, and a project created later goes to the end.
func TestReorderProjects(t *testing.T) {
	s := Store{Home: t.TempDir()}
	for _, name := range []string{"A", "B", "C"} {
		if _, err := s.CreateProject(Project{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(projectIDs(t, s), ","); got != "a,b,c" {
		t.Fatalf("default order %s", got)
	}
	// Unknown ids are ignored, left-out ones follow in their old order.
	if _, err := s.ReorderProjects([]string{"c", "nope", "a"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(projectIDs(t, s), ","); got != "c,a,b" {
		t.Fatalf("reordered %s", got)
	}
	// A PATCH can't move a project, and doesn't lose its place.
	if _, err := s.UpdateProject("b", json.RawMessage(`{"name":"Bee","position":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateProject(Project{Name: "D"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(projectIDs(t, s), ","); got != "c,a,b,d" {
		t.Fatalf("after update and create %s", got)
	}

	h := s.Handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "http://board.fennec/v1/projects/order", strings.NewReader(`{"order":["d","c","b","a"]}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("POST /v1/projects/order %d %s", w.Code, w.Body)
	}
	if got := strings.Join(projectIDs(t, s), ","); got != "d,c,b,a" {
		t.Fatalf("over http %s", got)
	}
}
