package cli

import (
	"fennec/internal/board"
	"testing"
	"time"
)

type routingClient struct {
	s     *daemonServices
	store board.Store
}

func newRoutingClient(t *testing.T, device string, selected ...string) *routingClient {
	t.Helper()
	home := t.TempDir()
	chosen := map[string]bool{}
	for _, agent := range selected {
		chosen[agent] = true
	}
	store := board.Store{Home: home, Role: "local", Namespace: "shared"}
	if err := store.MarkInitialSyncDone(); err != nil {
		t.Fatal(err)
	}
	return &routingClient{
		s:     &daemonServices{home: home, selected: chosen, config: brokerConfiguration{RuntimeID: "runtime", Device: device}},
		store: store,
	}
}

func (c *routingClient) tick(t *testing.T) {
	t.Helper()
	if err := publishBoardRouting(c.s, c.store); err != nil {
		t.Fatal(err)
	}
}

func routingEvents(t *testing.T, store board.Store) int {
	t.Helper()
	out, err := store.Sync(board.Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range out.Events {
		if event.Object == "routing.json" {
			count++
		}
	}
	return count
}

func replicate(t *testing.T, clients ...*routingClient) {
	t.Helper()
	for range 2 {
		for i, from := range clients {
			out, err := from.store.Sync(board.Exchange{})
			if err != nil {
				t.Fatal(err)
			}
			for j, to := range clients {
				if i == j {
					continue
				}
				if _, err = to.store.Sync(out); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestBoardRoutingNoRewriteWhenUnchanged(t *testing.T) {
	allowBoardRoutingPublish(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	c := newRoutingClient(t, "device-a", "claude")
	c.store.Now = func() time.Time { return now }
	c.tick(t)
	first := routingEvents(t, c.store)
	if first == 0 {
		t.Fatal("first publish wrote nothing")
	}
	for range 25 {
		c.tick(t)
	}
	if got := routingEvents(t, c.store); got != first {
		t.Fatalf("unchanged routing was rewritten: %d events after first write, %d later", first, got)
	}
}

func TestBoardRoutingStableUnderCompetingClients(t *testing.T) {
	allowBoardRoutingPublish(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	a := newRoutingClient(t, "ab86e76b", "claude")
	b := newRoutingClient(t, "9838de70", "codex")
	c := newRoutingClient(t, "97c72208")
	clients := []*routingClient{a, b, c}
	for _, client := range clients {
		client.store.Now = clock
	}
	var settled board.Routing
	events := 0
	for tick := 0; tick < 40; tick++ {
		for _, client := range clients {
			client.tick(t)
		}
		replicate(t, clients...)
		if tick == 9 {
			settled = a.store.Routing()
			events = routingEvents(t, a.store)
			if settled.Device == "" {
				t.Fatal("no device after ten ticks")
			}
		}
		if tick > 9 {
			for i, client := range clients {
				if got := client.store.Routing(); got.Device != settled.Device {
					t.Fatalf("tick %d: client %d device changed from %q to %q", tick, i, settled.Device, got.Device)
				}
			}
		}
	}
	if got := routingEvents(t, a.store); got != events {
		t.Fatalf("routing.json kept growing after convergence: %d events at tick 10, %d at the end", events, got)
	}
}

func TestBoardRoutingEmptyDeviceNeverClaims(t *testing.T) {
	c := newRoutingClient(t, "", "claude")
	for range 3 {
		c.tick(t)
	}
	if got := c.store.Routing(); got.Device != "" || len(got.Locations) != 0 || routingEvents(t, c.store) != 0 {
		t.Fatalf("a client without a device published routing: %+v", got)
	}
	if ownsBoardRouting(board.Routing{}, "") {
		t.Fatal("empty device owns an empty board")
	}
}

func TestBoardRoutingNonLowestHolderStaysPut(t *testing.T) {
	allowBoardRoutingPublish(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	holder := newRoutingClient(t, "zz-holder", "claude")
	holder.store.Now = clock
	peer := newRoutingClient(t, "aa-peer", "codex")
	peer.store.Now = clock
	holder.tick(t)
	replicate(t, holder, peer)
	if holder.store.Routing().Device != "zz-holder" {
		t.Fatalf("holder did not claim: %+v", holder.store.Routing())
	}
	for range 20 {
		now = now.Add(time.Second)
		holder.tick(t)
		peer.tick(t)
		replicate(t, holder, peer)
		if got := holder.store.Routing().Device; got != "zz-holder" {
			t.Fatalf("lower-id peer stole Device while holder was live: %q", got)
		}
		if got := peer.store.Routing().Device; got != "zz-holder" {
			t.Fatalf("peer view lost holder: %q", got)
		}
	}
}

func TestBoardRoutingStaleLeaseDoesNotAllowAutomaticTakeover(t *testing.T) {
	allowBoardRoutingPublish(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	holder := newRoutingClient(t, "zz-holder", "claude")
	holder.store.Now = clock
	peer := newRoutingClient(t, "aa-peer", "codex")
	peer.store.Now = clock
	holder.tick(t)
	replicate(t, holder, peer)
	lease := holder.store.Routing().LeaseAt
	if lease == "" {
		t.Fatal("holder wrote no lease_at")
	}
	now = now.Add(2*time.Minute + time.Second)
	peer.tick(t)
	replicate(t, holder, peer)
	if got := peer.store.Routing(); got.Device != "zz-holder" || got.LeaseAt != lease {
		t.Fatalf("peer stole routing on stale lease: %+v", got)
	}
	if mayClaimBoardPrimary(peer.s.home, peer.store, "aa-peer") {
		t.Fatal("non-owner peer claimed primary on stale lease")
	}
	if got := holder.store.Routing(); got.Device != "zz-holder" || got.LeaseAt != lease {
		t.Fatalf("holder view changed after peer stale-lease tick: %+v", got)
	}
}

func TestBoardRoutingExplicitTakeoverWinsOverLiveHolder(t *testing.T) {
	allowBoardRoutingPublish(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	holder := newRoutingClient(t, "zz-holder", "claude")
	holder.store.Now = clock
	peer := newRoutingClient(t, "aa-peer", "codex")
	peer.store.Now = clock
	holder.tick(t)
	replicate(t, holder, peer)
	if holder.store.Routing().Device != "zz-holder" {
		t.Fatal(holder.store.Routing().Device)
	}
	peer.s.mu.Lock()
	peer.s.routingClaim = true
	peer.s.mu.Unlock()
	peer.tick(t)
	replicate(t, holder, peer)
	if got := peer.store.Routing().Device; got != "aa-peer" {
		t.Fatalf("explicit fen takeover routing did not claim Device: %+v", got)
	}
	if peer.s.routingClaim {
		t.Fatal("routingClaim stayed set after a successful claim")
	}
	for range 5 {
		now = now.Add(time.Second)
		holder.tick(t)
		peer.tick(t)
		replicate(t, holder, peer)
	}
	if got := holder.store.Routing().Device; got != "aa-peer" {
		t.Fatalf("former holder reclaimed after explicit takeover: %q", got)
	}
}
