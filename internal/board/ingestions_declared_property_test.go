package board

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"fennec/internal/ingestion"
	"fennec/internal/proptest"
)

// The Triggers list holds every active declared watcher exactly once, stored
// or not, no stopped, retired or rejected one, and the undeclared built-ins
// that have a stored status.
func TestPropertyTriggersListFollowsDeclaredWatchers(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		base := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
		var feed IngestionFeed
		var file WatcherFile
		want := map[string]ingestion.Health{}
		for i := range 1 + r.Intn(7) {
			name := fmt.Sprintf("w%d", i)
			activated := base.Add(time.Duration(r.Intn(120)) * time.Minute)
			stored := r.Intn(2) == 0
			since := base.Add(time.Duration(r.Intn(240)) * time.Minute)
			if stored {
				feed.Ingestions = append(feed.Ingestions, ingestion.Status{Name: name, Project: "p", Health: ingestion.OK, Since: since})
			}
			switch state := proptest.Pick(r, "", WatcherActive, WatcherRetired, WatcherProposed, WatcherRejected); state {
			case "":
				if stored {
					want[name] = ingestion.OK
				}
			case WatcherRejected:
				file.Rejected = append(file.Rejected, WatcherRejection{Name: name})
			default:
				file.Watchers = append(file.Watchers, Watcher{Name: name, Title: "T " + name, State: state, Activated: &activated, Every: Span(time.Hour)})
				if state == WatcherActive {
					want[name] = ingestion.Starting
					if stored && !since.Before(activated) {
						want[name] = ingestion.OK
					}
				}
			}
		}
		got := map[string]ingestion.Health{}
		for _, st := range feed.Declared("p", file).Ingestions {
			if _, twice := got[st.Name]; twice {
				t.Fatalf("feed %+v, watchers %+v: %s listed twice", feed.Ingestions, file, st.Name)
			}
			got[st.Name] = st.Health
			if st.Health == ingestion.Starting && st.Next.IsZero() {
				t.Fatalf("starting %s has no first check time", st.Name)
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("feed %+v, watchers %+v: listed %v, want %v", feed.Ingestions, file, got, want)
		}
	})
}
