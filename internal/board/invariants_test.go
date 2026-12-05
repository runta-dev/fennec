package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Guards for the board invariants proved in docs/invariants/README.md. The
// replication checks are the Go counterpart of formal/tla/BoardReplication.tla
// (INV-B0, INV-B3, INV-B4) on the real Store, without routing claims, where
// the model proves them.

// checkJournal asserts INV-B3 (per origin, journal order is clock order) and
// INV-B0 (Seen never runs ahead of the origin's own clock) for stores.
func checkJournal(t *testing.T, stores map[string]Store) {
	t.Helper()
	clocks := map[string]uint64{}
	states := map[string]ReplicaState{}
	for name, s := range stores {
		state, err := s.loadReplica()
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		states[name] = state
		clocks[state.ID] = state.Clock
	}
	for name, state := range states {
		last := map[string]uint64{}
		for i, event := range state.Events {
			if event.Clock <= last[event.Origin] {
				t.Fatalf("INV-B3: %s journal[%d] from %.8s has clock %d after %d", name, i, event.Origin, event.Clock, last[event.Origin])
			}
			last[event.Origin] = event.Clock
		}
		for origin, seen := range state.Seen {
			if own, ok := clocks[origin]; ok && seen > own {
				t.Fatalf("INV-B0: %s acknowledges clock %d from %.8s, which is only at %d", name, seen, origin, own)
			}
		}
	}
}

// boardObjects reads every materialized object a journal names.
func boardObjects(t *testing.T, s Store) map[string]string {
	t.Helper()
	state, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, event := range state.Events {
		data, err := os.ReadFile(filepath.Join(s.root(), event.Object))
		if err != nil {
			t.Fatal(err)
		}
		out[event.Object] = string(data)
	}
	return out
}

func TestReplicationConformsToModelWithoutRoutingClaims(t *testing.T) {
	seeds := 12
	if testing.Short() {
		seeds = 3
	}
	for seed := int64(1); seed <= int64(seeds); seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			rng := rand.New(rand.NewSource(seed))
			cloud := testStore(t)
			cloud.Role = "cloud"
			macs := []Store{testStore(t), testStore(t)}
			cursors := make([]map[string]uint64, len(macs))
			stores := map[string]Store{"cloud": cloud}
			for i := range macs {
				macs[i].Role = "local"
				stores[fmt.Sprint("mac", i)] = macs[i]
			}
			p, err := cloud.CreateProject(Project{Name: "Conformance"})
			if err != nil {
				t.Fatal(err)
			}
			numbers := []int{}
			round := func(i int, lose bool) {
				outbound, err := macs[i].Sync(Exchange{Seen: cursors[i]})
				if err != nil {
					t.Fatal(err)
				}
				incoming, err := cloud.Sync(outbound)
				if err != nil {
					t.Fatal(err)
				}
				if lose {
					return
				}
				if _, err = macs[i].Sync(incoming); err != nil {
					t.Fatal(err)
				}
				cursors[i] = incoming.Seen
			}
			for step := 0; step < 30; step++ {
				switch k := rng.Intn(6); {
				case k == 0 || len(numbers) == 0:
					r, err := cloud.CreateRequest(p.ID, "me", fmt.Sprint("request ", step), "")
					if err != nil {
						t.Fatal(err)
					}
					numbers = append(numbers, r.Number)
				case k == 1:
					writer := cloud
					if w := rng.Intn(3); w < len(macs) {
						writer = macs[w]
					}
					if _, err := writer.UpdateProject(p.ID, json.RawMessage(fmt.Sprintf(`{"description":"edit %d"}`, step))); err != nil && !errors.Is(err, ErrNotFound) {
						t.Fatal(err)
					}
				case k == 2:
					writer := cloud
					if w := rng.Intn(3); w < len(macs) {
						writer = macs[w]
					}
					n := numbers[rng.Intn(len(numbers))]
					if _, err := writer.Reply(p.ID, n, "me", "", fmt.Sprint("reply ", step)); err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrConflict) {
						t.Fatal(err)
					}
				default:
					round(rng.Intn(len(macs)), rng.Intn(5) == 0)
				}
				checkJournal(t, stores)
			}
			for drain := 0; drain < 8; drain++ {
				for i := range macs {
					round(i, false)
				}
			}
			checkJournal(t, stores)
			want := boardObjects(t, cloud)
			for i, mac := range macs {
				got := boardObjects(t, mac)
				for object, data := range want {
					if got[object] != data {
						t.Fatalf("INV-B4: mac%d disagrees with the cloud on %s after draining", i, object)
					}
				}
				if len(got) != len(want) {
					t.Fatalf("INV-B4: mac%d has %d objects, the cloud %d", i, len(got), len(want))
				}
			}
		})
	}
}

// INV-B9: a tombstone survives writes to the same request made apart.
func TestDeletedRequestStaysDeletedAcrossOfflineReplies(t *testing.T) {
	for _, deleteOnCloud := range []bool{true, false} {
		cloud := testStore(t)
		cloud.Role = "cloud"
		mac := testStore(t)
		mac.Role = "local"
		p, err := cloud.CreateProject(Project{Name: "Tombstone"})
		if err != nil {
			t.Fatal(err)
		}
		r, err := cloud.CreateRequest(p.ID, "me", "Delete me", "")
		if err != nil {
			t.Fatal(err)
		}
		exchange(t, mac, cloud)
		deleter, editor := cloud, mac
		if !deleteOnCloud {
			deleter, editor = mac, cloud
		}
		if err := deleter.DeleteRequest(p.ID, r.Number); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 3; i++ {
			if _, err := editor.Reply(p.ID, r.Number, "me", "", fmt.Sprint("offline ", i)); err != nil {
				t.Fatal(err)
			}
		}
		exchange(t, mac, cloud)
		exchange(t, cloud, mac)
		for name, s := range map[string]Store{"cloud": cloud, "mac": mac} {
			if _, err := s.Request(p.ID, r.Number); !errors.Is(err, ErrNotFound) {
				t.Fatalf("INV-B9: deleted on the %v side, the request came back on the %s: %v", map[bool]string{true: "cloud", false: "Mac"}[deleteOnCloud], name, err)
			}
		}
	}
}

// INV-S1: RunHandle.String and ParseRunHandle round-trip every handle whose
// fields are non-empty, slash-free and free of surrounding space.
func FuzzRunHandleRoundTrip(f *testing.F) {
	f.Add("fennec", 12, "claude", "0123456789abcdef0123456789abcdef", "")
	f.Add("work-2", 1, "codex", "amber-cedar-falcon", "mac")
	f.Fuzz(func(t *testing.T, project string, number int, agent, session, scope string) {
		for _, field := range []string{project, agent, session, scope} {
			if strings.Contains(field, "/") || strings.TrimSpace(field) != field {
				return
			}
		}
		if project == "" || agent == "" || session == "" || number < 1 {
			return
		}
		h := RunHandle{Project: project, Number: number, Agent: agent, Session: session, Scope: scope}
		got, err := ParseRunHandle(h.String())
		if err != nil || got != h {
			t.Fatalf("INV-S1: %q parsed back as %+v, %v", h.String(), got, err)
		}
	})
}

// INV-S2: Span.String and ParseSpan round-trip every positive whole-second
// span, and JSON keeps it.
func FuzzSpanRoundTrip(f *testing.F) {
	for _, seconds := range []int64{1, 59, 60, 3600, 86400, 90061, 7 * 86400} {
		f.Add(seconds)
	}
	f.Fuzz(func(t *testing.T, seconds int64) {
		if seconds <= 0 || seconds > 1<<33 {
			return
		}
		span := Span(time.Duration(seconds) * time.Second)
		got, err := ParseSpan(span.String())
		if err != nil || got != span {
			t.Fatalf("INV-S2: %d s wrote %q and read back %v, %v", seconds, span.String(), got, err)
		}
		data, err := json.Marshal(span)
		if err != nil {
			t.Fatal(err)
		}
		var back Span
		if err := json.Unmarshal(data, &back); err != nil || back != span {
			t.Fatalf("INV-S2: JSON %s read back as %v, %v", data, back, err)
		}
	})
}
