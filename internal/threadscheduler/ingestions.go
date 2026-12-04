package threadscheduler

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
	// A fresh start that turns out fine is no news.
	if st.Health == prev || (prev == ingestion.Starting && st.Health == ingestion.OK) {
		return
	}
	text := fmt.Sprintf("%s %s → %s", st.Title, prev, st.Health)
	if st.Reason != "" {
		text += " (" + st.Reason + ")"
	}
	if _, err := k.Store.AddIngestionEvent(st.Project, board.IngestionEvent{Ingestion: st.Name, Kind: board.IngestionHealth,
		Text: text, Health: string(st.Health), From: string(prev), Detail: st.Reason}); err != nil {
		log.Printf("ingestion %s/%s: %v", st.Project, st.Name, err)
	}
	// FEN-442: a watcher going down or coming back is worth a review.
	bad := func(h ingestion.Health) bool {
		return h == ingestion.Down || h == ingestion.Degraded || h == ingestion.Suspicious
	}
	kind := ""
	switch {
	case bad(st.Health) && !bad(prev):
		kind = "watcher_down"
	case !bad(st.Health) && bad(prev):
		kind = "watcher_up"
	}
	if kind != "" {
		if err := k.Store.AddWatcherTriggers(st.Project, board.WatcherTrigger{Kind: kind, Watcher: st.Name, Text: text}); err != nil {
			log.Printf("ingestion %s/%s: %v", st.Project, st.Name, err)
		}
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
// and go), and each project's declared watchers (FEN-441), and runs the
// supervisor until ctx ends.
func RunPatrols(ctx context.Context, sup *ingestion.Supervisor, store board.Store, sessions func(context.Context) ([]Session, error), tail SessionTail) {
	var watchers watcherSync
	connections := connectionSync{stamps: make(map[string]string)}
	var ids []string
	sync := func() {
		projects, err := store.Projects()
		if err != nil {
			log.Printf("ingestions: %v", err)
			return
		}
		want := map[string]bool{}
		ids = nil
		for _, p := range projects {
			if p.Archived {
				continue
			}
			patrol := Patrol{Store: store, Project: p.ID, Sessions: sessions, Log: tail}
			want[patrol.Spec().Key()] = true
			sup.Register(patrol)
			ids = append(ids, p.ID)
		}
		// FEN-441: the owner agents' declared watchers.
		watchers.sync(sup, store, ids, want)
		connections.sync(store, ids, time.Now())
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
	asked := time.NewTicker(requestPoll)
	defer asked.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			sync()
		case <-asked.C:
			connections.sync(store, ids, time.Now())
			HandleRequests(ctx, sup, store)
		}
	}
}

type connectionSync struct {
	stamps map[string]string
}

func (sync *connectionSync) sync(store board.Store, projects []string, now time.Time) {
	for _, project := range projects {
		stamp := store.RoutineConnectionsStamp(project)
		if previous, exists := sync.stamps[project]; exists && previous == stamp {
			continue
		}
		if _, err := store.FollowUpRoutineConnections(project, PatrolName, now); err != nil {
			log.Printf("routine connections %s: %v", project, err)
			continue
		}
		sync.stamps[project] = stamp
	}
}

// requestPoll is how often the person's restart / probe requests (from a
// client, through the board API) are looked for.
const requestPoll = 3 * time.Second

// IngestionControl is what HandleRequests needs of the supervisor.
type IngestionControl interface {
	Restart(ctx context.Context, key string) error
	ProbeNow(ctx context.Context, key string) (ingestion.Probe, error)
}

// HandleRequests carries out the restarts and probes people asked for, and
// records each in the project's Ingestions feed.
func HandleRequests(ctx context.Context, sup IngestionControl, store board.Store) {
	projects, err := store.Projects()
	if err != nil {
		return
	}
	for _, p := range projects {
		if p.Archived {
			continue
		}
		reqs, err := store.TakeIngestionRequests(p.ID)
		if err != nil {
			log.Printf("ingestions %s: requests: %v", p.ID, err)
			continue
		}
		for _, r := range reqs {
			key := p.ID + "/" + r.Name
			if r.Name == board.WatcherReviewName {
				// FEN-442: the watcher review runs in the owner agent's
				// runner; "Look now" asks it for a review.
				if err := store.AddWatcherTriggers(p.ID, board.WatcherTrigger{Kind: "manual", Text: "the person asked for a review now"}); err != nil {
					log.Printf("ingestions %s: %v", p.ID, err)
				}
				continue
			}
			e := board.IngestionEvent{Ingestion: r.Name, Kind: board.IngestionAction, Verb: r.Action}
			switch r.Action {
			case "resume":
				// FEN-442: the person turns a down-weighted watcher back on.
				if err := store.ResumeWatcher(p.ID, r.Name); err != nil {
					e.Detail = err.Error()
				}
				e.Text = r.Name + " turned back on by the person"
			case "restart":
				if err := sup.Restart(ctx, key); err != nil {
					e.Detail = err.Error()
				}
				e.Text = r.Name + " restarted by the person"
			case "probe":
				pr, err := sup.ProbeNow(ctx, key)
				switch {
				case err != nil:
					e.Detail = err.Error()
				case pr.OK:
					e.Detail = "ok"
				default:
					e.Detail = pr.Error
				}
				e.Text = r.Name + " probed by the person: " + e.Detail
			default:
				continue
			}
			if _, err := store.AddIngestionEvent(p.ID, e); err != nil {
				log.Printf("ingestions %s: %v", p.ID, err)
			}
		}
	}
}
