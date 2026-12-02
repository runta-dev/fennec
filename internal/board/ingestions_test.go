package board

import (
	"testing"
	"time"

	"fennec/internal/ingestion"
)

func TestRoutineListMarksBuiltinsFromDeclarations(t *testing.T) {
	feed := IngestionFeed{Ingestions: []ingestion.Status{{Name: "renamed-system"}, {Name: "custom"}, {Name: "retired"}}}
	declarations := WatcherFile{Watchers: []Watcher{{Name: "custom", State: WatcherActive}, {Name: "retired", State: WatcherRetired}}}
	list := feed.List().WithFaces(declarations)
	for _, status := range list.Ingestions {
		if status.Builtin != (status.Name == "renamed-system") {
			t.Fatalf("wrong builtin classification: %+v", status)
		}
	}
}

func TestIngestionListIsSlimAndDetailPages(t *testing.T) {
	f := IngestionFeed{Ingestions: []ingestion.Status{{Name: "board-patrol", Health: ingestion.OK,
		Logs: []string{"a"}, Runs: []ingestion.Heartbeat{{Items: 1}}, Output: "x", Last: &ingestion.Heartbeat{Items: 3}}}}
	for i := 1; i <= 250; i++ {
		who := "board-patrol"
		if i%2 == 0 {
			who = "owner-agent"
		}
		if i%5 == 0 {
			who = "other"
		}
		f.Events = append(f.Events, IngestionEvent{ID: i, Ingestion: who, Kind: IngestionFinding, Text: "x"})
	}
	l := f.List()
	if st := l.Ingestions[0]; st.Logs != nil || st.Runs != nil || st.Output != "" || st.Last == nil || st.Last.Items != 3 {
		t.Fatalf("list %+v", st)
	}
	d, err := f.Detail("board-patrol", 0, 0)
	if err != nil || len(d.Events) != ingestionPage || !d.More || d.Events[len(d.Events)-1].ID != 249 || d.Status.Logs == nil {
		t.Fatalf("first page: %d events, more %v, last %+v, %v", len(d.Events), d.More, d.Events[len(d.Events)-1], err)
	}
	older, _ := f.Detail("board-patrol", d.Events[0].ID, 0)
	if older.More || len(older.Events) == 0 || older.Events[len(older.Events)-1].ID >= d.Events[0].ID {
		t.Fatalf("older page: %d events, more %v", len(older.Events), older.More)
	}
	for _, e := range append(d.Events, older.Events...) {
		if e.Ingestion == "other" {
			t.Fatal("another ingestion's event")
		}
	}
	if _, err := f.Detail("nope", 0, 0); err != ErrNotFound {
		t.Fatal(err)
	}
}

// FEN-388: the list carries each ingestion's latest finding and the owner
// agent's action on it, so the card can say what it caught and did.
func TestIngestionListCarriesLatestCatch(t *testing.T) {
	at := time.Date(2026, 12, 1, 7, 0, 0, 0, time.UTC)
	f := IngestionFeed{Ingestions: []ingestion.Status{{Name: "board-patrol"}, {Name: "quiet"}}}
	f.Events = []IngestionEvent{
		{ID: 1, At: at, Ingestion: "board-patrol", Kind: IngestionFinding, Ref: "FEN-354", Code: "stuck"},
		{ID: 2, At: at.Add(time.Minute), Ingestion: "owner-agent", Kind: IngestionAction, Ref: "FEN-354", Code: "stuck", Verb: "follow_up"},
		{ID: 3, At: at.Add(10 * time.Minute), Ingestion: "board-patrol", Kind: IngestionFinding, Ref: "FEN-362", Code: "stuck"},
		// Another thread's action, and one too late, don't answer it.
		{ID: 4, At: at.Add(11 * time.Minute), Ingestion: "owner-agent", Kind: IngestionAction, Ref: "FEN-1", Code: "stuck", Verb: "retry"},
		{ID: 5, At: at.Add(50 * time.Minute), Ingestion: "owner-agent", Kind: IngestionAction, Ref: "FEN-362", Code: "stuck", Verb: "retry"},
		{ID: 6, At: at.Add(60 * time.Minute), Ingestion: "board-patrol", Kind: IngestionReview, Code: "review_list"},
	}
	l := f.List()
	c, ok := l.Caught["board-patrol"]
	if !ok || c.Finding.ID != 3 || c.Action != nil {
		t.Fatalf("caught %+v", c)
	}
	if _, ok := l.Caught["quiet"]; ok {
		t.Fatal("an ingestion that found nothing has a catch")
	}
	f.Events[3].Ref = "FEN-362"
	if c := f.List().Caught["board-patrol"]; c.Action == nil || c.Action.ID != 4 {
		t.Fatalf("action %+v", c.Action)
	}
	if (IngestionFeed{}).List().Caught != nil {
		t.Fatal("an empty feed has catches")
	}
}
