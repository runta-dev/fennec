package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// FEN-275: cached summaries follow every rewrite of a request file, by this
// store or by any other writer, and a cached copy is never shared.
func TestRequestSummariesFollowFileChanges(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(p.ID, "me", "First", "body")
	if err != nil {
		t.Fatal(err)
	}
	list, _ := s.Requests(p.ID)
	if len(list) != 1 || list[0].Title != "First" {
		t.Fatalf("list %+v", list)
	}
	list[0].Links = append(list[0].Links, Link{Number: 99, Kind: LinkRelated})
	if _, err = s.Reply(p.ID, r.Number, "me", "", "second message"); err != nil {
		t.Fatal(err)
	}
	list, _ = s.Requests(p.ID)
	if len(list) != 1 || list[0].Replies != 1 || list[0].Latest == nil || list[0].Latest.Body != "second message" || len(list[0].Links) != 0 {
		t.Fatalf("stale or shared summary %+v", list[0])
	}
	// Another process rewrites the file (writeJSON renames a new file in).
	full, _ := s.Request(p.ID, r.Number)
	full.Title = "Renamed elsewhere"
	if err = writeJSON(s.requestPath(p.ID, r.Number), full); err != nil {
		t.Fatal(err)
	}
	list, _ = s.Requests(p.ID)
	if list[0].Title != "Renamed elsewhere" {
		t.Fatalf("title %q", list[0].Title)
	}
	full.Deleted = true
	if err = writeJSON(s.requestPath(p.ID, r.Number), full); err != nil {
		t.Fatal(err)
	}
	if list, _ = s.Requests(p.ID); len(list) != 0 {
		t.Fatalf("deleted request listed: %+v", list)
	}
}

// FEN-275: the board lock skips parsing the journal while it and
// replica-applied.json are unchanged, but still replays a journal that
// another writer extended.
func TestLockReplaysJournalChangedElsewhere(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(p.ID, "me", "Title", "body")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Recover(); err != nil {
		t.Fatal(err)
	}
	// Append an event to the journal without materializing it, as an
	// interrupted write would leave it.
	state, err := s.replica()
	if err != nil {
		t.Fatal(err)
	}
	object := filepath.ToSlash(filepath.Join("projects", p.ID, "requests", "1.json"))
	last := state.Events[len(state.Events)-1]
	last.Version.Clock = state.Clock + 1
	last.Fields = map[string]json.RawMessage{"title": json.RawMessage(`"Replayed"`)}
	last.Object = object
	state.Clock++
	state.Events = append(state.Events, last)
	if err = writeJSON(s.replicaPath(), state); err != nil {
		t.Fatal(err)
	}
	if err = s.Recover(); err != nil {
		t.Fatal(err)
	}
	got, err := s.Request(p.ID, r.Number)
	if err != nil || got.Title != "Replayed" {
		t.Fatalf("journal not replayed: %q %v", got.Title, err)
	}
	var applied int
	raw, _ := os.ReadFile(filepath.Join(s.root(), "replica-applied.json"))
	_ = json.Unmarshal(raw, &applied)
	if applied != len(state.Events) {
		t.Fatalf("applied %d, events %d", applied, len(state.Events))
	}
}

// FEN-275: the cached link graph is rebuilt when any request changes.
func TestRelatedFollowsNewMentions(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateRequest(p.ID, "me", "A", "body")
	b, _ := s.CreateRequest(p.ID, "me", "B", "body")
	if rel, err := s.Related(p.ID, a.Number); err != nil || len(rel) != 0 {
		t.Fatalf("related %+v %v", rel, err)
	}
	ref := p.Key + "-" + strconv.Itoa(a.Number)
	if _, err = s.Reply(p.ID, b.Number, "me", "", "see "+ref); err != nil {
		t.Fatal(err)
	}
	for range 2 { // second call answers from the cache
		rel, err := s.Related(p.ID, a.Number)
		if err != nil || len(rel) != 1 || rel[0].Number != b.Number || rel[0].Title != "B" || len(rel[0].Mentions) != 1 {
			t.Fatalf("related %+v %v", rel, err)
		}
	}
	full, _ := s.Request(p.ID, b.Number)
	full.Deleted = true
	if err = writeJSON(s.requestPath(p.ID, b.Number), full); err != nil {
		t.Fatal(err)
	}
	if rel, _ := s.Related(p.ID, a.Number); len(rel) != 0 {
		t.Fatalf("deleted request still related: %+v", rel)
	}
}

// FEN-275: replica() hands out copies of the cached journal; changing one
// never changes what the next caller reads, and a rewrite by another writer
// is read again.
func TestReplicaCacheHandsOutCopies(t *testing.T) {
	s := Store{Home: t.TempDir()}
	p, err := s.CreateProject(Project{Name: "Q"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CreateRequest(p.ID, "me", "Title", "body"); err != nil {
		t.Fatal(err)
	}
	first, err := s.replica()
	if err != nil {
		t.Fatal(err)
	}
	events, clock := len(first.Events), first.Seen[first.ID]
	first.Seen[first.ID] = 999
	first.Events = append(first.Events, Mutation{Object: "x"})
	again, _ := s.replica()
	if len(again.Events) != events || again.Seen[again.ID] != clock {
		t.Fatalf("cached journal changed: %d events, clock %d", len(again.Events), again.Seen[again.ID])
	}
	// Another process writes the journal behind this one's back.
	again.Events = again.Events[:events-1]
	if err = writeJSON(s.replicaPath(), again); err != nil {
		t.Fatal(err)
	}
	if reread, _ := s.replica(); len(reread.Events) != events-1 {
		t.Fatalf("stale journal: %d events, want %d", len(reread.Events), events-1)
	}
}
