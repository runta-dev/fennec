package board

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"fennec/internal/ingestion"
)

// FEN-457: a trigger the owner agent just added shows in the Triggers tab
// at once, even with its first check hours away and nothing stored by the
// supervisor yet; and a stopped one leaves it at once.
func TestIngestionListFollowsDeclaredWatchers(t *testing.T) {
	s, p := watcherProject(t)
	// What the supervisor had stored: only the built-in ones.
	for _, name := range []string{"board-patrol", WatcherReviewName} {
		if err := s.SetIngestionStatus(p.ID, ingestion.Status{Name: name, Project: p.ID, Health: ingestion.OK}); err != nil {
			t.Fatal(err)
		}
	}
	w := ciFix()
	w.First = Span(6 * time.Hour)
	m, err := s.ProposeWatcher(p.ID, ProposeCreate, w, "CI broke three times: from now on I fix it myself.", 0)
	if err != nil {
		t.Fatal(err)
	}
	list := func() IngestionList {
		t.Helper()
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://board.fennec/v1/projects/"+p.ID+"/ingestions", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		var l IngestionList
		if err := json.Unmarshal(rec.Body.Bytes(), &l); err != nil {
			t.Fatal(err)
		}
		return l
	}
	find := func(l IngestionList, name string) *ingestion.Status {
		for i := range l.Ingestions {
			if l.Ingestions[i].Name == name {
				return &l.Ingestions[i]
			}
		}
		return nil
	}
	l := list()
	st := find(l, "ci-main")
	if st == nil || len(l.Ingestions) != 3 {
		t.Fatalf("new trigger not listed: %+v", l.Ingestions)
	}
	if st.Health != ingestion.Starting || st.Title != "CI on main" || st.Last != nil || st.Cadence != 30*time.Minute {
		t.Fatalf("new trigger: %+v", st)
	}
	if wait := st.Next.Sub(st.Since); wait != 6*time.Hour {
		t.Fatalf("first check %s after it was added, want 6 h", wait)
	}
	if l.Faces["ci-main"].What != w.What {
		t.Fatalf("face %+v", l.Faces)
	}
	// Its detail opens too, before any check.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://board.fennec/v1/projects/"+p.ID+"/ingestions/ci-main", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("detail: %d %s", rec.Code, rec.Body)
	}

	// Once the supervisor stores it, its own status (and next run) wins.
	next := time.Now().Add(time.Hour).UTC().Round(time.Second)
	if err := s.SetIngestionStatus(p.ID, ingestion.Status{Name: "ci-main", Project: p.ID, Health: ingestion.OK,
		Since: time.Now(), Next: next, Last: &ingestion.Heartbeat{OK: true}}); err != nil {
		t.Fatal(err)
	}
	if st := find(list(), "ci-main"); st == nil || st.Health != ingestion.OK || !st.Next.Equal(next) {
		t.Fatalf("stored status: %+v", st)
	}

	// Stopped: gone from the list at once, though its status is still stored.
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideStop, "shiqi", ""); err != nil {
		t.Fatal(err)
	}
	if l := list(); find(l, "ci-main") != nil || len(l.Ingestions) != 2 {
		t.Fatalf("stopped trigger still listed: %+v", l.Ingestions)
	}
}

func TestDeclaredDropsAnEarlierWatchersStatus(t *testing.T) {
	on := time.Now()
	f := IngestionFeed{Ingestions: []ingestion.Status{{Name: "ci", Health: ingestion.Down, Since: on.Add(-time.Hour)}}}
	got := f.Declared("p", WatcherFile{Watchers: []Watcher{{Name: "ci", Title: "CI", State: WatcherActive, Activated: &on, Every: Span(time.Hour)}}})
	if len(got.Ingestions) != 1 || got.Ingestions[0].Health != ingestion.Starting || !got.Ingestions[0].Next.Equal(on.Add(time.Hour)) {
		t.Fatalf("%+v", got.Ingestions)
	}
}
