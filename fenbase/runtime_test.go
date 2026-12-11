package fenbase

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/agentservice"
	"os"
	"path/filepath"
	"testing"
)

type runtimeInput struct{ bytes.Buffer }

func (input *runtimeInput) Close() error { return nil }

func TestRuntimeReportsHarnessReadiness(t *testing.T) {
	server, alice, _, workspace := setupGroup5Fixture(t)
	created, err := server.dispatch(alice, Message{Type: "session.create", Workspace: workspace.ID, Data: payload(map[string]string{"harness": "codex"})})
	if err != nil {
		t.Fatal(err)
	}
	session := created.(Session)
	request := Message{Type: "session.runtime", Workspace: workspace.ID, Session: session.ID}
	result, err := server.dispatch(alice, request)
	if err != nil || result.(map[string]any)["loaded"] != false {
		t.Fatalf("unloaded runtime = %v, %v", result, err)
	}
	host := &Host{session: session, server: server}
	server.hosts[session.ID] = host
	for _, ready := range []bool{false, true} {
		host.ready = ready
		result, err = server.dispatch(alice, request)
		if err != nil || result.(map[string]any)["loaded"] != true || result.(map[string]any)["ready"] != ready {
			t.Fatalf("ready %v: runtime = %v, %v", ready, result, err)
		}
	}
}

func TestRuntimeScopeProvenanceAndTurnInterruption(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	alice := User{ID: "alice", Epoch: 1}
	bob := User{ID: "bob", Epoch: 1}
	if err := store.Update(func(state *State) error { state.Users[alice.ID] = alice; state.Users[bob.ID] = bob; return nil }); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.CreateWorkspace(alice, "shared")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(store, Config{})
	first, err := server.service(alice.ID, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := server.service(bob.ID, workspace.ID)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "pinned-agent")
	if err := os.WriteFile(binary, []byte("not executed"), 0700); err != nil {
		t.Fatal(err)
	}
	config := HarnessConfig{Command: []string{binary}, RemoteToolsOnly: true, Version: "fixture-v1"}
	session := Session{ID: "first", Owner: alice.ID, Workspace: workspace.ID, Harness: "codex", NativeID: "same-native-id"}
	profile := agentservice.Profile{Agent: "codex", Mode: "native"}
	one, err := runtimeProvenance(first, session, profile, config, alice.Epoch)
	if err != nil {
		t.Fatal(err)
	}
	two, err := runtimeProvenance(second, session, profile, config, bob.Epoch)
	if err != nil {
		t.Fatal(err)
	}
	if one.Key == two.Key || one.Key.Credential == two.Key.Credential {
		t.Fatal("native identity crossed user scope")
	}
	if err := store.Update(func(state *State) error { state.Sessions[session.ID] = session; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := server.recordRuntime(first, session, one); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSession(context.Background(), second.Scope, session.ID); err == nil {
		t.Fatal("session store ignored principal")
	}
	if err := store.UpdateSession(context.Background(), first.Scope, session.ID, func(item *Session) error { item.Origin.Source = "changed"; return nil }); err == nil {
		t.Fatal("origin was mutable")
	}
	input := &runtimeInput{}
	host := &Host{session: session, server: server, key: one.Key, protocol: "codex", ready: true, remote: session.NativeID, turn: "active-turn", input: input}
	if err := host.Interrupt(session.ID, "older-turn"); err == nil || input.Len() != 0 {
		t.Fatal("interrupted wrong turn")
	}
	if err := host.Interrupt(session.ID, "active-turn"); err != nil {
		t.Fatal(err)
	}
	var request map[string]any
	if err := json.Unmarshal(input.Bytes(), &request); err != nil || request["method"] != "turn/interrupt" {
		t.Fatal("interrupt used runtime unload", err)
	}
	input.Reset()
	if err := store.Update(func(state *State) error {
		owner := state.Users[alice.ID]
		owner.Epoch++
		state.Users[owner.ID] = owner
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := host.Send(session.ID, "queued before revocation"); err == nil || input.Len() != 0 {
		t.Fatal("queued work survived revocation")
	}
	if !host.Capabilities().Archive || !host.Capabilities().Delete || !host.Capabilities().Fork || host.Capabilities().Multiplex {
		t.Fatal("unexpected lifecycle capabilities")
	}
}
