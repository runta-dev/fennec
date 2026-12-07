package fenbase

import (
	"fennec/internal/agentservice"
	"path/filepath"
	"testing"
)

func TestProviderServicesRemainBehindGrantsAndUserIdentity(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	alice := User{ID: "alice-id", Name: "alice", Epoch: 1}
	bob := User{ID: "bob-id", Name: "bob", Epoch: 1}
	if err := store.Update(func(state *State) error { state.Users[alice.ID] = alice; state.Users[bob.ID] = bob; return nil }); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.CreateWorkspace(alice, "shared")
	if err != nil {
		t.Fatal(err)
	}
	server := NewServer(store, Config{})
	owner := &peer{user: alice, epoch: alice.Epoch, workspace: workspace.ID}
	guest := &peer{user: bob, epoch: bob.Epoch, workspace: workspace.ID}
	message := Message{Type: "provider.configure", Data: payload(map[string]any{"profile": agentservice.Profile{Agent: "claude", Mode: "disabled"}})}
	if _, err := server.dispatch(owner, message); err != nil {
		t.Fatal(err)
	}
	query := Message{Type: "provider.profile", Data: payload(map[string]string{"agent": "claude"})}
	if _, err := server.dispatch(guest, query); err == nil {
		t.Fatal("provider service bypassed GRANT")
	}
	if err := store.Update(func(state *State) error {
		item := state.Workspaces[workspace.ID]
		item.Grants[bob.ID] = true
		state.Workspaces[item.ID] = item
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	result, err := server.dispatch(guest, query)
	if err != nil {
		t.Fatal(err)
	}
	if result.(agentservice.Profile).Mode != "native" {
		t.Fatal("grant exposed owner's profile")
	}
	if err := store.Update(func(state *State) error {
		state.Sessions["session-id"] = Session{ID: "session-id", Workspace: workspace.ID, Owner: alice.ID, Harness: "claude"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.dispatch(guest, Message{Type: "session.start", Session: "session-id"}); err == nil || err.Error() != "session owner required to use its provider account" {
		t.Fatal("guest used owner's account", err)
	}
	if err := store.Update(func(state *State) error {
		item := state.Users[alice.ID]
		item.Epoch++
		state.Users[item.ID] = item
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := server.dispatch(owner, query); err == nil {
		t.Fatal("revoked principal retained service access")
	}
}
