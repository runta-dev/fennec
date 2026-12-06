package cli

import (
	"fmt"
	"math/rand"
	"testing"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

// Until a cloud-backed Mac finishes its first full sync, every desktop call
// goes to the cloud board; afterwards it routes exactly as a client that
// never waited for initial sync would.
func TestPropertyDesktopRoutesToCloudUntilInitialSync(t *testing.T) {
	home := t.TempDir()
	s := &daemonServices{home: home, user: "u1", config: brokerConfiguration{RuntimeID: "rt1"}}
	scope := s.localBoard().Namespace
	client := boardClient{s: s, local: true, scope: scope}
	call := func(r *rand.Rand) (string, string) {
		project, n := proptest.Word(r, 8), 1+r.Intn(500)
		path := proptest.Pick(r,
			"/v1/projects",
			"/v1/projects/"+project,
			"/v1/projects/"+project+"/requests",
			fmt.Sprintf("/v1/projects/%s/requests/%d", project, n),
			fmt.Sprintf("/v1/projects/%s/requests/%d/actions", project, n),
			fmt.Sprintf("/v1/projects/%s/requests/%d/start", project, n),
			"/v1/projects/"+project+"/requests/index",
			"/v1/projects/"+project+"/main",
			"/v1/projects/"+project+"/knowledge",
			"/v1/agents",
			"/v1/attachments/"+proptest.Word(r, 16)+"/0",
		)
		if r.Intn(3) == 0 {
			path += "?limit=" + fmt.Sprint(r.Intn(100))
		}
		return proptest.Pick(r, "GET", "POST", "PATCH", "DELETE"), path
	}
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		method, path := call(r)
		if client.forCall(method, path).local {
			t.Fatalf("before initial sync %s %s stayed local", method, path)
		}
	})
	store := board.Store{Home: home, Role: "local", Namespace: scope}
	if err := store.MarkInitialSyncDone(); err != nil {
		t.Fatal(err)
	}
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		method, path := call(r)
		if got, want := client.forCall(method, path).local, (boardClient{local: true}).forCall(method, path).local; got != want {
			t.Fatalf("after initial sync %s %s: local=%t, plain routing says %t", method, path, got, want)
		}
	})
}
