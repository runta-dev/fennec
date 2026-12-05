//go:build invariantrepro

package threadrunner

import (
	"context"
	"testing"
	"time"

	"fennec/internal/board"
)

// INV-R3 (docs/invariants/README.md, formal/tla/RunStart.tla config crash):
// a run's session is started once. The creator started the session and
// crashed before Reconcile(live) recorded it, so the run is still starting
// and its lock is free; the scheduler tick read its session listing before
// the session came up, and pickUp acts on that stale reading.
func TestReproStaleListingRestartsCrashedCreatorsRun(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	p, r := startingRequest(t, store)
	e := &executorFixture{}
	state := "" // the tick's listing, read before the session was up
	if err := e.Start(context.Background(), p, r, board.Prompt{}); err != nil {
		t.Fatal(err)
	}
	runner := Runner{Store: store, Executor: e}
	if err := runner.pickUp(context.Background(), p.ID, r, state, store.LocalControl()); err != nil {
		t.Fatal(err)
	}
	if e.starts > 1 {
		t.Fatalf("INV-R3 violated: run %s was started %d times; its first session was live", r.Session, e.starts)
	}
}

// INV-H1 (docs/invariants/README.md, formal/tla/PrimaryHandoff.tla): at most
// one Mac starts a run routed "local". A run names only "local", and each Mac
// starts it when its own replica says Primary; the old owner keeps Primary
// until its next caught-up exchange, so a takeover while a run is starting
// lets both Macs start it. This follows the model's shortest trace.
func TestReproTakeoverStartsLocalRunOnTwoMacs(t *testing.T) {
	cloud := board.Store{Home: t.TempDir(), Role: "cloud"}
	owner := board.Store{Home: t.TempDir(), Role: "local"}
	peer := board.Store{Home: t.TempDir(), Role: "local"}
	fresh := time.Now().UTC().Format(time.RFC3339)
	local := map[string]string{"claude": "local"}

	if err := owner.SetRouting(board.Routing{Device: "owner-mac", LeaseAt: fresh, Locations: local}); err != nil {
		t.Fatal(err)
	}
	if err := owner.SetPrimary(true); err != nil {
		t.Fatal(err)
	}
	p, r := startingRequest(t, owner)
	syncStores(t, owner, cloud)
	syncStores(t, peer, cloud)

	// fen takeover on the peer; the replication loop then sets Primary from
	// mayClaimBoardPrimary (routing Device is this Mac).
	if err := peer.SetRouting(board.Routing{Device: "peer-mac", LeaseAt: fresh, Takeover: true, Locations: local}); err != nil {
		t.Fatal(err)
	}
	syncStores(t, peer, cloud)
	if err := peer.SetPrimary(peer.Routing().Device == "peer-mac"); err != nil {
		t.Fatal(err)
	}

	ownerExec, peerExec := &executorFixture{}, &executorFixture{}
	step(t, Runner{Store: owner, Executor: ownerExec})
	step(t, Runner{Store: peer, Executor: peerExec})

	if got, _ := peer.Request(p.ID, r.Number); ownerExec.starts+peerExec.starts > 1 {
		t.Fatalf("INV-H1 violated: run %s started on both Macs (owner %d, peer %d; peer replica status %s)",
			r.Session, ownerExec.starts, peerExec.starts, got.Status)
	}
}
