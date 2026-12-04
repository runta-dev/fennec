package board

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestNewProjectKeysAreUnique: a new project never takes a request-number
// prefix another project has, deleted ones included, whether the key comes
// from the name or from the client (FEN-553: a test project named "Fennec
// check" got FEN, so FEN-1 named two threads).
func TestNewProjectKeysAreUnique(t *testing.T) {
	s := Store{Home: t.TempDir()}
	create := func(p Project) Project {
		t.Helper()
		p, err := s.CreateProject(p)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	fennec := create(Project{Name: "Fennec"})
	other := create(Project{Name: "Fennec project"})
	more := create(Project{Name: "Fen", Key: "FEN"}) // the key the iOS form suggests
	if fennec.Key != "FEN" || other.Key != "FEN2" || more.Key != "FEN3" {
		t.Fatalf("keys %s %s %s, want FEN FEN2 FEN3", fennec.Key, other.Key, more.Key)
	}
	// A deleted project keeps its key: its KEY-n still appear in messages.
	if err := s.DeleteProject(other.ID); err != nil {
		t.Fatal(err)
	}
	if p := create(Project{Name: "Fennec again"}); p.Key != "FEN4" {
		t.Fatalf("after a delete got %s, want FEN4 (FEN2 stays the deleted project's)", p.Key)
	}
	// A six-letter key makes room for the number.
	create(Project{Name: "x", Key: "ABCDEF"})
	if p := create(Project{Name: "y", Key: "ABCDEF"}); p.Key != "ABCDE2" {
		t.Fatalf("got %s, want ABCDE2", p.Key)
	}
	// The starter project's fixed key too.
	if p := create(Project{Name: "t", Key: "TASK"}); p.Key != "TASK" {
		t.Fatal(p.Key)
	}
	if _, err := s.addProject(Project{ID: "starter-9", Name: "Tasks", Key: "TASK"}); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Project("starter-9"); p.Key != "TASK2" {
		t.Fatalf("starter got %s, want TASK2", p.Key)
	}
}

// TestRenamingToATakenKeyIsRefused: Settings can't give a project the key
// of another (FEN-553); saving with the project's own key still works.
func TestRenamingToATakenKeyIsRefused(t *testing.T) {
	s := Store{Home: t.TempDir()}
	a, _ := s.CreateProject(Project{Name: "Alpha"})
	b, _ := s.CreateProject(Project{Name: "Beta"})
	if _, err := s.UpdateProject(b.ID, json.RawMessage(`{"key":"ALP"}`)); !errors.Is(err, ErrKeyTaken) || !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v, want ErrKeyTaken", err)
	}
	if _, err := s.UpdateProject(a.ID, json.RawMessage(`{"key":"ALP","name":"Alpha 2"}`)); err != nil {
		t.Fatal(err)
	}
	if p, err := s.UpdateProject(b.ID, json.RawMessage(`{"key":"BB"}`)); err != nil || p.Key != "BB" {
		t.Fatal(p.Key, err)
	}
	if err := s.DeleteProject(a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject(b.ID, json.RawMessage(`{"key":"ALP"}`)); !errors.Is(err, ErrKeyTaken) {
		t.Fatalf("a deleted project's key: got %v, want ErrKeyTaken", err)
	}
}

// setKey gives a project a key directly, as boards from before FEN-553 could.
func setKey(t *testing.T, s Store, id, key string) {
	t.Helper()
	path := filepath.Join(s.projectDir(id), "project.json")
	var p Project
	if err := readJSON(path, &p); err != nil {
		t.Fatal(err)
	}
	p.Key = key
	if err := s.commit(path, p); err != nil {
		t.Fatal(err)
	}
}

// TestRefsResolveInTheirOwnProject: FindIn reads a reference with the
// project's key in that project only; Find refuses to guess between two
// live projects with the same key.
func TestRefsResolveInTheirOwnProject(t *testing.T) {
	s := Store{Home: t.TempDir()}
	a, _ := s.CreateProject(Project{Name: "Fennec"})
	b, _ := s.CreateProject(Project{Name: "Fennec test"})
	for range 2 {
		if _, err := s.CreateRequest(a.ID, "jordan", "a", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateRequest(b.ID, "jordan", "b", ""); err != nil {
		t.Fatal(err)
	}
	setKey(t, s, b.ID, "FEN")
	if p, n, err := s.FindIn(b.ID, "FEN-1"); err != nil || p.ID != b.ID || n != 1 {
		t.Fatalf("FindIn b FEN-1 = %s %d %v", p.ID, n, err)
	}
	if p, n, err := s.FindIn(a.ID, "fen-2"); err != nil || p.ID != a.ID || n != 2 {
		t.Fatalf("FindIn a fen-2 = %s %d %v", p.ID, n, err)
	}
	// FEN-2 is only a's: b's reference to it is no thread of b's.
	if _, _, err := s.FindIn(b.ID, "FEN-2"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FindIn b FEN-2: %v, want not found", err)
	}
	if _, _, err := s.Find("FEN-1"); !errors.Is(err, ErrAmbiguousRef) {
		t.Fatalf("Find FEN-1: %v, want ambiguous", err)
	}
	// Another key goes across the board as before.
	c, _ := s.CreateProject(Project{Name: "Other"})
	if _, err := s.CreateRequest(c.ID, "jordan", "c", ""); err != nil {
		t.Fatal(err)
	}
	if p, n, err := s.FindIn(a.ID, "OTH-1"); err != nil || p.ID != c.ID || n != 1 {
		t.Fatalf("FindIn a OTH-1 = %s %d %v", p.ID, n, err)
	}
	if _, _, err := s.Find("OTH-9"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

// TestTakenKeyAnswerHasItsCode: the board answers a rename to a taken key
// with 409 and code key_taken, on a Mac replica as on the cloud, so the app
// can say the key is taken instead of "try again" (FEN-960).
func TestTakenKeyAnswerHasItsCode(t *testing.T) {
	for _, role := range []string{"cloud", "local"} {
		s := Store{Home: t.TempDir(), Role: role}
		if _, err := s.CreateProject(Project{Name: "Alpha"}); err != nil {
			t.Fatal(err)
		}
		b, err := s.CreateProject(Project{Name: "Beta"})
		if err != nil {
			t.Fatal(err)
		}
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest("PATCH", "/v1/projects/"+b.ID, strings.NewReader(`{"key":"ALP"}`))
		request.Host = "board.fennec"
		s.Handler().ServeHTTP(recorder, request)
		var answer struct{ Error, Code string }
		json.Unmarshal(recorder.Body.Bytes(), &answer)
		if recorder.Code != http.StatusConflict || answer.Code != KeyTaken {
			t.Fatalf("%s: HTTP %d %s", role, recorder.Code, recorder.Body.String())
		}
	}
}
