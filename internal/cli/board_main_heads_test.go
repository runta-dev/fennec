package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"fennec/internal/board"
)

func TestBoardMainHeadsQueryReachesBoard(t *testing.T) {
	services := &daemonServices{home: t.TempDir()}
	store := services.localBoard()
	project, err := store.CreateProject(board.Project{Name: "Notification timing"})
	if err != nil {
		t.Fatal(err)
	}
	client := boardClient{s: services, local: true}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	read := func(stamp string) board.MainHeads {
		t.Helper()
		path := "/v1/main/heads?since=" + stamp + "&wait_ms=20000"
		if client.forCall(http.MethodGet, path).local {
			t.Fatal("notification heads must route to the cloud")
		}
		raw, err := client.call(ctx, http.MethodGet, path, nil)
		if err != nil {
			t.Fatalf("notification heads rejected: %v", err)
		}
		var heads board.MainHeads
		if err := json.Unmarshal(raw, &heads); err != nil {
			t.Fatal(err)
		}
		if len(heads.Stamp) != 24 {
			t.Fatalf("invalid heads stamp: %q", heads.Stamp)
		}
		return heads
	}
	initial := read("")
	message, err := store.PostForm(project.ID, "Choose an option", board.MessageForm{
		Kind:   "form",
		Fields: []board.FormField{{ID: "choice", Label: "Choice", Kind: "single", Options: []board.FormOption{{ID: "ok", Label: "OK"}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := read(initial.Stamp)
	if updated.Stamp == initial.Stamp || updated.Heads[project.ID].Notify != message.ID {
		t.Fatalf("notification was not returned: %+v", updated)
	}
}

func TestBoardMainHeadsQueryRejectsUnsupportedParameters(t *testing.T) {
	stamp := strings.Repeat("a", 24)
	for _, path := range []string{
		"/v1/projects?since=" + stamp + "&wait_ms=20000",
		"/v1/main/heads?since=bad&wait_ms=20000",
		"/v1/main/heads?since=" + strings.Repeat("a", 25) + "&wait_ms=20000",
		"/v1/main/heads?since=" + stamp + "&wait_ms=-1",
		"/v1/main/heads?since=" + stamp + "&wait_ms=100000",
		"/v1/main/heads?since=" + stamp + "&wait_ms=20000&other=x",
		"/v1/main/heads?since=" + stamp + "&wait_ms=20000;echo",
		"/v1/main/heads?since=" + stamp + "&wait_ms=20000\n",
	} {
		if boardPath.MatchString(path) {
			t.Errorf("accepted unsupported notification query: %q", path)
		}
	}
}
