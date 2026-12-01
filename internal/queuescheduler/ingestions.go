package queuescheduler

import (
	"context"
	"fmt"
	"log"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// BoardSink records what the ingestion supervisor finds on the board
// (FEN-334): each ingestion's status and health changes in its project's
// Ingestions feed, and an alarming change as a quiet wake of the project's
// owner agent. Body renders that wake's details.
type BoardSink struct {
	Store board.Store
	Body  func(ingestion.Status) string
}

func (k BoardSink) Changed(st ingestion.Status, prev ingestion.Health) {
	if err := k.Store.SetIngestionStatus(st.Project, st); err != nil {
		log.Printf("ingestion %s/%s: %v", st.Project, st.Name, err)
	}
	if st.Health == prev {
		return
	}
	text := fmt.Sprintf("%s %s → %s", st.Title, prev, st.Health)
	if st.Reason != "" {
		text += " (" + st.Reason + ")"
	}
	if _, err := k.Store.AddIngestionEvent(st.Project, board.IngestionEvent{Ingestion: st.Name, Kind: board.IngestionHealth,
		Text: text, Health: string(st.Health)}); err != nil {
		log.Printf("ingestion %s/%s: %v", st.Project, st.Name, err)
	}
}

func (k BoardSink) Alert(st ingestion.Status) {
	body := fmt.Sprintf("Ingestion %s is %s: %s", st.Name, st.Health, st.Reason)
	if k.Body != nil {
		body = k.Body(st)
	}
	if _, err := k.Store.WakeOwner(st.Project, board.OwnerWake{Ingestion: st.Name, Kind: "health",
		Finding: fmt.Sprintf("%s %s", st.Name, st.Health)}, body); err != nil {
		log.Printf("ingestion %s/%s: wake owner: %v", st.Project, st.Name, err)
	}
}

// RunPatrols keeps one board patrol registered per project (projects come
// and go) and runs the supervisor until ctx ends.
func RunPatrols(ctx context.Context, sup *ingestion.Supervisor, store board.Store, sessions func(context.Context) ([]Session, error), tail SessionTail) {
	sync := func() {
		projects, err := store.Projects()
		if err != nil {
			log.Printf("ingestions: %v", err)
			return
		}
		want := map[string]bool{}
		for _, p := range projects {
			patrol := Patrol{Store: store, Project: p.ID, Sessions: sessions, Log: tail}
			want[patrol.Spec().Key()] = true
			sup.Register(patrol)
		}
		for _, k := range sup.Keys() {
			if !want[k] {
				sup.Unregister(k)
			}
		}
	}
	sync()
	go sup.Run(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sync()
		}
	}
}
