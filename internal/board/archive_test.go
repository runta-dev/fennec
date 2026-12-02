package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestArchiveAndUnarchiveProject(t *testing.T) {
	s := Store{Home: t.TempDir()}
	a, err := s.CreateProject(Project{Name: "Alpha", Key: "ALP"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateProject(Project{Name: "Beta", Key: "BET"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReorderProjects([]string{a.ID, b.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(b.ID, "keep me", "body", "claude"); err != nil {
		t.Fatal(err)
	}

	// Archive Beta via ArchiveProject.
	archived, err := s.ArchiveProject(b.ID, true)
	if err != nil {
		t.Fatalf("archive Beta: %v", err)
	}
	if !archived.Archived || archived.Position != 2 {
		t.Fatalf("archived = %+v, want archived=true position=2", archived)
	}

	// Last active project (Alpha) cannot be archived.
	if _, err := s.ArchiveProject(a.ID, true); !errors.Is(err, ErrLastProject) {
		t.Fatalf("archive last active: err = %v, want ErrLastProject", err)
	}
	if _, err := s.UpdateProject(a.ID, json.RawMessage(`{"archived":true}`)); !errors.Is(err, ErrLastProject) {
		t.Fatalf("patch archive last active: err = %v, want ErrLastProject", err)
	}

	// Last active project cannot be deleted either while another is archived.
	if err := s.DeleteProject(a.ID); !errors.Is(err, ErrLastProject) {
		t.Fatalf("delete last active: err = %v, want ErrLastProject", err)
	}

	// Archived project keeps its threads and reserves its key (FEN-553).
	reqs, err := s.Requests(b.ID)
	if err != nil || len(reqs) != 1 {
		t.Fatalf("archived project requests = %d, err = %v, want 1", len(reqs), err)
	}
	dup, err := s.CreateProject(Project{Name: "Beta Two", Key: "BET"})
	if err != nil {
		t.Fatal(err)
	}
	if dup.Key == "BET" {
		t.Fatalf("new project reused archived project's key %q", dup.Key)
	}

	// Unarchive Beta restores it to position 2.
	restored, err := s.ArchiveProject(b.ID, false)
	if err != nil {
		t.Fatalf("unarchive Beta: %v", err)
	}
	if restored.Archived || restored.Position != 2 {
		t.Fatalf("restored = %+v, want archived=false position=2", restored)
	}
	list, err := s.Projects()
	if err != nil || len(list) < 2 || list[0].ID != a.ID || list[1].ID != b.ID {
		t.Fatalf("projects order after unarchive = %+v, err = %v", list, err)
	}
}

func TestArchiveDoesNotTriggerStarterReplenishment(t *testing.T) {
	s := Store{Home: t.TempDir()}
	a, err := s.CreateProject(Project{Name: "Alpha", Key: "ALP"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.CreateProject(Project{Name: "Beta", Key: "BET"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArchiveProject(b.ID, true); err != nil {
		t.Fatal(err)
	}
	// Simulate two replicas archiving the last two projects concurrently by
	// marking Alpha archived directly on disk.
	a.Archived = true
	if err := writeJSON(s.projectDir(a.ID)+"/project.json", a); err != nil {
		t.Fatal(err)
	}
	if !s.HasProjects() {
		t.Fatalf("HasProjects() = false when archived projects exist, want true")
	}
	added, err := s.AddStarterProject("My tasks", "")
	if err != nil || added {
		t.Fatalf("AddStarterProject() = (%v, %v), want (false, nil)", added, err)
	}
}

func TestArchiveHTTPAndReplication(t *testing.T) {
	a := Store{Home: t.TempDir()}
	b := Store{Home: t.TempDir()}
	p1, err := a.CreateProject(Project{Name: "One"})
	if err != nil {
		t.Fatal(err)
	}
	p2, err := a.CreateProject(Project{Name: "Two"})
	if err != nil {
		t.Fatal(err)
	}
	exchange(t, a, b)
	exchange(t, b, a)

	h := a.Handler()
	req := httptest.NewRequest(http.MethodPost, "/v1/projects/"+p2.ID+"/archive", nil)
	req.Host = "board.fennec"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST archive status = %d: %s", rec.Code, rec.Body.String())
	}

	// Archiving the last active project via HTTP returns 409.
	req = httptest.NewRequest(http.MethodPost, "/v1/projects/"+p1.ID+"/archive", nil)
	req.Host = "board.fennec"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("POST archive last status = %d, want 409", rec.Code)
	}

	exchange(t, a, b)
	exchange(t, b, a)
	got, err := b.Project(p2.ID)
	if err != nil || !got.Archived {
		t.Fatalf("replica b project = %+v, err = %v, want archived=true", got, err)
	}

	// Unarchive via PATCH.
	req = httptest.NewRequest(http.MethodPatch, "/v1/projects/"+p2.ID, bytes.NewBufferString(`{"archived":false}`))
	req.Host = "board.fennec"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH unarchive status = %d: %s", rec.Code, rec.Body.String())
	}
	exchange(t, a, b)
	exchange(t, b, a)
	got, err = b.Project(p2.ID)
	if err != nil || got.Archived {
		t.Fatalf("replica b after unarchive = %+v, err = %v, want archived=false", got, err)
	}
}
