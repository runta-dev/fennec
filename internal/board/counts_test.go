package board

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// FEN-465: GET /v1/projects keeps each project's counts while its requests
// are unchanged, and a write by any process (a file renamed into the
// directory) is seen on the next call.
func TestProjectCountsFollowRequestWrites(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"One", "Two", "Three"} {
		if _, err := s.CreateRequest(p.ID, "me", title, ""); err != nil {
			t.Fatal(err)
		}
	}
	list := func() (open, needsYou int) {
		t.Helper()
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://board.fennec/v1/projects", nil))
		var rows []struct {
			ID       string `json:"id"`
			Open     int    `json:"open"`
			NeedsYou int    `json:"needs_you"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].ID != p.ID {
			t.Fatalf("GET /v1/projects: %d %s", w.Code, w.Body)
		}
		return rows[0].Open, rows[0].NeedsYou
	}
	dir := filepath.Join(s.projectDir(p.ID), "requests")
	age := func() {
		t.Helper()
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	setStatus := func(n int, status string) {
		t.Helper()
		var r Request
		if err := readJSON(s.requestPath(p.ID, n), &r); err != nil {
			t.Fatal(err)
		}
		r.Status = status
		if err := writeJSON(s.requestPath(p.ID, n), r); err != nil {
			t.Fatal(err)
		}
	}

	if open, you := list(); open != 3 || you != 0 {
		t.Fatalf("new requests: open %d, needs you %d", open, you)
	}
	age()
	list() // kept now that the directory is settled
	setStatus(1, Resolved)
	setStatus(2, NeedsYou)
	if open, you := list(); open != 2 || you != 1 {
		t.Fatalf("after resolve and needs-you: open %d, needs you %d", open, you)
	}
	age()
	list()
	setStatus(3, Review)
	if open, you := list(); open != 2 || you != 2 {
		t.Fatalf("after review: open %d, needs you %d", open, you)
	}

	// Unchanged requests are answered from the cache: a file changed in
	// place, with the directory's time put back, isn't read again.
	age()
	list()
	path := s.requestPath(p.ID, 3)
	data, _ := os.ReadFile(path)
	var r map[string]any
	json.Unmarshal(data, &r)
	r["status"] = Resolved
	data, _ = json.Marshal(r)
	info, _ := os.Stat(dir)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(dir, info.ModTime(), info.ModTime())
	if open, you := list(); open != 2 || you != 2 {
		t.Fatalf("an unchanged directory was counted again: open %d, needs you %d", open, you)
	}
}
