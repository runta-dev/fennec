//go:build invariantrepro

package board

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// These tests reproduce invariant counterexamples documented in
// docs/invariants/README.md. They fail on purpose until the bugs are fixed;
// run them with scripts/check-invariants.sh (build tag invariantrepro).

// replicate runs one client replication round the way
// internal/cli/board_replication.go does: the client sends every event after
// the cloud's last returned cursor, applies the reply, and keeps the reply's
// cursor for the next round.
func replicate(t *testing.T, client, cloud Store, peerSeen *map[string]uint64) {
	t.Helper()
	outbound, err := client.Sync(Exchange{Seen: *peerSeen})
	if err != nil {
		t.Fatal(err)
	}
	incoming, err := cloud.Sync(outbound)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = client.Sync(incoming); err != nil {
		t.Fatal(err)
	}
	*peerSeen = incoming.Seen
}

// INV-B1: every event a replica commits eventually reaches the cloud journal.
// The cloud rewrites an accepted routing claim's clock to state.Clock+1
// (replica.go, COD-91) and then acknowledges Seen[origin] at the rewritten
// clock, which skips the origin's later events with clocks in between.
func TestReproCloudRoutingClockBumpDropsLaterEvents(t *testing.T) {
	cloud := testStore(t)
	cloud.Role = "cloud"
	owner := testStore(t)
	owner.Role = "local"
	peer := testStore(t)
	peer.Role = "local"

	fresh := time.Now().UTC().Format(time.RFC3339)
	if err := owner.SetRouting(Routing{Device: "owner", LeaseAt: fresh, Locations: map[string]string{"claude": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	var ownerSeen, peerSeen map[string]uint64
	replicate(t, owner, cloud, &ownerSeen)

	p, err := cloud.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	replicate(t, peer, cloud, &peerSeen)

	// The cloud keeps writing (scheduler, run state) while the peer is quiet,
	// so its Lamport clock runs ahead of the peer's.
	for i := 0; i < 5; i++ {
		if _, err := cloud.CreateRequest(p.ID, "cloud", "cloud work", ""); err != nil {
			t.Fatal(err)
		}
	}

	// fen takeover on the peer, then an ordinary write before the next round.
	if err := peer.SetRouting(Routing{Device: "peer", LeaseAt: fresh, Takeover: true, Locations: map[string]string{"claude": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := peer.UpdateProject(p.ID, []byte(`{"description":"written on the peer after takeover"}`)); err != nil {
		t.Fatal(err)
	}
	replicate(t, peer, cloud, &peerSeen)
	replicate(t, peer, cloud, &peerSeen)

	if got := cloud.Routing().Device; got != "peer" {
		t.Fatalf("takeover not accepted: device=%q", got)
	}
	got, err := cloud.Project(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != "written on the peer after takeover" {
		t.Fatalf("INV-B1 violated: the peer's write after its takeover never reached the cloud (cloud description %q, peer cursor on cloud %d)", got.Description, peerSeen[peerOrigin(t, peer)])
	}
}

func peerOrigin(t *testing.T, s Store) string {
	t.Helper()
	state, err := s.loadReplica()
	if err != nil {
		t.Fatal(err)
	}
	return state.ID
}

// pinnedStore is a test store whose replica id is fixed, so which replica
// wins a Lamport tie (the higher origin) is deterministic.
func pinnedStore(t *testing.T, role, id string) Store {
	t.Helper()
	s := testStore(t)
	s.Role = role
	if err := os.MkdirAll(filepath.Dir(s.replicaPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(s.replicaPath(), ReplicaState{ID: id, Seen: map[string]uint64{}}); err != nil {
		t.Fatal(err)
	}
	return s
}

const (
	lowOrigin  = "00000000000000000000000000000001"
	highOrigin = "ffffffffffffffffffffffffffffffff"
)

// mergeCase builds a request on the cloud, replicates it to the Mac, applies
// base on the cloud first, then mac and cloud concurrently after pad
// unrelated Mac writes, and exchanges until both agree.
func mergeCase(t *testing.T, macID, cloudID string, pad int, base, onMac, onCloud string) (Store, string, Request) {
	t.Helper()
	ops := map[string]lifecycleOp{}
	for _, op := range lifecycleOps() {
		ops[op.name] = op
	}
	cloud := pinnedStore(t, "cloud", cloudID)
	mac := pinnedStore(t, "local", macID)
	p, n := newLifecycleRequest(t, cloud)
	if base != "" {
		_ = ops[base].run(cloud, p, n)
	}
	exchange(t, mac, cloud)
	for i := 0; i < pad; i++ {
		if _, err := mac.UpdateProject(p, json.RawMessage(fmt.Sprintf(`{"description":"pad %d"}`, i))); err != nil {
			t.Fatal(err)
		}
	}
	_ = ops[onMac].run(mac, p, n)
	_ = ops[onCloud].run(cloud, p, n)
	exchange(t, mac, cloud)
	exchange(t, cloud, mac)
	r, err := cloud.Request(p, n)
	if err != nil {
		t.Fatal(err)
	}
	return cloud, p, r
}

// INV-B7: Request.Session is the fence token every agent verb checks, and it
// names the last run. Session merges as a plain field while runs are ordered
// by first-seen version, so two runs begun apart can leave Session naming the
// one that is not last.
func TestReproConcurrentRunsBreakSessionFence(t *testing.T) {
	for _, origins := range [][2]string{{lowOrigin, highOrigin}, {highOrigin, lowOrigin}} {
		for pad := 0; pad <= 3; pad++ {
			cloud, p, r := mergeCase(t, origins[0], origins[1], pad, "finished", "retry", "followup")
			if len(r.Runs) > 0 && r.Session != r.Runs[len(r.Runs)-1].ID {
				last := r.Runs[len(r.Runs)-1]
				_, err := cloud.Complete(p, r.Number, last.ID, last.Agent, "done", "")
				t.Fatalf("INV-B7 violated (Mac origin %.4s, cloud origin %.4s, pad %d): after a Mac retry and a cloud follow-up, Session %.8s is not the last run %.8s; the last run reporting back gets %v",
					origins[0], origins[1], pad, r.Session, last.ID, err)
			}
		}
	}
}

// singleReplicaPairs is every (status, last run state) one replica reaches
// with lifecycleOps within four operations (TestLifecycleMergeExploration
// finds the same set at depth three and four).
var singleReplicaPairs = map[string]bool{
	"failed/failed": true, "resolved/asking": true, "resolved/failed": true, "resolved/stalled": true,
	"resolved/stopped": true, "working/running": true, "working/starting": true, "you/asking": true,
	"you/stalled": true, "you/stopped": true,
}

// INV-B8: a merge of two replicas' lifecycle writes is a state one replica
// can reach. Status and the run's state are separate fields with separate
// clocks, so the merge can pair a status with a run state no transition
// produces (here a failed request whose run is running).
func TestReproMergeMakesUnreachableLifecycleState(t *testing.T) {
	cases := [][2]string{{"finished", "live"}, {"stop-retry", "live"}}
	for _, c := range cases {
		for _, origins := range [][2]string{{lowOrigin, highOrigin}, {highOrigin, lowOrigin}} {
			for pad := 0; pad <= 3; pad++ {
				_, _, r := mergeCase(t, origins[0], origins[1], pad, "", c[0], c[1])
				if !singleReplicaPairs[lifecyclePair(r)] {
					t.Fatalf("INV-B8 violated (Mac %s, cloud %s, Mac origin %.4s, pad %d): merged request is %s, which no single replica reaches",
						c[0], c[1], origins[0], pad, lifecyclePair(r))
				}
			}
		}
	}
}

// INV-R1: at most one holder of a run's start lock. TryStartLock's release
// unlinks the lock file before unlocking it, so a caller that opened the old
// file just before the unlink locks an orphaned inode once it is unlocked,
// while the next caller creates and locks a new file at the same path.
func TestReproStartLockUnlinkLetsTwoHoldersIn(t *testing.T) {
	s := testStore(t)
	const id = "0123456789abcdef0123456789abcdef"
	releaseA, err := s.TryStartLock(id)
	if err != nil {
		t.Fatal(err)
	}
	// C is a TryStartLock call between its OpenFile and its Flock.
	c, err := os.OpenFile(filepath.Join(s.root(), "starting", id), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	releaseA()
	releaseB, err := s.TryStartLock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseB()
	if err := syscall.Flock(int(c.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
		t.Fatal("INV-R1 violated: B holds the start lock from TryStartLock and C holds it too, on the file A unlinked before unlocking")
	}
}

// The same race found by contention alone: eight goroutines taking and
// releasing one run's start lock.
func TestReproStartLockContention(t *testing.T) {
	s := testStore(t)
	const id = "0123456789abcdef0123456789abcdef"
	var holders, maxHolders atomic.Int32
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 2000 && maxHolders.Load() < 2; i++ {
				release, err := s.TryStartLock(id)
				if err != nil {
					continue
				}
				now := holders.Add(1)
				for old := maxHolders.Load(); now > old && !maxHolders.CompareAndSwap(old, now); old = maxHolders.Load() {
				}
				time.Sleep(10 * time.Microsecond)
				holders.Add(-1)
				release()
			}
		}()
	}
	wg.Wait()
	if maxHolders.Load() > 1 {
		t.Fatalf("INV-R1 violated: %d goroutines held one run's start lock at once", maxHolders.Load())
	}
}

// INV-S2 counterexample: Span.String writes a positive span under a second as
// "0s", which ParseSpan reads as no span at all.
func TestReproSubSecondSpanReadsBackAsZero(t *testing.T) {
	span := Span(500 * time.Millisecond)
	got, err := ParseSpan(span.String())
	if err != nil || got == 0 {
		t.Fatalf("INV-S2 violated: %v wrote %q and read back %v (%v)", span.D(), span.String(), got, err)
	}
}

// INV-B2: (project, number) is unique across replicas. The cloud counts on by
// one (FEN-438) and a local replica only bumps an even Next to odd, so both
// take the same odd number when they file while apart.
func TestReproOfflineRequestNumberCollision(t *testing.T) {
	local := testStore(t)
	local.Role = "local"
	cloud := testStore(t)
	cloud.Role = "cloud"
	p, err := cloud.CreateProject(Project{Name: "Work"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := cloud.CreateRequest(p.ID, "me", "first", ""); err != nil {
			t.Fatal(err)
		}
	}
	exchange(t, local, cloud)
	exchange(t, cloud, local)

	fromCloud, err := cloud.CreateRequest(p.ID, "me", "filed on the cloud", "")
	if err != nil {
		t.Fatal(err)
	}
	fromLocal, err := local.CreateRequest(p.ID, "me", "filed offline on the Mac", "")
	if err != nil {
		t.Fatal(err)
	}
	if fromCloud.Number == fromLocal.Number {
		exchange(t, local, cloud)
		merged, _ := cloud.Request(p.ID, fromCloud.Number)
		t.Fatalf("INV-B2 violated: cloud and local both filed #%d; after sync the cloud holds one merged request titled %q with %d messages", fromCloud.Number, merged.Title, len(merged.Messages))
	}
}
