package board

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestSyncIdleFastPathSkipsFullDecode(t *testing.T) {
	s, _, _ := journalBoard(t)
	h0, err := s.replicaHeader()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]uint64{}
	for k, v := range h0.Seen {
		seen[k] = v
	}
	// Backdate project directories so seededDirs hits on steady-state idle sync.
	past := time.Now().Add(-2 * time.Second)
	_ = filepath.Walk(filepath.Join(s.root(), "projects"), func(path string, info os.FileInfo, err error) error {
		if err == nil && info.IsDir() {
			_ = os.Chtimes(path, past, past)
		}
		return nil
	})
	// Prime seededDirs once, then clear replicas so replica.json is unread.
	if _, err := s.Sync(Exchange{Seen: seen}); err != nil {
		t.Fatal(err)
	}
	replicas.Delete(s.replicaPath())

	out, err := s.Sync(Exchange{Seen: seen})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Events) != 0 || out.More {
		t.Fatalf("idle sync returned %d events (more=%v)", len(out.Events), out.More)
	}
	if v, ok := replicas.Load(s.replicaPath()); !ok || v.(cachedReplica).state != nil {
		t.Fatalf("idle sync decoded full replica state: ok=%v", ok)
	}
	// Mutating the returned Seen map must not affect cached header state.
	out.Seen["mutated"] = 999
	h1, err := s.replicaHeader()
	if err != nil {
		t.Fatal(err)
	}
	if _, leaked := h1.Seen["mutated"]; leaked {
		t.Fatal("mutating Sync out.Seen corrupted cached replicaHeader")
	}
}

func TestSyncAppendsReplicaLogAndCompactsWithIndexWhenDigestWritesFalse(t *testing.T) {
	origMin, origMaxEvents := journalLogMinBaseBytes, journalLogMaxEvents
	journalLogMinBaseBytes = 1
	journalLogMaxEvents = 3
	t.Cleanup(func() {
		journalLogMinBaseBytes = origMin
		journalLogMaxEvents = origMaxEvents
	})

	s, p, _ := journalBoard(t)
	state0, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	// Start from a compacted base with digestWrites disabled (long-lived daemon mode).
	digestWrites.Store(false)
	if err := s.saveReplica(state0); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(s.replicaIndexPath())
	baseIno := inode(t, s.replicaPath())
	baseCount := len(state0.Events)

	peerOrigin := strings.Repeat("d", 32)
	obj := fmt.Sprintf("projects/%s/requests/1.json", p.ID)
	nextClock := state0.Clock + 1

	// Two inbound 1-event syncs must append to replica.log without rewriting replica.json.
	for i := 1; i <= 2; i++ {
		clk := nextClock
		nextClock++
		ev := Mutation{
			Version: Version{Clock: clk, Origin: peerOrigin},
			Object:  obj,
			Fields:  map[string]json.RawMessage{"title": json.RawMessage(fmt.Sprintf(`"Synced %d"`, i))},
		}
		out, err := s.Sync(Exchange{Events: []Mutation{ev}})
		if err != nil {
			t.Fatalf("sync %d: %v", i, err)
		}
		if out.Seen[peerOrigin] != clk {
			t.Fatalf("sync %d: seen=%d want %d", i, out.Seen[peerOrigin], clk)
		}
		if inode(t, s.replicaPath()) != baseIno {
			t.Fatalf("sync %d rewrote replica.json instead of appending to replica.log", i)
		}
		if _, err := os.Stat(s.replicaLogPath()); err != nil {
			t.Fatalf("sync %d left no replica.log: %v", i, err)
		}
		r, err := s.Request(p.ID, 1)
		if err != nil || r.Title != fmt.Sprintf("Synced %d", i) {
			t.Fatalf("sync %d not materialized: title=%q err=%v", i, r.Title, err)
		}
	}

	// A rejected cloud routing event must still advance Seen in replica.log
	// without rewriting replica.json and survive reload.
	if err := s.SetRouting(Routing{Device: "mac-owner", LeaseAt: time.Now().UTC().Format(time.RFC3339), Locations: map[string]string{"claude": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	// Reset to clean compacted base with 0 log events before testing rejection + compaction.
	state1, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveReplica(state1); err != nil {
		t.Fatal(err)
	}
	baseIno = inode(t, s.replicaPath())
	baseCount = len(state1.Events)
	_ = os.Remove(s.replicaIndexPath())

	rogueOrigin := strings.Repeat("e", 32)
	rogueOut, err := s.Sync(Exchange{
		Events: []Mutation{{
			Version: Version{Clock: 50, Origin: rogueOrigin},
			Object:  "routing.json",
			Fields:  map[string]json.RawMessage{"device": json.RawMessage(`"mac-rogue"`)},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rogueOut.Seen[rogueOrigin] != 50 {
		t.Fatalf("rejected routing event did not advance Seen: %+v", rogueOut.Seen)
	}
	if inode(t, s.replicaPath()) != baseIno {
		t.Fatal("rejected routing event rewrote replica.json instead of appending to replica.log")
	}
	replicas.Delete(s.replicaPath())
	reloaded, err := s.loadReplica()
	if err != nil || reloaded.Seen[rogueOrigin] != 50 || len(reloaded.Events) != baseCount {
		t.Fatalf("reload after rejected routing log append: seen=%d events=%d want %d err=%v", reloaded.Seen[rogueOrigin], len(reloaded.Events), baseCount, err)
	}

	// Four more inbound events cross journalLogMaxEvents (3) -> must compact
	// replica.json, remove replica.log, AND write cache/replica.index even with
	// digestWrites=false.
	digestWrites.Store(false)
	for i := 3; i <= 6; i++ {
		clk := nextClock
		nextClock++
		ev := Mutation{
			Version: Version{Clock: clk, Origin: peerOrigin},
			Object:  obj,
			Fields:  map[string]json.RawMessage{"title": json.RawMessage(fmt.Sprintf(`"Synced %d"`, i))},
		}
		if _, err := s.Sync(Exchange{Events: []Mutation{ev}}); err != nil {
			t.Fatalf("sync %d: %v", i, err)
		}
	}
	if inode(t, s.replicaPath()) == baseIno {
		t.Fatal("replica.json did not compact after exceeding journalLogMaxEvents")
	}
	if _, err := os.Stat(s.replicaLogPath()); !os.IsNotExist(err) {
		t.Fatalf("replica.log still exists after compaction: %v", err)
	}
	if _, err := os.Stat(s.replicaIndexPath()); err != nil {
		t.Fatalf("compaction with digestWrites=false did not write cache/replica.index: %v", err)
	}
	// Verify the index written on compaction actually matches replica.json.
	f, err := os.Open(s.replicaPath())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	baseHead, offset, ok := readJournalHeadWithOffset(f)
	if !ok {
		t.Fatal("compacted replica.json not in header-first layout")
	}
	baseKey, err := statKey(s.replicaPath())
	if err != nil {
		t.Fatal(err)
	}
	spans, found, hit := lookupJournalIndex(s.replicaIndexPath(), baseKey, offset, baseHead.Events, obj)
	if !hit || !found || len(spans) == 0 {
		t.Fatalf("compacted replica.index lookup failed: hit=%v found=%v spans=%d", hit, found, len(spans))
	}
}

func TestSyncIndexedOutboundCatchUpMultiOrigin(t *testing.T) {
	a := Store{Home: t.TempDir(), Role: "cloud"}
	b := Store{Home: t.TempDir(), Role: "local"}
	p, err := a.CreateProject(Project{Name: "Multi"})
	if err != nil {
		t.Fatal(err)
	}
	origin1 := strings.Repeat("1", 32)
	origin2 := strings.Repeat("2", 32)
	obj1 := fmt.Sprintf("projects/%s/requests/1.json", p.ID)
	// Seed interleaved multi-origin events into a.
	var batch []Mutation
	for i := uint64(1); i <= 20; i++ {
		batch = append(batch,
			Mutation{Version: Version{Clock: i, Origin: origin1}, Object: obj1, Fields: map[string]json.RawMessage{"title": json.RawMessage(fmt.Sprintf(`"o1-%d"`, i))}},
			Mutation{Version: Version{Clock: i * 2, Origin: origin2}, Object: obj1, Fields: map[string]json.RawMessage{"author": json.RawMessage(fmt.Sprintf(`"o2-%d"`, i))}},
		)
	}
	if _, err := a.Sync(Exchange{Events: batch}); err != nil {
		t.Fatal(err)
	}
	// Ask for only tail delta from origin1 (after 18) and origin2 (after 36), caught up on a's own origin.
	h, err := a.replicaHeader()
	if err != nil {
		t.Fatal(err)
	}
	out, err := a.Sync(Exchange{Seen: map[string]uint64{
		h.ID:    h.Seen[h.ID],
		origin1: 18,
		origin2: 36,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Events) != 4 || out.More {
		t.Fatalf("expected 4 delta events (2 per origin), got %d (more=%v)", len(out.Events), out.More)
	}
	// Full paged catch-up into b must converge.
	seen := map[string]uint64{}
	for more := true; more; {
		step, err := a.Sync(Exchange{Seen: seen})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := b.Sync(step)
		if err != nil {
			t.Fatal(err)
		}
		more, seen = step.More, reply.Seen
	}
	ra, err := a.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := b.Request(p.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ra.Title != rb.Title || ra.Author != rb.Author {
		t.Fatalf("replicas diverged: a=(%q,%q) b=(%q,%q)", ra.Title, ra.Author, rb.Title, rb.Author)
	}
}

func TestSyncSeedObjectsUsesIndexWithoutFullDecode(t *testing.T) {
	origMin := journalLogMinBaseBytes
	journalLogMinBaseBytes = 1
	t.Cleanup(func() { journalLogMinBaseBytes = origMin })

	s, p, _ := journalBoard(t)
	state0, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	// Compact so cache/replica.index exists on disk.
	if err := s.saveReplica(state0); err != nil {
		t.Fatal(err)
	}
	h, err := s.replicaHeader()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]uint64{}
	for k, v := range h.Seen {
		seen[k] = v
	}

	// Clear all caches so seedDir misses seededDirs and must check known objects.
	replicas.Delete(s.replicaPath())
	seededDirs.Clear()

	out, err := s.Sync(Exchange{Seen: seen})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Events) != 0 {
		t.Fatalf("expected 0 events, got %d", len(out.Events))
	}
	if v, ok := replicas.Load(s.replicaPath()); !ok || v.(cachedReplica).state != nil {
		t.Fatalf("seedObjects decoded full replica.json despite cache/replica.index: ok=%v", ok)
	}

	// Now drop an unjournaled pre-journal request into projects/<p>/requests/99.json;
	// seedObjects must discover and commit it.
	unseeded := Request{Number: 99, Title: "Pre-journal thread", Status: NeedsYou, Author: "you", Created: time.Now().UTC(), Updated: time.Now().UTC()}
	if err := writeJSON(s.requestPath(p.ID, 99), unseeded); err != nil {
		t.Fatal(err)
	}
	seededDirs.Clear()
	out2, err := s.Sync(Exchange{Seen: seen})
	if err != nil {
		t.Fatal(err)
	}
	found99 := false
	for _, ev := range out2.Events {
		if ev.Object == fmt.Sprintf("projects/%s/requests/99.json", p.ID) {
			found99 = true
		}
	}
	if !found99 {
		t.Fatalf("seedObjects missed newly written unjournaled request 99: %+v", out2.Events)
	}
}

func TestSyncRoutingOriginDevicesIncremental(t *testing.T) {
	cloud := Store{Home: t.TempDir(), Role: "cloud"}
	owner := Store{Home: t.TempDir(), Role: "local"}
	peer := Store{Home: t.TempDir(), Role: "local"}
	now := time.Now().UTC().Format(time.RFC3339)

	if err := owner.SetRouting(Routing{Device: "mac-owner", LeaseAt: now, Locations: map[string]string{"claude": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	out, err := owner.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.Sync(out); err != nil {
		t.Fatal(err)
	}

	// Explicit takeover by peer in one Sync call, followed by peer updating
	// local-control.json in a SEPARATE Sync call (requires incrementally
	// updated originDevice on cachedReplica).
	if err := peer.SetRouting(Routing{Device: "mac-peer", LeaseAt: now, Takeover: true, Locations: map[string]string{"claude": "local"}}); err != nil {
		t.Fatal(err)
	}
	peerRouting, err := peer.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := cloud.Sync(peerRouting)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := peer.Sync(reply); err != nil {
		t.Fatal(err)
	}
	if cloud.Routing().Device != "mac-peer" {
		t.Fatalf("takeover not applied: %+v", cloud.Routing())
	}

	if err := peer.SetPrimary(true); err != nil {
		t.Fatal(err)
	}
	peerControl, err := peer.Sync(Exchange{Seen: reply.Seen})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.Sync(peerControl); err != nil {
		t.Fatal(err)
	}
	if !cloud.LocalControl().Primary {
		t.Fatal("new owner's local-control.json update rejected because originDevice was not incrementally updated")
	}
}

func TestRecoverLockFreeFastPathAndFallback(t *testing.T) {
	// Empty store: Recover succeeds without creating .lock.
	empty := Store{Home: t.TempDir(), Role: "cloud"}
	if err := empty.Recover(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(empty.root(), ".lock")); !os.IsNotExist(err) {
		t.Fatalf("Recover on empty store created .lock: %v", err)
	}

	// Clean materialized store: Recover must NOT acquire LOCK_EX on the fast path.
	s, p, _ := journalBoard(t)
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	// Hold an exclusive flock on .lock from another open file description.
	lockFile, err := os.OpenFile(filepath.Join(s.root(), ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lockFile.Close()
		t.Fatalf("failed to acquire test LOCK_EX: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		// Both warm cached and cold-recovered-map fast paths must complete without blocking on LOCK_EX.
		if err := s.Recover(); err != nil {
			done <- err
			return
		}
		recovered.Delete(s.replicaPath())
		done <- s.Recover()
	}()
	select {
	case err := <-done:
		if err != nil {
			lockFile.Close()
			t.Fatalf("lock-free Recover failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		lockFile.Close()
		t.Fatal("Recover blocked on LOCK_EX instead of taking lock-free fast path")
	}
	_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
	lockFile.Close()

	// Fallback: deleting replica-applied.json and a request file forces LOCK_EX recovery.
	if err := os.Remove(s.appliedPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.requestPath(p.ID, 1)); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Request(p.ID, 1); err != nil {
		t.Fatalf("Recover did not restore missing request after applied marker removal: %v", err)
	}
}

func TestHandlerSingletonPerStoreAndDial(t *testing.T) {
	home := t.TempDir()
	s1 := Store{Home: home, Role: "cloud"}
	s2 := Store{Home: home, Role: "cloud"}
	h1 := s1.Handler()
	h2 := s2.Handler()
	if h1 != h2 {
		t.Fatal("expected identical Store values to share cached http.Handler")
	}

	// Distinct Role / Namespace / Home must not share handlers.
	hLocal := (Store{Home: home, Role: "local"}).Handler()
	hNS := (Store{Home: home, Role: "local", Namespace: "ns1"}).Handler()
	if h1 == hLocal {
		t.Fatal("cloud and local stores shared cached handler")
	}
	if hLocal == hNS {
		t.Fatal("different namespaces shared cached handler")
	}

	// Custom Now/RunID must build a fresh uncached handler.
	hCustom := (Store{Home: home, Role: "cloud", Now: func() time.Time { return time.Unix(0, 0) }}).Handler()
	if h1 == hCustom {
		t.Fatal("store with custom Now reused cached default handler")
	}

	// Concurrent Store.Dial calls work cleanly against the shared handler.
	if _, err := s1.CreateProject(Project{Name: "DialTest"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client := &http.Client{
				Transport: &http.Transport{
					DialContext:       func(ctx context.Context, _, _ string) (net.Conn, error) { return s1.Dial(ctx) },
					DisableKeepAlives: true,
				},
			}
			resp, err := client.Get("http://board.fennec/v1/projects")
			if err != nil {
				errs <- err
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				errs <- fmt.Errorf("status %d", resp.StatusCode)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestSameJSONFastPath(t *testing.T) {
	cases := []struct {
		name string
		a, b json.RawMessage
		want bool
	}{
		{"identical", json.RawMessage(`{"a":1,"b":"x"}`), json.RawMessage(`{"a":1,"b":"x"}`), true},
		{"different_whitespace", json.RawMessage(`{"a": 1, "b": "x"}`), json.RawMessage(`{"b":"x","a":1}`), true},
		{"different_values", json.RawMessage(`{"a":1}`), json.RawMessage(`{"a":2}`), false},
		{"both_nil", nil, nil, false},
		{"one_empty", json.RawMessage(`null`), nil, false},
		{"invalid_different", json.RawMessage(`{bad`), json.RawMessage(`{other`), false},
	}
	for _, tc := range cases {
		if got := sameJSON(tc.a, tc.b); got != tc.want {
			t.Errorf("%s: sameJSON(%q, %q) = %v, want %v", tc.name, tc.a, tc.b, got, tc.want)
		}
	}
}
