package board

import (
	"testing"

	"fennec/internal/ingestion"
)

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
