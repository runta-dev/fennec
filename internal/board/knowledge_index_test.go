package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeNote(t *testing.T, dir, id, front, body string) string {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(id)+".md")
	os.MkdirAll(filepath.Dir(path), 0700)
	if err := os.WriteFile(path, []byte("---\n"+front+"\n---\n"+body), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// FEN-483: a big bundle is listed a light page at a time, in the page's
// order, each note once; the text stays out of the list.
func TestKnowledgeIndexManyNotes(t *testing.T) {
	s := testStore(t)
	s.CreateProject(Project{Name: "Fennec"})
	dir := s.KnowledgePath("fennec")
	body := strings.Repeat("A paragraph of what an agent learned. ", 150) // ~6 KB, like Fennec's notes
	const n = 2000
	for i := range n {
		status := "active"
		if i%10 == 0 {
			status = "deprecated"
		}
		writeNote(t, dir, fmt.Sprintf("note-%04d", i),
			fmt.Sprintf("type: Decision\ntitle: Note %d\ndescription: %s\nstatus: %s\nsources: [FEN-%d]\ngenerated: {by: claude, at: 2026-12-01T10:00:00Z}", i, strings.Repeat("long ", 80), status, i), body)
	}
	writeNote(t, dir, "runbooks/attach", "title: Attach\ngenerated: {by: claude, at: 2026-11-01T10:00:00Z}", "x")

	start := time.Now()
	first, err := s.KnowledgeIndex("fennec", 0, KnowledgePageSize)
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if first.Total != n+4 || first.Deprecated != n/10 || len(first.Items) != KnowledgePageSize || first.Next != KnowledgePageSize {
		t.Fatalf("total %d deprecated %d items %d next %d", first.Total, first.Deprecated, len(first.Items), first.Next)
	}
	// The shared TASTE, the project's fixed notes, then the known folders.
	if ids := []string{first.Items[0].ID, first.Items[1].ID, first.Items[2].ID, first.Items[3].ID}; strings.Join(ids, ",") != "GLOBAL_TASTE,TASTE,AGENDA,runbooks/attach" {
		t.Fatal(ids)
	}
	raw, _ := json.Marshal(first)
	if len(raw) > 20<<10 || strings.Contains(string(raw), "A paragraph") {
		t.Fatalf("first page is %d bytes", len(raw))
	}
	if d := first.Items[5].Description; len([]rune(d)) > 161 || !strings.HasSuffix(d, "…") {
		t.Fatalf("description not one short line: %q", d)
	}
	if first.Items[5].Type != "Decision" {
		t.Fatalf("list lost note type: %q", first.Items[5].Type)
	}
	t.Logf("first page of %d notes: %d bytes in %v", n, len(raw), took)

	seen := map[string]bool{}
	for page, offset := first, 0; ; {
		for _, e := range page.Items {
			if seen[e.ID] || e.Version == "" {
				t.Fatalf("%s listed twice or without a version", e.ID)
			}
			seen[e.ID] = true
		}
		if page.Next == 0 {
			break
		}
		offset = page.Next
		if page, err = s.KnowledgeIndex("fennec", offset, KnowledgePageSize); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != n+4 {
		t.Fatalf("paged through %d of %d", len(seen), n+4)
	}
	if past, err := s.KnowledgeIndex("fennec", n+100, KnowledgePageSize); err != nil || len(past.Items) != 0 || past.Next != 0 {
		t.Fatal(past, err)
	}
}

// FEN-483: one damaged note doesn't take the list down; opening it fails
// alone, and every other note opens.
func TestKnowledgeDamagedNote(t *testing.T) {
	s := testStore(t)
	s.CreateProject(Project{Name: "Fennec"})
	dir := s.KnowledgePath("fennec")
	writeNote(t, dir, "good", "title: Good\ndescription: Fine", "Hello.\n")
	writeNote(t, dir, "huge", "title: Huge", strings.Repeat("x", maxConcept+1))
	os.WriteFile(filepath.Join(dir, "unterminated.md"), []byte("---\ntitle: Broken\nno end of front matter"), 0600)
	os.WriteFile(filepath.Join(dir, "binary.md"), []byte{0xff, 0xfe, 0x00, 0x2d, 0x2d, 0x0a, 0x80}, 0600)
	os.WriteFile(filepath.Join(dir, "Bad Name.md"), []byte("---\ntitle: Bad\n---\n"), 0600)
	os.Symlink("/etc/passwd", filepath.Join(dir, "link.md"))
	os.Mkdir(filepath.Join(dir, "folder.md"), 0700)

	page, err := s.KnowledgeIndex("fennec", 0, KnowledgePageSize)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range page.Items {
		ids = append(ids, e.ID)
	}
	if strings.Join(ids, ",") != "GLOBAL_TASTE,TASTE,AGENDA,good,huge" {
		t.Fatal(ids)
	}
	if page.Items[4].Title != "Huge" {
		t.Fatalf("a note too large to open is still listed by its title: %+v", page.Items[4])
	}
	if _, err := s.KnowledgeNote("fennec", "huge"); !errors.Is(err, ErrInvalid) {
		t.Fatal("opening the huge note:", err)
	}
	c, err := s.KnowledgeNote("fennec", "good")
	if err != nil || c.Body != "Hello.\n" || c.Description != "Fine" || c.Version == "" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := s.KnowledgeNote("fennec", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

// FEN-483: after a read, /since returns only the notes written after it,
// and every id now in the bundle so a deleted one is dropped.
func TestKnowledgeSince(t *testing.T) {
	s := testStore(t)
	s.CreateProject(Project{Name: "Fennec"})
	dir := s.KnowledgePath("fennec")
	old := time.Now().Add(-time.Hour)
	for _, id := range []string{"a", "b", "c"} {
		os.Chtimes(writeNote(t, dir, id, "title: "+id, "v1"), old, old)
	}
	first, err := s.KnowledgeIndex("fennec", 0, KnowledgePageSize)
	if err != nil {
		t.Fatal(err)
	}
	// Leave the fixed notes out of it: they were just created.
	for _, id := range []string{"TASTE", "AGENDA"} {
		os.Chtimes(filepath.Join(dir, id+".md"), old, old)
	}
	os.Chtimes(filepath.Join(s.GlobalKnowledgePath(), "TASTE.md"), old, old)
	if same, _ := s.KnowledgeSince("fennec", first.At); len(same.Items) != 0 || len(same.IDs) != 6 {
		t.Fatalf("nothing changed, yet: %+v", same)
	}
	writeNote(t, dir, "b", "title: b2", "v2")
	writeNote(t, dir, "d", "title: d", "new")
	os.Remove(filepath.Join(dir, "c.md"))
	got, err := s.KnowledgeSince("fennec", first.At)
	if err != nil {
		t.Fatal(err)
	}
	var changed []string
	for _, e := range got.Items {
		changed = append(changed, e.ID+"="+e.Title)
	}
	if strings.Join(changed, ",") != "b=b2,d=d" || strings.Join(got.IDs, ",") != "GLOBAL_TASTE,TASTE,AGENDA,a,b,d" || got.Total != 6 || got.At <= first.At {
		t.Fatalf("changed %v ids %v total %d", changed, got.IDs, got.Total)
	}
}

func TestKnowledgeRoutes(t *testing.T) {
	s := testStore(t)
	s.CreateProject(Project{Name: "Fennec"})
	writeNote(t, s.KnowledgePath("fennec"), "runbooks/attach", "title: Attach", "Check the relay.\n")
	get := func(path string) (int, map[string]any) {
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "http://board.fennec"+path, nil))
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	if code, page := get("/v1/projects/fennec/knowledge/index"); code != 200 || page["total"] != 4.0 || len(page["items"].([]any)) != 4 {
		t.Fatal(code, page)
	}
	if code, page := get("/v1/projects/fennec/knowledge/index/3"); code != 200 || len(page["items"].([]any)) != 1 {
		t.Fatal(code, page)
	}
	if code, page := get("/v1/projects/fennec/knowledge/since/0"); code != 200 || len(page["ids"].([]any)) != 4 {
		t.Fatal(code, page)
	}
	if code, c := get("/v1/projects/fennec/knowledge/doc/runbooks/attach"); code != 200 || c["body"] != "Check the relay.\n" || c["v"] == "" {
		t.Fatal(code, c)
	}
	if code, c := get("/v1/projects/fennec/knowledge/doc/GLOBAL_TASTE"); code != 200 || c["global"] != true {
		t.Fatal(code, c)
	}
	for _, bad := range []string{"/v1/projects/fennec/knowledge/index/x", "/v1/projects/fennec/knowledge/since/x"} {
		if code, _ := get(bad); code != 400 {
			t.Fatal(bad, code)
		}
	}
	if code, _ := get("/v1/projects/nope/knowledge/index"); code != 404 {
		t.Fatal(code)
	}
}
