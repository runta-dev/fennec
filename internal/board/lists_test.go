package board

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// FEN-468: a project's file is parsed once per version; each caller still
// gets its own copy, and a rewrite is seen at once.
func TestProjectFileIsCachedAsCopies(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Work", Workers: []Worker{{Agent: "claude", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := s.Project(p.ID)
	if err != nil || len(first.Workers) == 0 {
		t.Fatalf("project: %+v %v", first, err)
	}
	first.Workers[0].Agent = "changed by a caller"
	first.Channels = append(first.Channels, Channel{ID: "x"})
	again, _ := s.Project(p.ID)
	if again.Workers[0].Agent == "changed by a caller" || len(again.Channels) != 0 {
		t.Fatalf("a caller's change reached the cache: %+v", again)
	}
	renamed := again
	renamed.Name = "Renamed"
	if err := writeJSON(filepath.Join(s.projectDir(p.ID), "project.json"), renamed); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Project(p.ID); got.Name != "Renamed" {
		t.Fatalf("rewrite not seen: %q", got.Name)
	}
	renamed.Deleted = true
	if err := writeJSON(filepath.Join(s.projectDir(p.ID), "project.json"), renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Project(p.ID); err != ErrNotFound {
		t.Fatalf("deleted project: %v", err)
	}
}

// FEN-468: Queue reads working requests through a cache, and still sees
// every write.
func TestQueueSeesRequestWrites(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(p.ID, "me", "One", "")
	if err != nil {
		t.Fatal(err)
	}
	active := func() []Request {
		t.Helper()
		q, err := s.Queue()
		if err != nil || len(q) != 1 {
			t.Fatalf("queue: %v %v", q, err)
		}
		return q[0].Active
	}
	if a := active(); len(a) != 1 || a[0].Title != "One" {
		t.Fatalf("new request not active: %+v", a)
	}
	active()
	var full Request
	readJSON(s.requestPath(p.ID, r.Number), &full)
	full.Title = "Renamed"
	if err := writeJSON(s.requestPath(p.ID, r.Number), full); err != nil {
		t.Fatal(err)
	}
	if a := active(); len(a) != 1 || a[0].Title != "Renamed" {
		t.Fatalf("rewrite not seen: %+v", a)
	}
	full.Status = Resolved
	writeJSON(s.requestPath(p.ID, r.Number), full)
	if a := active(); len(a) != 0 {
		t.Fatalf("resolved request still active: %+v", a)
	}
}

// FEN-468: seeding skips directories unchanged since the last walk, and a
// file written outside the journal into a settled directory is still found.
func TestSeedFindsFilesAfterTheWalkIsCached(t *testing.T) {
	s := testStore(t)
	p, err := s.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRequest(p.ID, "me", "One", ""); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	var dirs []string
	filepath.WalkDir(filepath.Join(s.root(), "projects"), func(path string, e os.DirEntry, _ error) error {
		if e != nil && e.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	for _, d := range dirs {
		os.Chtimes(d, old, old)
	}
	has := func(object string) bool {
		t.Helper()
		journal, err := s.Journal()
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range journal {
			if m.Object == object {
				return true
			}
		}
		return false
	}
	has("") // warms the directory cache
	// A request file another build wrote without the journal.
	var r Request
	readJSON(s.requestPath(p.ID, 1), &r)
	r.Number, r.Title = 7, "Outside the journal"
	if err := writeJSON(s.requestPath(p.ID, 7), r); err != nil {
		t.Fatal(err)
	}
	object := filepath.ToSlash(filepath.Join("projects", p.ID, "requests", "7.json"))
	if !has(object) {
		t.Fatal("a file outside the journal wasn't seeded")
	}
}

// FEN-468: a board view waits long, yet hears a sync status change at once:
// turning offline by age (no write), and a sync status written meanwhile.
func TestWaitViewWakesOnSyncStatus(t *testing.T) {
	var offset time.Duration
	s := Store{Home: t.TempDir(), Now: func() time.Time { return time.Now().Add(offset) }}
	if _, err := s.CreateProject(Project{Name: "Work"}); err != nil {
		t.Fatal(err)
	}
	offset = -(SyncStale - 300*time.Millisecond)
	if err := s.RecordImageSync(nil, false); err != nil {
		t.Fatal(err)
	}
	offset = 0
	since := s.ViewStamp()
	if strings.HasSuffix(since, "|offline") {
		t.Fatalf("too early: %s", since)
	}
	start := time.Now()
	got := s.WaitView(context.Background(), since, 10*time.Second)
	if !strings.HasSuffix(got, "|offline") || time.Since(start) > 2*time.Second {
		t.Fatalf("after %v: %s", time.Since(start), got)
	}
	since = got
	go func() {
		time.Sleep(100 * time.Millisecond)
		s.SetSyncBlocked(SyncBlockedOtherComputer)
	}()
	start = time.Now()
	got = s.WaitView(context.Background(), since, 10*time.Second)
	if got == since || time.Since(start) > 2*time.Second {
		t.Fatalf("a blocked sync wasn't seen: %v %s", time.Since(start), got)
	}
}

// FEN-468: every channel head in one call, held until one changes.
func TestWaitMainHeadsHoldsUntilAChannelChanges(t *testing.T) {
	s := testStore(t)
	a, _ := s.CreateProject(Project{Name: "A"})
	b, _ := s.CreateProject(Project{Name: "B"})
	first, err := s.WaitMainHeads(context.Background(), "", time.Second)
	if err != nil || first.Stamp == "" || len(first.Heads) != 2 {
		t.Fatalf("first read: %+v %v", first, err)
	}
	start := time.Now()
	same, _ := s.WaitMainHeads(context.Background(), first.Stamp, 700*time.Millisecond)
	if same.Stamp != first.Stamp || time.Since(start) < 600*time.Millisecond {
		t.Fatalf("unchanged heads didn't hold: %v %+v", time.Since(start), same)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		s.PostMain(b.ID, "owner", "Done.", true)
	}()
	start = time.Now()
	got, _ := s.WaitMainHeads(context.Background(), first.Stamp, 5*time.Second)
	if got.Stamp == first.Stamp || got.Heads[b.ID].Agent == 0 || got.Heads[a.ID].Agent != 0 || time.Since(start) > 2*time.Second {
		t.Fatalf("a new message wasn't returned at once: %v %+v", time.Since(start), got)
	}
}
