package board

import (
	"testing"
	"time"

	"fennec/internal/ingestion"
)

func TestBuiltinConsolidationKeepsLegacyHistoryAndCustomRoutines(t *testing.T) {
	feed := IngestionFeed{}
	for _, name := range []string{AgendaName, AgendaAlignName, "board-patrol", "watcher-review", DemandReviewName, "custom"} {
		feed.Ingestions = append(feed.Ingestions, ingestion.Status{Name: name})
	}
	feed.Events = []IngestionEvent{
		{ID: 1, Ingestion: DemandReviewName, At: time.Now(), Kind: IngestionFinding, Text: "old discovery"},
		{ID: 2, Ingestion: AgendaName, At: time.Now(), Kind: IngestionFinding, Text: "work progress"},
	}
	list := feed.List().WithFaces(WatcherFile{Watchers: []Watcher{{Name: "custom", State: WatcherActive}}})
	builtins := 0
	for _, status := range list.Ingestions {
		if status.Builtin {
			builtins++
		}
		if status.Name == DemandReviewName || status.Name == AgendaAlignName || status.Name == "watcher-review" {
			t.Fatal("retired built-in row still listed")
		}
	}
	if builtins != 2 || len(list.Ingestions) != 3 {
		t.Fatalf("catalog lost builtins or custom routine: %+v", list)
	}
	detail, err := feed.Detail(AgendaName, 0, 1)
	if err != nil || !detail.More || len(detail.Events) != 1 || detail.Events[0].ID != 2 {
		t.Fatalf("unified first page: %+v %v", detail, err)
	}
	older, err := feed.Detail(AgendaName, 2, 1)
	if err != nil || len(older.Events) != 1 || older.Events[0].Ingestion != DemandReviewName {
		t.Fatalf("legacy history missing: %+v %v", older, err)
	}
	legacy, err := feed.Detail(DemandReviewName, 0, 0)
	if err != nil || len(legacy.Events) != 1 {
		t.Fatalf("old detail link broken: %+v %v", legacy, err)
	}
}

func TestWorkProgressLedgerUsesRecordedSessions(t *testing.T) {
	book := WatcherBook{
		Ledger: map[string]*WatcherLedger{AgendaName: {Fired: 5}},
		Agenda: &AgendaBook{Sessions: []AgendaSession{{Outcome: "acted"}, {Outcome: "acted"}, {Outcome: "nothing"}}},
	}
	feed := IngestionFeed{Ingestions: []ingestion.Status{{Name: AgendaName}}}
	list := feed.List().WithLedger(book)
	detail, _ := feed.Detail(AgendaName, 0, 0)
	detail = detail.WithLedger(book)
	if list.Ledger[AgendaName].Acted != 2 || detail.Ledger.Acted != 2 || book.Ledger[AgendaName].Acted != 0 {
		t.Fatal("recorded work outcomes missing or historical storage modified")
	}
	book.Ledger[AgendaName].Acted = 8
	if feed.List().WithLedger(book).Ledger[AgendaName].Acted != 8 {
		t.Fatal("retained sessions reduced cumulative acted count")
	}
}
