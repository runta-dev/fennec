package cli

import (
	"context"
	"encoding/json"
	"fennec/internal/board"
	"net/http"
	"testing"
)

// A signed-out desktop must read and write durable projects without even
// having an account service or a cloud channel available.
func TestLocalBoardOfflinePersistence(t *testing.T) {
	home := t.TempDir()
	client := boardClient{s: &daemonServices{home: home}, local: true}
	raw, err := client.call(context.Background(), http.MethodPost, "/v1/projects", map[string]string{"name": "Offline work"})
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &project); err != nil || project.ID == "" {
		t.Fatalf("invalid project: %s, %v", raw, err)
	}
	_, err = client.call(context.Background(), http.MethodPost, "/v1/projects/"+project.ID+"/requests", map[string]string{"title": "Keep working offline", "author": "me"})
	if err != nil {
		t.Fatal(err)
	}
	restarted := boardClient{s: &daemonServices{home: home}, local: true}
	raw, err = restarted.call(context.Background(), http.MethodGet, "/v1/projects/"+project.ID+"/requests", nil)
	if err != nil {
		t.Fatal(err)
	}
	var requests []struct {
		Title string `json:"title"`
	}
	if err = json.Unmarshal(raw, &requests); err != nil || len(requests) != 1 || requests[0].Title != "Keep working offline" {
		t.Fatalf("lost offline request: %s, %v", raw, err)
	}
	if _, err = restarted.call(context.Background(), http.MethodGet, "/v1/../private", nil); err == nil {
		t.Fatal("accepted invalid path")
	}
}

func TestQueueBackupKeepsSavedCloudLocation(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home, Role: "local"}
	if err := store.SetRouting(board.Routing{Locations: map[string]string{"codex": "cloud"}, Device: "12345678"}); err != nil {
		t.Fatal(err)
	}
	s := &daemonServices{home: home, selected: map[string]bool{}}
	got := queueRouting(s, store)
	if got.Locations["codex"] != "cloud" || got.Device != "12345678" {
		t.Fatal("unprepared services changed execution location", got)
	}
}

func TestQueueRoutingPreservesPeerCloudWhenNewDeviceHasEmptySelection(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home, Role: "local"}
	existing := board.Routing{
		Locations: map[string]string{"cursor": "cloud", "claude": "local", "codex": "cloud"},
		Device:    "main-device",
	}
	if err := store.SetRouting(existing); err != nil {
		t.Fatal(err)
	}
	s := &daemonServices{
		home:     home,
		selected: map[string]bool{},
		config:   brokerConfiguration{RuntimeID: "new-runtime", Device: "new-device"},
	}
	got := queueRouting(s, store)
	if got.Device != "main-device" {
		t.Fatalf("new device stole routing Device: %+v", got)
	}
	if got.Locations["cursor"] != "cloud" || got.Locations["codex"] != "cloud" || got.Locations["claude"] != "local" {
		t.Fatalf("new device overwrote peer routing: %+v", got.Locations)
	}
}

func TestQueueRoutingPeerTakeoverPromotesWithoutResettingOthers(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home, Role: "local"}
	if err := store.SetRouting(board.Routing{
		Locations: map[string]string{"cursor": "local", "claude": "cloud", "codex": "cloud"},
		Device:    "main-device",
	}); err != nil {
		t.Fatal(err)
	}
	s := &daemonServices{
		home:     home,
		selected: map[string]bool{"cursor": true},
		config:   brokerConfiguration{RuntimeID: "new-runtime", Device: "new-device"},
	}
	got := queueRouting(s, store)
	if got.Device != "main-device" {
		t.Fatalf("peer takeover stole Device: %+v", got)
	}
	if got.Locations["cursor"] != "cloud" {
		t.Fatalf("explicit takeover did not set cursor to cloud: %+v", got.Locations)
	}
	if got.Locations["claude"] != "cloud" || got.Locations["codex"] != "cloud" {
		t.Fatalf("peer takeover reset other agents: %+v", got.Locations)
	}
}

func TestQueueRoutingOwnerPreservesCloudWithoutTakeover(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home, Role: "local"}
	if err := store.SetRouting(board.Routing{
		Locations: map[string]string{"cursor": "cloud", "claude": "local", "agy": "local"},
		Device:    "main-device",
	}); err != nil {
		t.Fatal(err)
	}
	s := &daemonServices{
		home:     home,
		selected: map[string]bool{"cursor": true},
		config:   brokerConfiguration{RuntimeID: "main-runtime", Device: "main-device"},
	}
	got := queueRouting(s, store)
	if got.Device != "main-device" || got.Locations["cursor"] != "cloud" || got.Locations["claude"] != "cloud" || got.Locations["agy"] != "cloud" {
		t.Fatalf("owner rewrite failed: %+v", got)
	}
}

func TestQueueRoutingEmptyBoardDefaultsToCloud(t *testing.T) {
	home := t.TempDir()
	store := board.Store{Home: home, Role: "local"}
	s := &daemonServices{
		home:     home,
		selected: map[string]bool{},
		config:   brokerConfiguration{RuntimeID: "first-runtime", Device: "first-device"},
	}
	got := queueRouting(s, store)
	if got.Device != "first-device" {
		t.Fatalf("first device did not claim Device: %+v", got)
	}
	if got.Locations["cursor"] != "cloud" || got.Locations["claude"] != "cloud" || got.Locations["agy"] != "cloud" {
		t.Fatalf("empty board did not set initial cloud routing: %+v", got.Locations)
	}
}

func TestQueueMayClaimPrimary(t *testing.T) {
	home := t.TempDir()
	empty := board.Store{Home: home, Role: "local"}
	if !queueMayClaimPrimary(empty, "first-device") {
		t.Fatal("first device on empty board should claim primary")
	}
	owned := board.Store{Home: t.TempDir(), Role: "local"}
	if err := owned.SetRouting(board.Routing{Locations: map[string]string{"cursor": "cloud"}, Device: "main-device"}); err != nil {
		t.Fatal(err)
	}
	if queueMayClaimPrimary(owned, "new-device") {
		t.Fatal("peer device claimed primary on an owned board")
	}
	if !queueMayClaimPrimary(owned, "main-device") {
		t.Fatal("routing owner should still claim primary")
	}
	legacy := board.Store{Home: t.TempDir(), Role: "local"}
	if err := legacy.SetRouting(board.Routing{Locations: map[string]string{"cursor": "cloud"}}); err != nil {
		t.Fatal(err)
	}
	if queueMayClaimPrimary(legacy, "new-device") {
		t.Fatal("new device claimed primary when routing already existed without Device")
	}
}

func TestLocalRoutineListIncludesRetiredQuery(t *testing.T) {
	home := t.TempDir()
	client := boardClient{s: &daemonServices{home: home}, local: true}
	raw, err := client.call(context.Background(), http.MethodPost, "/v1/projects", map[string]string{"name": "Routines"})
	if err != nil {
		t.Fatal(err)
	}
	var project struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &project); err != nil {
		t.Fatal(err)
	}
	raw, err = client.call(context.Background(), http.MethodGet, "/v1/projects/"+project.ID+"/ingestions?include_retired=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	var list board.IngestionList
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatal(err)
	}
	if !boardPath.MatchString("/v1/projects/example/ingestions/patrol?before=123") {
		t.Fatal("history pagination rejected")
	}
	for _, path := range []string{"/v1/projects/example/ingestions?include_retired=1;echo", "/v1/projects/example/ingestions?include_retired=1&other=x", "/v1/projects/example/ingestions?before=-1"} {
		if boardPath.MatchString(path) {
			t.Fatalf("accepted unsupported query %s", path)
		}
	}
}

func TestLocalBoardSendsKnowledgeToTheCloud(t *testing.T) {
	for _, path := range []string{"/v1/projects/example/requests/index", "/v1/projects/example/requests/index/20/abcdef", "/v1/projects/example/requests/changes/123"} {
		if !boardPath.MatchString(path) || (boardClient{local: true}).forCall("GET", path).local {
			t.Fatalf("request index must reach the cloud: %s", path)
		}
	}
	local := boardClient{local: true}
	for path, wantLocal := range map[string]bool{
		"/v1/projects/this/knowledge":                    false,
		"/v1/projects/this/knowledge/x":                  false,
		"/v1/projects/this/agenda":                       false, // FEN-482
		"/v1/projects/this/agenda/archive":               false,
		"/v1/projects/this/ingestions":                   false,
		"/v1/projects/this/ingestions?include_retired=1": false,
		"/v1/projects/this/ingestions/patrol?before=123": false,
		"/v1/projects/this/agendas":                      true,
		"/v1/projects/this":                              true,
		"/v1/projects/this/requests":                     true,
		"/v1/projects/knowledge":                         true,
		"/v1/agents":                                     false,
		"/v1/agents/x":                                   true,
		"/v1/usage":                                      false,
		"/v1/usage/wait/0123abcd":                        false,
		"/v1/model_order":                                false, // FEN-650
	} {
		if got := local.forCall("GET", path).local; got != wantLocal {
			t.Errorf("%s: local = %v, want %v", path, got, wantLocal)
		}
	}
	if (boardClient{}).forCall("GET", "/v1/projects/this").local {
		t.Error("a cloud client became local")
	}
}

// FEN-332: writes that start an agent go to the cloud, where runs are given
// out and started in the same write; reads of them stay local.
func TestLocalBoardSendsStartingWritesToTheCloud(t *testing.T) {
	local := boardClient{local: true}
	for _, c := range []struct {
		method, path string
		wantLocal    bool
	}{
		{"POST", "/v1/projects/this/requests", false},
		{"POST", "/v1/projects/this/requests/12/continue", false},
		{"POST", "/v1/projects/this/requests/12/retry", false},
		{"GET", "/v1/projects/this/requests", true},
		{"PATCH", "/v1/projects/this/requests/12", true},
		{"POST", "/v1/projects/this/requests/12/links", true},
		{"", "/v1/projects/this/requests", true},
	} {
		if got := local.forCall(c.method, c.path).local; got != c.wantLocal {
			t.Errorf("%s %s: local = %v, want %v", c.method, c.path, got, c.wantLocal)
		}
	}
}

// FEN-587: before a new Mac completes its first full sync for a cloud-backed
// board scope, desktop reads and writes route directly to the cloud; once
// initial sync finishes, they seamlessly switch back to the local replica.
func TestLocalBoardRoutesToCloudUntilInitialSyncDone(t *testing.T) {
	home := t.TempDir()
	s := &daemonServices{
		home:   home,
		user:   "u1",
		config: brokerConfiguration{RuntimeID: "rt1"},
	}
	scope := s.localBoard().Namespace
	if scope == "local" {
		t.Fatalf("expected cloud board scope, got %q", scope)
	}
	store := board.Store{Home: home, Role: "local", Namespace: scope}
	client := boardClient{s: s, local: true, scope: scope}

	for _, c := range []struct {
		method, path string
	}{
		{"GET", "/v1/projects"},
		{"POST", "/v1/projects"},
		{"GET", "/v1/projects/p/requests"},
		{"GET", "/v1/projects/p/requests/1"},
		{"PATCH", "/v1/projects/p/requests/1"},
		{"POST", "/v1/projects/p/requests/1/actions"},
	} {
		if got := client.forCall(c.method, c.path).local; got {
			t.Errorf("before initial sync %s %s: expected cloud route, got local", c.method, c.path)
		}
	}
	// Local agent calls (empty callMethod) stay local even before initial sync.
	if !client.forCall("", "/v1/projects/p/requests").local {
		t.Error("agent call must stay local")
	}

	if err := store.MarkInitialSyncDone(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method, path string
		wantLocal    bool
	}{
		{"GET", "/v1/projects", true},
		{"POST", "/v1/projects", true},
		{"GET", "/v1/projects/p/requests", true},
		{"GET", "/v1/projects/p/requests/1", true},
		{"PATCH", "/v1/projects/p/requests/1", true},
		{"POST", "/v1/projects/p/requests/1/actions", false},
		{"GET", "/v1/projects/p/requests/index", false},
	} {
		if got := client.forCall(c.method, c.path).local; got != c.wantLocal {
			t.Errorf("after initial sync %s %s: local = %v, want %v", c.method, c.path, got, c.wantLocal)
		}
	}
}
