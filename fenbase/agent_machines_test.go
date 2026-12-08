package fenbase

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/fenbase/sshmachine"

	"github.com/google/uuid"
)

func TestAgentAcquiresMachineAndRunsSSH(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.AddUser("alice", "test-password-alice", false)
	alice, _ := userByName(store.Snapshot(), "alice")
	workspace, _ := store.CreateWorkspace(alice, "foo")
	machine, err := sshmachine.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer machine.Close()
	server := NewServer(store, Config{SSHHosts: []SSHHost{{Name: "box", Address: machine.Address, User: machine.User, HostKey: machine.HostKey, IdentityFile: machine.IdentityFile, Workspaces: []string{"foo"}}}})
	defer server.Close()
	session := Session{ID: uuid.NewString(), Workspace: workspace.ID, Harness: "codex", Owner: alice.ID, State: "running", Created: time.Now().UTC()}
	store.Update(func(next *State) error { next.Sessions[session.ID] = session; return nil })
	ctx := context.Background()
	if _, err := server.sshMachine(ctx, session, machineRequest{Machine: "box", Command: "true"}); err == nil || !strings.Contains(err.Error(), "machine_acquire") {
		t.Fatalf("ssh before acquiring: %v", err)
	}
	view, err := server.acquireMachine(ctx, session, machineRequest{Machine: "build"})
	if err != nil {
		t.Fatal(err)
	}
	if view.State != "ready" || view.Provider != "connected" || view.SSH == nil || view.SSH.User != "agent" || view.SSH.HostKey != machine.HostKey {
		t.Fatalf("acquire view: %+v %+v", view, view.SSH)
	}
	again, err := server.acquireMachine(ctx, session, machineRequest{Machine: "build"})
	if err != nil || again.Lease != view.Lease {
		t.Fatalf("acquire is not idempotent per name: %+v %v", again, err)
	}
	result, err := server.sshMachine(ctx, session, machineRequest{Machine: "build", Command: "printf hello > proof.txt; cat proof.txt; exit 3"})
	if err != nil || result.Exit != 3 || result.Output != "hello" {
		t.Fatalf("ssh result: %+v %v", result, err)
	}
	if data, err := os.ReadFile(filepath.Join(machine.Directory, "proof.txt")); err != nil || string(data) != "hello" {
		t.Fatalf("command did not run on the machine: %q %v", data, err)
	}
	if _, err := os.Stat(filepath.Join(store.WorkPath(workspace.ID), "proof.txt")); !os.IsNotExist(err) {
		t.Fatal("machine output was copied into the workspace")
	}
	other := Session{ID: uuid.NewString(), Workspace: workspace.ID, Harness: "codex", Owner: alice.ID}
	if _, err := server.sshMachine(ctx, other, machineRequest{Machine: "build", Command: "true"}); err == nil {
		t.Fatal("another session used this session's machine")
	}
	if _, err := server.renewMachine(ctx, session, machineRequest{Machine: "build", Seconds: 600}); err != nil {
		t.Fatal(err)
	}
	if list := server.listMachines(ctx, session); len(list) != 1 || list[0].Machine != "build" {
		t.Fatalf("list: %+v", list)
	}
	if _, err := server.releaseMachine(ctx, session, "build"); err != nil {
		t.Fatal(err)
	}
	if _, err := server.sshMachine(ctx, session, machineRequest{Machine: "build", Command: "true"}); err == nil {
		t.Fatal("ssh after release succeeded")
	}
	if _, err := server.acquireMachine(ctx, session, machineRequest{Machine: "cloud", Provider: "runta"}); err == nil {
		t.Fatal("cloud acquisition without a Runta budget succeeded")
	}
}

func TestMCPOffersMachinesNotRemoteExecution(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.AddUser("alice", "test-password-alice", false)
	alice, _ := userByName(store.Snapshot(), "alice")
	workspace, _ := store.CreateWorkspace(alice, "foo")
	server := NewServer(store, Config{})
	defer server.Close()
	session := Session{ID: uuid.NewString(), Workspace: workspace.ID, Harness: "claude", Owner: alice.ID, State: "running"}
	store.Update(func(next *State) error { next.Sessions[session.ID] = session; return nil })
	host := &Host{session: session, server: server, done: make(chan struct{})}
	host.key.PrincipalEpoch = alice.Epoch
	server.mu.Lock()
	server.hosts[session.ID] = host
	server.tokens["token-for-test"] = session.ID
	server.mu.Unlock()
	defer func() {
		server.mu.Lock()
		delete(server.hosts, session.ID)
		server.mu.Unlock()
	}()
	call := func(method string, params any) map[string]any {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		request := httptest.NewRequest("POST", "/mcp/", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer token-for-test")
		recorder := httptest.NewRecorder()
		server.serveMCP(recorder, request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d %s", method, recorder.Code, recorder.Body)
		}
		var response map[string]any
		json.Unmarshal(recorder.Body.Bytes(), &response)
		return response
	}
	initialize := call("initialize", map[string]any{})
	if !strings.Contains(string(payload(initialize)), "machine_acquire") {
		t.Fatal("MCP instructions do not explain machine acquisition")
	}
	tools := string(payload(call("tools/list", map[string]any{})))
	for _, name := range []string{"machine_acquire", "\"ssh\"", "machine_list", "machine_renew", "machine_release"} {
		if !strings.Contains(tools, name) {
			t.Fatalf("missing tool %s", name)
		}
	}
	for _, name := range []string{"remote_exec", "workspace_write"} {
		if strings.Contains(tools, name) {
			t.Fatalf("tool %s still offered", name)
		}
	}
}

func TestTerminalOnlyAcceptsSSHToAMachine(t *testing.T) {
	cases := []struct {
		command string
		args    []string
		machine string
		remote  string
		fails   bool
	}{
		{"ssh", []string{"build", "uname", "-a"}, "build", "uname -a", false},
		{"ssh build 'ls | wc -l'", nil, "build", "ls | wc -l", false},
		{"bash", []string{"-lc", "ssh build \"echo hi\""}, "build", "echo hi", false},
		{"/bin/sh", []string{"-c", "ls"}, "", "", true},
		{"ls", []string{"-la"}, "", "", true},
		{"ssh", []string{"-L", "80:x:80", "build"}, "", "", true},
		{"ssh", []string{"build"}, "", "", true},
		{"ssh build ls | grep x", nil, "", "", true},
	}
	for _, item := range cases {
		machine, remote, err := terminalSSH(item.command, item.args)
		if item.fails != (err != nil) || machine != item.machine || remote != item.remote {
			t.Errorf("%q %q: got %q %q %v", item.command, item.args, machine, remote, err)
		}
	}
}
