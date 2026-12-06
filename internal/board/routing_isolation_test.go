package board

import (
	"encoding/json"
	"testing"
	"time"
)

// FEN-697: Once a cloud board has a routing owner Device, non-primary and test
// devices cannot overwrite routing.json or steal ownership through replication,
// even when running older clients that publish all-local routes.
func TestCloudSyncRejectsNonOwnerRoutingOverwrite(t *testing.T) {
	cloud := Store{Home: t.TempDir(), Role: "cloud"}
	ownerMac := Store{Home: t.TempDir(), Role: "local"}
	testVM := Store{Home: t.TempDir(), Role: "local"}

	// Owner Mac establishes cloud routing on the board.
	if err := ownerMac.SetRouting(Routing{
		Device: "macbook-primary",
		Locations: map[string]string{
			"agy":    "cloud",
			"claude": "cloud",
			"codex":  "cloud",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := ownerMac.SetPrimary(true); err != nil {
		t.Fatal(err)
	}

	out, err := ownerMac.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.Sync(out); err != nil {
		t.Fatal(err)
	}
	if got := cloud.Routing(); got.Device != "macbook-primary" || got.Locations["agy"] != "cloud" || got.Locations["claude"] != "cloud" {
		t.Fatalf("initial owner routing not established: %+v", got)
	}

	// Test VM (non-primary device) tries to steal routing and flip CLIs to local.
	if err := testVM.SetRouting(Routing{
		Device: "grok-bot-vm-test",
		Locations: map[string]string{
			"agy":    "local",
			"claude": "local",
			"codex":  "local",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := testVM.SetPrimary(false); err != nil {
		t.Fatal(err)
	}

	testOut, err := testVM.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := cloud.Sync(testOut)
	if err != nil {
		t.Fatalf("cloud sync failed on rejected routing event: %v", err)
	}

	got := cloud.Routing()
	if got.Device != "macbook-primary" {
		t.Fatalf("test VM stole routing Device: got %q, want %q", got.Device, "macbook-primary")
	}
	for _, agent := range []string{"agy", "claude", "codex"} {
		if got.Locations[agent] != "cloud" {
			t.Fatalf("test VM overwrote %s route: got %q, want cloud", agent, got.Locations[agent])
		}
	}
	if !cloud.LocalControl().Primary {
		t.Fatalf("test VM overwrote primary local-control state")
	}

	// Cursor for testVM's origin must advance so sync does not resend in a loop.
	var testOrigin string
	for _, ev := range testOut.Events {
		if ev.Object == "routing.json" {
			testOrigin = ev.Origin
			break
		}
	}
	if testOrigin == "" || reply.Seen[testOrigin] == 0 {
		t.Fatalf("expected cloud Seen cursor to advance for test origin %q: %+v", testOrigin, reply.Seen)
	}

	// A legacy locations-only mutation (omitting "device") from the same test
	// origin or from a brand-new unknown peer origin must also be dropped.
	legacyLocal, _ := json.Marshal(map[string]string{"agy": "local", "claude": "local", "codex": "local"})
	clearDevice, _ := json.Marshal("")
	unknownOrigin := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := cloud.Sync(Exchange{
		Events: []Mutation{
			{
				Version: Version{Clock: reply.Seen[testOrigin] + 10, Origin: testOrigin},
				Object:  "routing.json",
				Fields:  map[string]json.RawMessage{"locations": legacyLocal},
			},
			{
				Version: Version{Clock: 99999, Origin: unknownOrigin},
				Object:  "routing.json",
				Fields:  map[string]json.RawMessage{"locations": legacyLocal},
			},
			{
				Version: Version{Clock: 100000, Origin: unknownOrigin},
				Object:  "routing.json",
				Fields:  map[string]json.RawMessage{"device": clearDevice, "locations": legacyLocal},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	got = cloud.Routing()
	if got.Device != "macbook-primary" || got.Locations["agy"] != "cloud" || got.Locations["claude"] != "cloud" || got.Locations["codex"] != "cloud" {
		t.Fatalf("legacy/unknown peer mutations altered owner routing: %+v", got)
	}

	// The real routing owner can still update its own routing.
	if err := ownerMac.SetRouting(Routing{
		Device: "macbook-primary",
		Locations: map[string]string{
			"agy":    "cloud",
			"claude": "cloud",
			"codex":  "local",
		},
	}); err != nil {
		t.Fatal(err)
	}
	ownerUpdate, err := ownerMac.Sync(Exchange{Seen: reply.Seen})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloud.Sync(ownerUpdate); err != nil {
		t.Fatal(err)
	}
	got = cloud.Routing()
	if got.Device != "macbook-primary" || got.Locations["codex"] != "local" || got.Locations["agy"] != "cloud" {
		t.Fatalf("owner routing update was not applied: %+v", got)
	}
}

func TestCloudSyncRejectsStaleLeaseAndAllowsExplicitTakeover(t *testing.T) {
	cloud := Store{Home: t.TempDir(), Role: "cloud"}
	owner := Store{Home: t.TempDir(), Role: "local"}
	peer := Store{Home: t.TempDir(), Role: "local"}
	fresh := time.Now().UTC().Format(time.RFC3339)

	if err := owner.SetRouting(Routing{
		Device:    "mac-owner",
		LeaseAt:   fresh,
		Locations: map[string]string{"claude": "cloud"},
	}); err != nil {
		t.Fatal(err)
	}
	out, err := owner.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cloud.Sync(out); err != nil {
		t.Fatal(err)
	}

	// Fresh lease: peer steal is rejected.
	if err := peer.SetRouting(Routing{
		Device:    "mac-peer",
		LeaseAt:   fresh,
		Locations: map[string]string{"claude": "cloud"},
	}); err != nil {
		t.Fatal(err)
	}
	peerOut, err := peer.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cloud.Sync(peerOut); err != nil {
		t.Fatal(err)
	}
	if cloud.Routing().Device != "mac-owner" {
		t.Fatalf("fresh lease allowed peer steal: %+v", cloud.Routing())
	}

	// Explicit takeover flag is accepted while the lease is fresh.
	peer2 := Store{Home: t.TempDir(), Role: "local"}
	if err := peer2.SetRouting(Routing{
		Device:    "mac-forced",
		LeaseAt:   time.Now().UTC().Format(time.RFC3339),
		Takeover:  true,
		Locations: map[string]string{"claude": "cloud"},
	}); err != nil {
		t.Fatal(err)
	}
	forced, err := peer2.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cloud.Sync(forced); err != nil {
		t.Fatal(err)
	}
	if cloud.Routing().Device != "mac-forced" {
		t.Fatalf("explicit takeover not accepted: %+v", cloud.Routing())
	}

	// FEN-1105: Stale lease (e.g. primary Mac asleep > 2m) must NOT allow
	// automatic takeover by either a modern peer or a legacy client sending
	// lease_at: null (like fen v0.5.33 on grok-bot-vm-401711937).
	staleAt := time.Now().UTC().Add(-RoutingLeaseStale - time.Minute).Format(time.RFC3339)
	holder := Store{Home: t.TempDir(), Role: "local"}
	if err := holder.SetRouting(Routing{
		Device:    "mac-forced",
		LeaseAt:   staleAt,
		Locations: map[string]string{"claude": "cloud"},
	}); err != nil {
		t.Fatal(err)
	}
	holdOut, err := holder.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cloud.Sync(holdOut); err != nil {
		t.Fatal(err)
	}
	if !RoutingLeaseExpired(cloud.Routing(), time.Now().UTC()) {
		t.Fatalf("cloud lease not stale after owner refresh: %+v", cloud.Routing())
	}

	peer3 := Store{Home: t.TempDir(), Role: "local"}
	if err := peer3.SetRouting(Routing{
		Device:    "mac-stale",
		LeaseAt:   time.Now().UTC().Format(time.RFC3339),
		Locations: map[string]string{"claude": "cloud"},
	}); err != nil {
		t.Fatal(err)
	}
	staleOut, err := peer3.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cloud.Sync(staleOut); err != nil {
		t.Fatal(err)
	}
	if got := cloud.Routing(); got.Device != "mac-forced" || got.LeaseAt != staleAt {
		t.Fatalf("stale lease allowed modern peer steal: %+v", got)
	}

	// Legacy VM client (no lease_at support, emits {"device": "...", "lease_at": null}).
	legacyOrigin := "d5e3bdb1b05117429d6c5c2a6bf06399"
	legacyDevice, _ := json.Marshal("grok-bot-vm-legacy")
	legacyReply, err := cloud.Sync(Exchange{
		Events: []Mutation{{
			Version: Version{Clock: 37108, Origin: legacyOrigin},
			Object:  "routing.json",
			Fields: map[string]json.RawMessage{
				"device":   legacyDevice,
				"lease_at": json.RawMessage(`null`),
			},
		}},
	})
	if err != nil {
		t.Fatalf("cloud sync failed on legacy stale-lease takeover: %v", err)
	}
	if got := cloud.Routing(); got.Device != "mac-forced" || got.LeaseAt != staleAt {
		t.Fatalf("stale lease allowed legacy VM steal: %+v", got)
	}
	if legacyReply.Seen[legacyOrigin] != 37108 {
		t.Fatalf("expected cloud Seen cursor to advance for rejected legacy VM: %+v", legacyReply.Seen)
	}
}

func TestCloudRoutingDeviceTransferOutranksOwner(t *testing.T) {
	cloud := Store{Home: t.TempDir(), Role: "cloud"}
	owner := Store{Home: t.TempDir(), Role: "local"}
	if err := owner.SetRouting(Routing{Device: "owner", LeaseAt: time.Now().UTC().Format(time.RFC3339), Locations: map[string]string{"claude": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	out, err := owner.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cloud.Sync(out); err != nil {
		t.Fatal(err)
	}
	peer := Store{Home: t.TempDir(), Role: "local"}
	if err := peer.SetRouting(Routing{Device: "peer", LeaseAt: time.Now().UTC().Format(time.RFC3339), Takeover: true, Locations: map[string]string{"claude": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	peerOut, err := peer.Sync(Exchange{})
	if err != nil {
		t.Fatal(err)
	}
	var deviceClocks []Version
	for _, ev := range peerOut.Events {
		if ev.Object == "routing.json" {
			t.Logf("peer event clock=%d origin=%s fields=%v", ev.Clock, ev.Origin[:8], keysOf(ev.Fields))
		}
	}
	reply, err := cloud.Sync(peerOut)
	if err != nil {
		t.Fatal(err)
	}
	_ = reply
	_ = deviceClocks
	if got := cloud.Routing(); got.Device != "peer" {
		t.Fatalf("device transfer lost to CRDT: %+v", got)
	}
}

func keysOf(fields map[string]json.RawMessage) []string {
	out := make([]string, 0, len(fields))
	for k := range fields {
		out = append(out, k)
	}
	return out
}
