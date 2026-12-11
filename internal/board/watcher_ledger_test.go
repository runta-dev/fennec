package board

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func ledgerStore(t *testing.T) (Store, Project, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s := Store{Home: t.TempDir(), Role: "cloud", Now: func() time.Time { return now }}
	p, err := s.CreateProject(Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	return s, p, &now
}

func TestIgnoredWakesNeverSuppressOwnerWake(t *testing.T) {
	s, project, now := ledgerStore(t)
	for attempt := 0; attempt < 10; attempt++ {
		if err := s.LedgerActed(project.ID, "custom-monitor", false); err != nil {
			t.Fatal(err)
		}
		// Each check reports something new; identical pending wakes are
		// coalesced since FEN-1238 (TestIdenticalPendingWakesCoalesce).
		message, err := s.WakeOwner(project.ID, OwnerWake{Ingestion: "custom-monitor", Kind: "stuck"}, fmt.Sprintf("Check the task (attempt %d)", attempt+1))
		if err != nil || message.ID == 0 || !message.Quiet || message.Wake == nil {
			t.Fatalf("wake=%+v err=%v", message, err)
		}
		*now = now.Add(5 * time.Minute)
	}
	book, err := s.WatcherBook(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	ledger := book.Ledger["custom-monitor"]
	if ledger.Fired != 10 || ledger.Ignored != 10 {
		t.Fatalf("ledger=%+v", ledger)
	}
}

// FEN-1238: a fire identical to a wake still pending reuses that message and
// is not counted again; a different body is a new wake.
func TestIdenticalPendingWakesCoalesce(t *testing.T) {
	s, project, now := ledgerStore(t)
	wake := OwnerWake{Ingestion: "custom-monitor", Kind: "stuck"}
	first, err := s.WakeOwner(project.ID, wake, "Check the task")
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	again, err := s.WakeOwner(project.ID, wake, "Check the task")
	if err != nil || again.ID != first.ID {
		t.Fatalf("identical pending wake: first=%d again=%+v err=%v", first.ID, again, err)
	}
	other, err := s.WakeOwner(project.ID, wake, "Check another task")
	if err != nil || other.ID == first.ID {
		t.Fatalf("different wake reused %d: %+v err=%v", first.ID, other, err)
	}
	book, err := s.WatcherBook(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fired := book.Ledger["custom-monitor"].Fired; fired != 2 {
		t.Fatalf("fired=%d, want 2", fired)
	}
}

func TestLegacyDemotedLedgerWakesNormally(t *testing.T) {
	s, project, _ := ledgerStore(t)
	legacy := []byte(`{"ledger":{"custom":{"fired":12,"weight":0.17,"level":"paused","held":7,"paused_at":"2026-12-01T09:00:00Z"}}}`)
	if err := os.MkdirAll(filepath.Dir(s.ledgerPath(project.ID)), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.ledgerPath(project.ID), legacy, 0600); err != nil {
		t.Fatal(err)
	}
	message, err := s.WakeOwner(project.ID, OwnerWake{Ingestion: "custom", Kind: "stuck"}, "Check again")
	if err != nil || message.ID == 0 {
		t.Fatalf("wake=%+v err=%v", message, err)
	}
	book, err := s.WatcherBook(project.ID)
	if err != nil || book.Ledger["custom"].Fired != 13 {
		t.Fatalf("book=%+v err=%v", book, err)
	}
}

func TestWatcherLedgerCounts(t *testing.T) {
	s, p, now := ledgerStore(t)
	for i := 0; i < 4; i++ {
		if _, err := s.WakeOwner(p.ID, OwnerWake{Ingestion: "board-patrol", Kind: "stuck", Finding: "stuck 20 min"}, fmt.Sprintf("body %d", i)); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Minute)
	}
	if err := s.LedgerActed(p.ID, "board-patrol", true); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if err := s.LedgerActed(p.ID, "board-patrol", false); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.LedgerProposal(p.ID, "board-patrol", true, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.LedgerProposal(p.ID, "fen-12-recheck", false, "I check releases myself"); err != nil {
		t.Fatal(err)
	}
	b, _ := s.WatcherBook(p.ID)
	l := b.Ledger["board-patrol"]
	if l.Fired != 4 || l.Acted != 1 || l.Ignored != 4 || l.Accepted != 1 || l.Rejected != 0 {
		t.Fatalf("board-patrol ledger %+v", *l)
	}
	if r := b.Ledger["fen-12-recheck"]; r.Rejected != 1 || r.Fired != 0 {
		t.Fatalf("rejected watcher %+v", *r)
	}
	// An acted wake resets the ignored streak.
	if err := s.LedgerActed(p.ID, "board-patrol", true); err != nil {
		t.Fatal(err)
	}
	b, _ = s.WatcherBook(p.ID)
	if b.Ledger["board-patrol"].Ignored != 0 {
		t.Fatalf("streak not reset: %+v", *b.Ledger["board-patrol"])
	}
	// The list API carries the ledger for the cards.
	list := IngestionList{Ingestions: nil}.WithLedger(b)
	if list.Ledger != nil {
		t.Fatal("ledger for watchers not listed")
	}
}
