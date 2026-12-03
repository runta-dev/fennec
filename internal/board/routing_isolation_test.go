package board

import (
	"encoding/json"
	"testing"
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
