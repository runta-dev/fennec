package cli

import (
	"fennec/internal/board"
	"testing"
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
	c.s.mu.Lock()
	device := c.s.config.Device
	c.s.mu.Unlock()
	if !canPublishQueueRouting(c.s.home, c.store, device) {
		return
	}
	if err := c.store.SetRouting(queueRouting(c.s, c.store)); err != nil {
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

func TestQueueRoutingNoRewriteWhenUnchanged(t *testing.T) {
	c := newRoutingClient(t, "device-a", "claude")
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

func TestQueueRoutingStableUnderCompetingClients(t *testing.T) {
	a := newRoutingClient(t, "ab86e76b", "claude")
	b := newRoutingClient(t, "9838de70", "codex")
	c := newRoutingClient(t, "97c72208")
	clients := []*routingClient{a, b, c}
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

func TestQueueRoutingEmptyDeviceNeverClaims(t *testing.T) {
	c := newRoutingClient(t, "", "claude")
	for range 3 {
		c.tick(t)
	}
	if got := c.store.Routing(); got.Device != "" || len(got.Locations) != 0 || routingEvents(t, c.store) != 0 {
		t.Fatalf("a client without a device published routing: %+v", got)
	}
	if queueOwnsRouting(board.Routing{}, "") {
		t.Fatal("empty device owns an empty board")
	}
}
