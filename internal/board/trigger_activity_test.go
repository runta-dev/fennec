package board

import (
	"testing"
	"time"

	"fennec/internal/ingestion"
)

// FEN-466: a legacy fix watcher reports the same failures at every check;
// its activity gets a row when what it did changes, not every check.
func TestFixActivityOfALegacyCheckOnlyOnChange(t *testing.T) {
	s, p := watcherProject(t)
	w := ciFix() // from FEN-1, still open: everything is handed to it
	w.Fix.Known = nil
	if _, err := s.ProposeWatcher(p.ID, ProposeCreate, w, "why", 0); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := s.FileFix(p.ID, "ci-main", "make check: gofmt\t\n1\n"); err != nil {
			t.Fatal(err)
		}
	}
	s.FileFix(p.ID, "ci-main", "make check: vet\t\n1\n")
	feed, _ := s.Ingestions(p.ID)
	var rows []IngestionEvent
	for _, e := range feed.Events {
		if e.Code == "fix" {
			rows = append(rows, e)
		}
	}
	if len(rows) != 2 || rows[0].Verb != FixHanded || rows[0].Ref != "FEN-1" || rows[0].Detail != "make check: gofmt" ||
		rows[1].Detail != "make check: vet" || rows[0].Text != "make check: gofmt: handed to FEN-1, already on it" {
		t.Fatalf("%+v", rows)
	}
	book, _ := s.WatcherBook(p.ID)
	if l := book.Ledger["ci-main"]; l == nil || l.Fired != 2 || l.Acted != 2 || l.LastFired.IsZero() {
		t.Fatalf("ledger: %+v", l)
	}
}

// FEN-466: the supervisor keeps runs in memory, so after the thread service
// restarts it reports only the runs since; the stored ones are kept (11
// checks showed as one).
func TestIngestionRunsOutliveARestart(t *testing.T) {
	s, p := watcherProject(t)
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	beat := func(i int) ingestion.Heartbeat {
		at := base.Add(time.Duration(i) * 10 * time.Minute)
		return ingestion.Heartbeat{Started: at.Add(-time.Second), At: at, OK: true}
	}
	var before []ingestion.Heartbeat
	for i := range 11 {
		before = append(before, beat(i))
	}
	st := ingestion.Status{Name: "ci", Project: p.ID, Runs: before}
	if err := s.SetIngestionStatus(p.ID, st); err != nil {
		t.Fatal(err)
	}
	// Restarted: no runs yet, then one (the same instant in another
	// location, is the same run).
	if err := s.SetIngestionStatus(p.ID, ingestion.Status{Name: "ci", Project: p.ID}); err != nil {
		t.Fatal(err)
	}
	again := beat(10)
	again.At = again.At.In(time.FixedZone("UTC+8", 8*3600))
	if err := s.SetIngestionStatus(p.ID, ingestion.Status{Name: "ci", Project: p.ID, Runs: []ingestion.Heartbeat{again, beat(11)}}); err != nil {
		t.Fatal(err)
	}
	feed, _ := s.Ingestions(p.ID)
	got := feed.Ingestions[0]
	if len(got.Runs) != 12 || !got.Runs[11].At.Equal(beat(11).At) || got.Last == nil || !got.Last.At.Equal(beat(11).At) {
		t.Fatalf("%d runs, last %+v", len(got.Runs), got.Last)
	}
	for i := 12; i < 40; i++ {
		s.SetIngestionStatus(p.ID, ingestion.Status{Name: "ci", Project: p.ID, Runs: []ingestion.Heartbeat{beat(i)}})
	}
	feed, _ = s.Ingestions(p.ID)
	if runs := feed.Ingestions[0].Runs; len(runs) != ingestionRunsKept || !runs[len(runs)-1].At.Equal(beat(39).At) {
		t.Fatalf("kept %d", len(runs))
	}
}
