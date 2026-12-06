package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// benchLargeBoard creates a cloud board populated with a realistic multi-origin
// journal of eventCount events (~20-26 MB at 61,000 events) and writes
// replica.json + replica-applied.json so benchmarks measure steady-state Sync
// and Recover costs.
func benchLargeBoard(b *testing.B, eventCount int) (Store, string, string, uint64) {
	b.Helper()
	s := Store{Home: b.TempDir(), Role: "cloud"}
	p, err := s.CreateProject(Project{Name: "Fennec"})
	if err != nil {
		b.Fatal(err)
	}
	if _, err := s.CreateRequest(p.ID, "you", "Seed thread", "Initial body"); err != nil {
		b.Fatal(err)
	}
	state, err := s.replica()
	if err != nil {
		b.Fatal(err)
	}
	peerOrigin := strings.Repeat("b", 32)
	bodyPad := strings.Repeat("status update payload for realistic journal size ", 6)
	events := make([]Mutation, 0, eventCount)
	events = append(events, state.Events...)
	// Include one routing.json event so cloud routing checks have realistic history.
	state.Clock++
	events = append(events, Mutation{
		Version: Version{Clock: state.Clock, Origin: peerOrigin},
		Object:  "routing.json",
		Fields: map[string]json.RawMessage{
			"device":    json.RawMessage(`"macbook-primary"`),
			"locations": json.RawMessage(`{"claude":"cloud"}`),
		},
	})
	peerClock := state.Clock
	for len(events) < eventCount {
		state.Clock++
		reqNum := 1 + (len(events) % 600)
		obj := fmt.Sprintf("projects/%s/requests/%d.json", p.ID, reqNum)
		origin := state.ID
		if len(events)%3 == 0 {
			origin = peerOrigin
			peerClock = state.Clock
		}
		events = append(events, Mutation{
			Version: Version{Clock: state.Clock, Origin: origin},
			Object:  obj,
			Fields: map[string]json.RawMessage{
				"title": json.RawMessage(fmt.Sprintf("%q", fmt.Sprintf("Thread %d %s", reqNum, bodyPad))),
			},
		})
	}
	state.Events = events
	state.Seen[state.ID] = state.Clock
	state.Seen[peerOrigin] = peerClock
	if err := s.saveReplica(state); err != nil {
		b.Fatal(err)
	}
	if err := writeJSON(filepath.Join(s.root(), "replica-applied.json"), len(state.Events)); err != nil {
		b.Fatal(err)
	}
	// Backdate project directories by 2s so seededDirs caches them as in steady state.
	past := time.Now().Add(-2 * time.Second)
	_ = filepath.Walk(filepath.Join(s.root(), "projects"), func(path string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() {
			_ = os.Chtimes(path, past, past)
		}
		return nil
	})
	return s, p.ID, peerOrigin, state.Clock
}

func BenchmarkStoreSyncIdle(b *testing.B) {
	s, _, _, _ := benchLargeBoard(b, 61000)
	h, err := s.replicaHeader()
	if err != nil {
		b.Fatal(err)
	}
	seen := map[string]uint64{}
	for k, v := range h.Seen {
		seen[k] = v
	}
	// Warm seededDirs once.
	if _, err := s.Sync(Exchange{Seen: seen}); err != nil {
		b.Fatal(err)
	}
	b.Run("Warm", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, err := s.Sync(Exchange{Seen: seen}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("ColdCache", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			b.StopTimer()
			replicas.Delete(s.replicaPath())
			b.StartTimer()
			if _, err := s.Sync(Exchange{Seen: seen}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkStoreSyncInboundOneEvent(b *testing.B) {
	s, projectID, peerOrigin, clock := benchLargeBoard(b, 61000)
	h, err := s.replicaHeader()
	if err != nil {
		b.Fatal(err)
	}
	seen := map[string]uint64{}
	for k, v := range h.Seen {
		seen[k] = v
	}
	if _, err := s.Sync(Exchange{Seen: seen}); err != nil {
		b.Fatal(err)
	}
	obj := fmt.Sprintf("projects/%s/requests/1.json", projectID)
	nextClock := clock + 1
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		ev := Mutation{
			Version: Version{Clock: nextClock, Origin: peerOrigin},
			Object:  obj,
			Fields: map[string]json.RawMessage{
				"title": json.RawMessage(fmt.Sprintf(`"Updated title %d"`, i)),
			},
		}
		seen[peerOrigin] = nextClock
		nextClock++
		if _, err := s.Sync(Exchange{Seen: seen, Events: []Mutation{ev}}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStoreSyncOutboundDelta(b *testing.B) {
	s, _, peerOrigin, _ := benchLargeBoard(b, 61000)
	h, err := s.replicaHeader()
	if err != nil {
		b.Fatal(err)
	}
	seen := map[string]uint64{}
	for k, v := range h.Seen {
		seen[k] = v
	}
	// Peer is 1 event behind on peerOrigin.
	seen[peerOrigin] = h.Seen[peerOrigin] - 1
	if _, err := s.Sync(Exchange{Seen: h.Seen}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		out, err := s.Sync(Exchange{Seen: seen})
		if err != nil {
			b.Fatal(err)
		}
		if len(out.Events) == 0 {
			b.Fatal("expected delta events")
		}
	}
}

func BenchmarkStoreRecover(b *testing.B) {
	s, _, _, _ := benchLargeBoard(b, 5000)
	if err := s.Recover(); err != nil {
		b.Fatal(err)
	}
	b.Run("Sequential", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if err := s.Recover(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Parallel", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				if err := s.Recover(); err != nil {
					b.Error(err)
					return
				}
			}
		})
	})
}

func BenchmarkStoreHandler(b *testing.B) {
	s := Store{Home: b.TempDir(), Role: "cloud"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = s.Handler()
	}
}

func BenchmarkSameJSON(b *testing.B) {
	blob := json.RawMessage(`{"uid":"m-12345","id":42,"author":"you","agent":"claude","body":"` + strings.Repeat("example message text ", 80) + `","at":"2026-12-06T12:00:00Z"}`)
	same := append(json.RawMessage(nil), blob...)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !sameJSON(blob, same) {
			b.Fatal("expected equal")
		}
	}
}
