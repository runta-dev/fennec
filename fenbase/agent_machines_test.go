package fenbase

import (
	"bytes"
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

type machineFixture struct {
	store     *Store
	server    *Server
	session   Session
	workspace Workspace
	machine   *sshmachine.Machine
	home      string
}

func newMachineFixture(t *testing.T) machineFixture {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	store.AddUser("alice", "test-password-alice", false)
	alice, _ := userByName(store.Snapshot(), "alice")
	workspace, _ := store.CreateWorkspace(alice, "foo")
	machine, err := sshmachine.Start(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { machine.Close() })
	server := NewServer(store, Config{SSHHosts: []SSHHost{{Name: "box", Address: machine.Address, User: machine.User, HostKey: machine.HostKey, IdentityFile: machine.IdentityFile, Workspaces: []string{"foo"}}}})
	t.Cleanup(func() { server.Close() })
	session := Session{ID: uuid.NewString(), Workspace: workspace.ID, Harness: "claude", Owner: alice.ID, State: "running", Created: time.Now().UTC()}
	store.Update(func(next *State) error { next.Sessions[session.ID] = session; return nil })
	host := &Host{session: session, server: server, done: make(chan struct{})}
	host.key.PrincipalEpoch = alice.Epoch
	server.mu.Lock()
	server.hosts[session.ID] = host
	server.tokens["token-for-test"] = session.ID
	server.mu.Unlock()
	t.Cleanup(func() {
		server.mu.Lock()
		delete(server.hosts, session.ID)
		server.mu.Unlock()
	})
	home := filepath.Join(store.SessionPath(workspace.ID, session.ID), "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	return machineFixture{store, server, session, workspace, machine, home}
}

func TestSessionSSHConfigListsConnectedMachines(t *testing.T) {
	fixture := newMachineFixture(t)
	if err := fixture.server.writeSSHConfig(t.Context(), fixture.session); err != nil {
		t.Fatal(err)
	}
	config, _ := os.ReadFile(filepath.Join(fixture.home, ".ssh", "config"))
	for _, want := range []string{"Host box\n", "User agent\n", "ProxyCommand /usr/bin/fenbase machine connect box\n", "IdentityAgent " + sandboxAgentSock} {
		if !strings.Contains(string(config), want) {
			t.Fatalf("ssh config lacks %q:\n%s", want, config)
		}
	}
	known, _ := os.ReadFile(filepath.Join(fixture.home, ".ssh", "known_hosts"))
	if !strings.HasPrefix(string(known), "box "+fixture.machine.HostKey) {
		t.Fatalf("known_hosts: %q", known)
	}
	if strings.Contains(string(config), "IdentityFile") {
		t.Fatal("private keys must stay behind the session agent")
	}
}

func TestMachineEndpointRejectsUnknownAndForeignTokens(t *testing.T) {
	fixture := newMachineFixture(t)
	listener := httptest.NewServer(fixture.server.Handler())
	defer listener.Close()
	get := func(path, token string) int {
		request, _ := http.NewRequest("GET", listener.URL+path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Connection", "Upgrade")
		request.Header.Set("Upgrade", "fenbase-ssh")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if code := get("/mcp/machines/box/connect", "wrong"); code != http.StatusUnauthorized {
		t.Fatalf("foreign token: %d", code)
	}
	if code := get("/mcp/machines/elsewhere/connect", "token-for-test"); code != http.StatusNotFound {
		t.Fatalf("unknown machine: %d", code)
	}
	body, _ := json.Marshal(map[string]any{"action": "ls"})
	request, _ := http.NewRequest("POST", listener.URL+"/mcp/machines", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer token-for-test")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var machines []map[string]any
	json.NewDecoder(response.Body).Decode(&machines)
	if len(machines) != 1 || machines[0]["machine"] != "box" || machines[0]["state"] != "ready" {
		t.Fatalf("machine list: %v", machines)
	}
	body, _ = json.Marshal(map[string]any{"action": "new", "machine": "box"})
	request, _ = http.NewRequest("POST", listener.URL+"/mcp/machines", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer token-for-test")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("a cloud computer may not shadow a connected machine: %d", response.StatusCode)
	}
}

func TestMCPOffersNoMachineOrProxyFileTools(t *testing.T) {
	fixture := newMachineFixture(t)
	call := func(method string) string {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{}})
		request := httptest.NewRequest("POST", "/mcp/", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer token-for-test")
		recorder := httptest.NewRecorder()
		fixture.server.serveMCP(recorder, request)
		return recorder.Body.String()
	}
	if !strings.Contains(call("initialize"), "fenbase machine new") {
		t.Fatal("MCP instructions do not explain ssh")
	}
	tools := call("tools/list")
	for _, name := range []string{"machine_acquire", `"ssh"`, "machine_list", "machine_renew", "machine_release", "remote_exec", "workspace_read", "workspace_write"} {
		if strings.Contains(tools, name) {
			t.Fatalf("tool %s still offered", name)
		}
	}
}

// TestSandboxShellSubsetAndSSH runs a real bash in the central sandbox: file
// tools and ssh work, other commands are absent with guidance, programs
// written into the workspace cannot run, and ssh reaches only the session's
// machines through Fenbase.
func TestSandboxShellSubsetAndSSH(t *testing.T) {
	if os.Getenv("FENBASE_SANDBOX_TEST") != "1" {
		t.Skip("requires an admitted Linux sandbox experiment")
	}
	fixture := newMachineFixture(t)
	listener := httptest.NewServer(fixture.server.Handler())
	defer listener.Close()
	if err := fixture.server.writeSSHConfig(t.Context(), fixture.session); err != nil {
		t.Fatal(err)
	}
	socket, stop, err := fixture.server.startSessionAgent(fixture.session)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	work := fixture.store.WorkPath(fixture.workspace.ID)
	script := `set -u
printf native > note.txt && grep -c native note.txt
ls /usr/bin | tr '\n' ' '; echo
python3 -c 1; echo "python=$?"
cp /usr/bin/ls ./myls && ./myls >/dev/null 2>&1; echo "workspace-exec=$?"
fenbase machine ls
ssh box 'printf remote > proof.txt; echo remote-ok; uname -s'; echo "ssh=$?"
ssh -o ConnectTimeout=5 nowhere true 2>&1; echo "nowhere=$?"
`
	profile := sandboxProfile{Command: []string{"/bin/bash", "-c", script}, Directory: work, Writable: []string{fixture.home, work}, Environment: []string{"HOME=" + fixture.home, "FENBASE_SESSION_TOKEN=token-for-test", "FENBASE_URL=" + listener.URL + "/mcp/"}, NetworkAllow: []string{strings.TrimPrefix(listener.URL, "http://")}}
	centralShell(&profile, fixture.home, socket)
	command, cleanup, err := sandboxCommand(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	data, err := command.CombinedOutput()
	output := string(data)
	t.Log(output)
	if err != nil {
		t.Fatalf("shell failed: %v", err)
	}
	for _, want := range []string{"\n1\n", "fenbase: python3: not available on this central machine", "ssh <machine> '<command>'", "python=127", "box", "remote-ok\nLinux\nssh=0", "nowhere=255"} {
		if !strings.Contains("\n"+output, want) {
			t.Fatalf("output lacks %q", want)
		}
	}
	if strings.Contains(output, "workspace-exec=0") {
		t.Fatal("a program copied into the workspace ran")
	}
	for _, absent := range []string{" python3 ", " gcc ", " node ", " go ", " make ", " git "} {
		if strings.Contains(strings.Split(output, "\n")[2]+" ", absent) {
			t.Fatalf("%s is in the sandbox", absent)
		}
	}
	if data, err := os.ReadFile(filepath.Join(fixture.machine.Directory, "proof.txt")); err != nil || string(data) != "remote" {
		t.Fatalf("ssh command did not run on the machine: %q %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(work, "note.txt")); err != nil || string(data) != "native" {
		t.Fatalf("workspace write: %q %v", data, err)
	}
}
