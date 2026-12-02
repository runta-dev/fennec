package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func exchange(t *testing.T, a, b Store) {
	t.Helper()
	left, err := a.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	right, err := b.Sync(left)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Sync(right); err != nil {
		t.Fatal(err)
	}
}
func TestReplicaOfflineCommentsSettingsAndReplay(t *testing.T) {
	a := testStore(t)
	b := testStore(t)
	a.Role = "local"
	b.Role = "cloud"
	p, _ := a.CreateProject(Project{Name: "Work"})
	r, _ := a.CreateRequest(p.ID, "me", "Original", "")
	exchange(t, a, b)
	a.Reply(p.ID, r.Number, "me", "", "Mac comment")
	b.Reply(p.ID, r.Number, "me", "", "Cloud comment")
	if _, err := a.UpdateProject(p.ID, json.RawMessage(`{"icon":"`+pngIcon+`"}`)); err != nil {
		t.Fatal(err)
	}
	b.UpdateProject(p.ID, json.RawMessage(`{"description":"Keep this instruction"}`))
	ar, _ := a.CreateRequest(p.ID, "me", "Mac offline", "")
	br, _ := b.CreateRequest(p.ID, "me", "Cloud offline", "")
	if ar.Number == br.Number {
		t.Fatal("offline number collision")
	}
	exchange(t, a, b)
	exchange(t, b, a)
	exchange(t, a, b)
	for _, store := range []Store{a, b} {
		got, err := store.Request(p.ID, r.Number)
		if err != nil || len(got.Messages) != 3 {
			t.Fatal(got, err)
		}
		project, _ := store.Project(p.ID)
		if project.Icon != pngIcon || project.Description != "Keep this instruction" {
			t.Fatal(project)
		}
		list, _ := store.Requests(p.ID)
		if len(list) != 3 {
			t.Fatal(list)
		}
	}
	// A crash after the journal fsync but before publishing a projection recovers.
	os.Remove(filepath.Join(a.root(), "replica-applied.json"))
	os.Remove(a.requestPath(p.ID, r.Number))
	if _, err := a.Sync(Exchange{}); err != nil {
		t.Fatal(err)
	}
	got, _ := a.Request(p.ID, r.Number)
	if len(got.Messages) != 3 {
		t.Fatal(got)
	}
}
func TestReplicaRejectsTraversal(t *testing.T) {
	s := testStore(t)
	_, err := s.Sync(Exchange{Events: []Mutation{{Version: Version{1, "01234567890123456789012345678901"}, Object: "../private.json", Fields: map[string]json.RawMessage{"x": json.RawMessage(`true`)}}}})
	if err == nil {
		t.Fatal("accepted traversal")
	}
}

// A peer restarting without a cursor learns it from an event-free exchange,
// then sends only the delta in pages small enough for one sync step.
func TestReplicaCursorHandshakeSendsOnlyDelta(t *testing.T) {
	a := testStore(t)
	b := testStore(t)
	a.Role = "local"
	b.Role = "cloud"
	p, _ := a.CreateProject(Project{Name: "Work"})
	big := strings.Repeat("x", 40<<10)
	for i := 0; i < 16; i++ {
		if _, err := a.CreateRequest(p.ID, "me", "Old", big); err != nil {
			t.Fatal(err)
		}
	}
	pages := 0
	for more, seen := true, map[string]uint64{}; more; pages++ {
		out, err := a.Sync(Exchange{Seen: seen})
		if err != nil {
			t.Fatal(err)
		}
		in, err := b.Sync(out)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = a.Sync(in); err != nil {
			t.Fatal(err)
		}
		more, seen = out.More, in.Seen
		size, _ := json.Marshal(out.Events)
		if len(size) > syncBatchBytes+(64<<10) {
			t.Fatalf("batch of %d bytes", len(size))
		}
	}
	if pages < 2 {
		t.Fatalf("backlog sent in %d page(s)", pages)
	}
	a.CreateRequest(p.ID, "me", "New", "")
	// Restart: no cursor. The handshake carries no events.
	cursor, err := b.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Sync(Exchange{Seen: cursor.Seen})
	if err != nil {
		t.Fatal(err)
	}
	// The new request (its fields, its message, its run) and its project.
	if len(out.Events) == 0 || len(out.Events) > 4 {
		t.Fatalf("delta has %d events", len(out.Events))
	}
	if _, err = b.Sync(out); err != nil {
		t.Fatal(err)
	}
	list, _ := b.Requests(p.ID)
	if len(list) != 17 {
		t.Fatalf("cloud has %d requests", len(list))
	}
}

func TestInitialSyncDoneMarker(t *testing.T) {
	cloud := testStore(t)
	cloud.Role = "cloud"
	if !cloud.InitialSyncDone() {
		t.Fatal("cloud store must always report initial sync done")
	}
	local := testStore(t)
	local.Role = "local"
	if local.InitialSyncDone() {
		t.Fatal("fresh local store must not report initial sync done")
	}
	if err := local.MarkInitialSyncDone(); err != nil {
		t.Fatal(err)
	}
	if !local.InitialSyncDone() {
		t.Fatal("local store must report initial sync done after marking")
	}
	if err := local.MarkInitialSyncDone(); err != nil {
		t.Fatalf("second MarkInitialSyncDone failed: %v", err)
	}
}

func TestMissingAttachmentsNewestFirst(t *testing.T) {
	cloud := testStore(t)
	cloud.Role = "cloud"
	mac := testStore(t)
	mac.Role = "local"
	p, err := cloud.CreateProject(Project{Name: "Images"})
	if err != nil {
		t.Fatal(err)
	}
	older, err := cloud.SaveFile("older.txt", "text/plain", []byte("older attachment"))
	if err != nil {
		t.Fatal(err)
	}
	newer, err := cloud.SaveFile("newer.txt", "text/plain", []byte("newer attachment"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.CreateRequestWith(p.ID, "me", "Older", "body", []Attachment{older}, Choice{}); err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.CreateRequestWith(p.ID, "me", "Newer", "body", []Attachment{newer}, Choice{}); err != nil {
		t.Fatal(err)
	}
	exchange(t, cloud, mac)
	missing := mac.MissingAttachments()
	if len(missing) != 2 {
		t.Fatalf("expected 2 missing attachments, got %d", len(missing))
	}
	if missing[0].Attachment.ID != newer.ID || missing[1].Attachment.ID != older.ID {
		t.Fatalf("expected newest attachment first (%s before %s), got %s then %s", newer.ID, older.ID, missing[0].Attachment.ID, missing[1].Attachment.ID)
	}
}
