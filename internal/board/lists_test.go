package board

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// FEN-468: a project's request list is kept while its requests directory is
// unchanged, in the order Requests gives, and a write by any process (a file
// renamed into the directory) is seen on the next call.
func TestRequestListFollowsRequestWrites(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"One", "Two", "Three", "Four"} {
		if _, err := s.CreateRequest(p.ID, "me", title, ""); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(s.projectDir(p.ID), "requests")
	age := func() {
		t.Helper()
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(dir, old, old); err != nil {
			t.Fatal(err)
		}
	}
	numbers := func(list []Summary) []int {
		out := []int{}
		for _, r := range list {
			out = append(out, r.Number)
		}
		return out
	}
	same := func(what string) {
		t.Helper()
		want, err := s.Requests(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.RequestsReadOnly(p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(numbers(got), numbers(want)) {
			t.Fatalf("%s: read-only list %v, Requests %v", what, numbers(got), numbers(want))
		}
		for i := range got {
			if got[i].Status != want[i].Status || got[i].Title != want[i].Title {
				t.Fatalf("%s: request %d differs: %+v vs %+v", what, got[i].Number, got[i], want[i])
			}
		}
	}
	setStatus := func(n int, status string) {
		t.Helper()
		var r Request
		if err := readJSON(s.requestPath(p.ID, n), &r); err != nil {
			t.Fatal(err)
		}
		r.Status = status
		r.Updated = time.Now()
		if err := writeJSON(s.requestPath(p.ID, n), r); err != nil {
			t.Fatal(err)
		}
	}

	same("new requests")
	age()
	same("settled")
	setStatus(3, NeedsYou)
	same("after needs-you")
	if got, _ := s.RequestsReadOnly(p.ID); got[0].Number != 3 {
		t.Fatalf("needs-you request isn't first: %v", numbers(got))
	}
	age()
	same("settled again")
	if err := os.Remove(s.requestPath(p.ID, 2)); err != nil {
		t.Fatal(err)
	}
	same("after a removal")

	// Unchanged requests are answered from the cache: a file changed in
	// place, with the directory's time put back, isn't read again.
	age()
	before, _ := s.RequestsReadOnly(p.ID)
	info, _ := os.Stat(dir)
	var r Request
	if err := readJSON(s.requestPath(p.ID, 1), &r); err != nil {
		t.Fatal(err)
	}
	r.Title = "Changed in place"
	data, _ := json.Marshal(r)
	if err := os.WriteFile(s.requestPath(p.ID, 1), data, 0600); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(dir, info.ModTime(), info.ModTime())
	after, _ := s.RequestsReadOnly(p.ID)
	if &before[0] != &after[0] {
		t.Fatal("an unchanged directory was listed again")
	}
}

// FEN-468: WaitChange sleeps until the kernel reports another process's
// write (replica-applied.json renamed in), well before the 2 s fallback.
func TestWaitChangeWakesOnAnotherProcessWrite(t *testing.T) {
	s := testStore(t)
	if _, err := s.CreateProject(Project{Name: "Work"}); err != nil {
		t.Fatal(err)
	}
	since := s.ChangeStamp()
	if since == "" {
		t.Fatal("no stamp")
	}
	done := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		s.WaitChange(context.Background(), since, 10*time.Second)
		done <- time.Since(start)
	}()
	time.Sleep(100 * time.Millisecond)
	// What another process's write looks like: no notifyChanged here.
	path := filepath.Join(s.root(), "replica-applied.json")
	if err := writeFile(path, []byte("999999")); err != nil {
		t.Fatal(err)
	}
	select {
	case took := <-done:
		if took > ChangePoll {
			t.Fatalf("woke after %v: the kernel watch didn't fire", took)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WaitChange missed the write")
	}
}
