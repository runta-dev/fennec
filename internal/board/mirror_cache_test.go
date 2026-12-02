package board

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// FEN-468: the thread mirror re-renders only threads whose request or links
// changed, and still follows every change.
func TestMirrorRendersOnlyChangedThreads(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	one, _ := s.CreateRequest(p.ID, "me", "First", "")
	two, _ := s.CreateRequest(p.ID, "me", "Second, see "+p.Key+"-1", "")
	if err := s.MirrorThreads(p.ID); err != nil {
		t.Fatal(err)
	}
	path := func(n int) string { return filepath.Join(s.threadsDir(p.ID), p.Key+"-"+strconv.Itoa(n)+".md") }
	old := time.Now().Add(-time.Hour)
	for _, n := range []int{one.Number, two.Number} {
		os.Chtimes(path(n), old, old)
	}
	read := func(n int) string { data, _ := os.ReadFile(path(n)); return string(data) }
	// Rename request 2 (it mentions 1): its own thread changes, and so does
	// 1's, which lists 2 as mentioning it.
	var r Request
	readJSON(s.requestPath(p.ID, two.Number), &r)
	r.Title = "Second, renamed, see " + p.Key + "-1"
	writeJSON(s.requestPath(p.ID, two.Number), r)
	if err := s.MirrorThreads(p.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(two.Number), "Second, renamed") {
		t.Fatalf("renamed request's thread:\n%s", read(two.Number))
	}
	if !strings.Contains(read(one.Number), "Second, renamed") {
		t.Fatalf("the mentioned request's thread kept the old title:\n%s", read(one.Number))
	}
	// Nothing changed: no thread file is touched.
	for _, n := range []int{one.Number, two.Number} {
		os.Chtimes(path(n), old, old)
	}
	os.WriteFile(path(two.Number)+".probe", nil, 0600)
	if err := s.MirrorThreads(p.ID); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{one.Number, two.Number} {
		if info, _ := os.Stat(path(n)); info.ModTime().After(old.Add(time.Minute)) {
			t.Fatalf("thread %d rewritten with nothing changed", n)
		}
	}
	// A deleted thread file comes back.
	os.Remove(path(one.Number))
	s.MirrorThreads(p.ID)
	if read(one.Number) == "" {
		t.Fatal("a removed thread file wasn't written again")
	}
}
