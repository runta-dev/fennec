package fenbase

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/fenbase/sshmachine"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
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
python3 --version; echo "python=$?"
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

// addSession registers another running session of the fixture's workspace
// with its own capability token and home.
func (fixture machineFixture) addSession(t *testing.T, token string) (Session, string) {
	t.Helper()
	session := Session{ID: uuid.NewString(), Workspace: fixture.workspace.ID, Harness: "claude", Owner: fixture.session.Owner, State: "running", Created: time.Now().UTC()}
	fixture.store.Update(func(next *State) error { next.Sessions[session.ID] = session; return nil })
	host := &Host{session: session, server: fixture.server, done: make(chan struct{})}
	host.key.PrincipalEpoch = fixture.store.Snapshot().Users[session.Owner].Epoch
	fixture.server.mu.Lock()
	fixture.server.hosts[session.ID] = host
	fixture.server.tokens[token] = session.ID
	fixture.server.mu.Unlock()
	t.Cleanup(func() {
		fixture.server.mu.Lock()
		delete(fixture.server.hosts, session.ID)
		fixture.server.mu.Unlock()
	})
	home := filepath.Join(fixture.store.SessionPath(fixture.workspace.ID, session.ID), "home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	return session, home
}

// cloudLease gives a session a ready cloud computer named name, served by the
// fixture's local SSH server instead of Runta.
func (fixture machineFixture) cloudLease(t *testing.T, session Session, name string) Lease {
	t.Helper()
	lease := Lease{ID: uuid.NewString(), Workspace: session.Workspace, Session: session.ID, Name: name, Provider: "runta", Runtime: "runtime-" + name, Principal: session.Owner, State: "ready", Created: time.Now().UTC(), Expires: time.Now().Add(time.Hour).UTC()}
	if err := fixture.store.Update(func(next *State) error { next.Leases[lease.ID] = lease; return nil }); err != nil {
		t.Fatal(err)
	}
	return lease
}

func (fixture machineFixture) fakeCloud(t *testing.T) {
	t.Helper()
	key, err := os.ReadFile(fixture.machine.IdentityFile)
	if err != nil {
		t.Fatal(err)
	}
	fixture.server.resolveCloud = func(_ context.Context, item *agentMachine) error {
		signer, err := ssh.ParsePrivateKey(key)
		if err != nil {
			return err
		}
		hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(fixture.machine.HostKey))
		item.address, item.user, item.signer, item.hostKey = fixture.machine.Address, fixture.machine.User, signer, hostKey
		return err
	}
}

func machineCall(t *testing.T, url, token string, body map[string]any) (int, string) {
	t.Helper()
	data, _ := json.Marshal(body)
	request, _ := http.NewRequest("POST", url+"/mcp/machines", bytes.NewReader(data))
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	text, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(text)
}

// TestMachinesAreVisiblePerSession: two sessions of one workspace each hold a
// cloud computer. Each sees the workspace's connected machine and its own
// cloud computer only, in ls, in its own ~/.ssh/config, through the connect
// endpoint and for renew/rm; releasing clears only that session's entry.
func TestMachinesAreVisiblePerSession(t *testing.T) {
	fixture := newMachineFixture(t)
	fixture.fakeCloud(t)
	other, otherHome := fixture.addSession(t, "token-for-other")
	mine := fixture.cloudLease(t, fixture.session, "a1")
	fixture.cloudLease(t, other, "b1")
	listener := httptest.NewServer(fixture.server.Handler())
	defer listener.Close()
	for _, item := range []struct {
		session      Session
		home, token  string
		own, foreign string
	}{{fixture.session, fixture.home, "token-for-test", "a1", "b1"}, {other, otherHome, "token-for-other", "b1", "a1"}} {
		if err := fixture.server.writeSSHConfig(t.Context(), item.session); err != nil {
			t.Fatal(err)
		}
		config, _ := os.ReadFile(filepath.Join(item.home, ".ssh", "config"))
		if !strings.Contains(string(config), "Host box\n") || !strings.Contains(string(config), "Host "+item.own+"\n") || strings.Contains(string(config), "Host "+item.foreign+"\n") {
			t.Fatalf("%s config:\n%s", item.own, config)
		}
		code, text := machineCall(t, listener.URL, item.token, map[string]any{"action": "ls"})
		if code != http.StatusOK || !strings.Contains(text, `"`+item.own+`"`) || strings.Contains(text, `"`+item.foreign+`"`) || !strings.Contains(text, `"box"`) {
			t.Fatalf("%s ls: %d %s", item.own, code, text)
		}
		for _, action := range []string{"renew", "rm"} {
			if code, text := machineCall(t, listener.URL, item.token, map[string]any{"action": action, "machine": item.foreign}); code != http.StatusConflict || !strings.Contains(text, "not a cloud computer of this session") {
				t.Fatalf("%s %s %s: %d %s", item.own, action, item.foreign, code, text)
			}
		}
		request, _ := http.NewRequest("GET", listener.URL+"/mcp/machines/"+item.foreign+"/connect", nil)
		request.Header.Set("Authorization", "Bearer "+item.token)
		request.Header.Set("Connection", "Upgrade")
		request.Header.Set("Upgrade", "fenbase-ssh")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Fatalf("%s connect to %s: %d", item.own, item.foreign, response.StatusCode)
		}
	}
	// A released (or expired) lease leaves its session's config; the other
	// session's config is untouched.
	mine.State = "released"
	fixture.store.Update(func(next *State) error { next.Leases[mine.ID] = mine; return nil })
	if err := fixture.server.writeSSHConfig(t.Context(), fixture.session); err != nil {
		t.Fatal(err)
	}
	config, _ := os.ReadFile(filepath.Join(fixture.home, ".ssh", "config"))
	known, _ := os.ReadFile(filepath.Join(fixture.home, ".ssh", "known_hosts"))
	if strings.Contains(string(config), "Host a1\n") || strings.Contains(string(known), "a1 ") {
		t.Fatalf("released machine still configured:\n%s\n%s", config, known)
	}
	if config, _ := os.ReadFile(filepath.Join(otherHome, ".ssh", "config")); !strings.Contains(string(config), "Host b1\n") {
		t.Fatalf("other session lost its machine:\n%s", config)
	}
}

// TestSandboxSSHReachesOnlyOwnMachines runs each session's real shell: its own
// cloud computer answers, the other session's name does not resolve, and even
// a hand-written ProxyCommand for it is refused by Fenbase.
func TestSandboxSSHReachesOnlyOwnMachines(t *testing.T) {
	if os.Getenv("FENBASE_SANDBOX_TEST") != "1" {
		t.Skip("requires an admitted Linux sandbox experiment")
	}
	fixture := newMachineFixture(t)
	fixture.fakeCloud(t)
	other, otherHome := fixture.addSession(t, "token-for-other")
	fixture.cloudLease(t, fixture.session, "a1")
	fixture.cloudLease(t, other, "b1")
	listener := httptest.NewServer(fixture.server.Handler())
	defer listener.Close()
	work := fixture.store.WorkPath(fixture.workspace.ID)
	for _, item := range []struct {
		session      Session
		home, token  string
		own, foreign string
	}{{fixture.session, fixture.home, "token-for-test", "a1", "b1"}, {other, otherHome, "token-for-other", "b1", "a1"}} {
		if err := fixture.server.writeSSHConfig(t.Context(), item.session); err != nil {
			t.Fatal(err)
		}
		socket, stop, err := fixture.server.startSessionAgent(item.session)
		if err != nil {
			t.Fatal(err)
		}
		script := `fenbase machine ls
ssh ` + item.own + ` 'echo own-ok'; echo "own=$?"
ssh -o ConnectTimeout=5 ` + item.foreign + ` true 2>&1; echo "foreign=$?"
ssh -o ConnectTimeout=5 -o 'ProxyCommand=/usr/bin/fenbase machine connect ` + item.foreign + `' -o StrictHostKeyChecking=no x true 2>&1; echo "forced=$?"
`
		profile := sandboxProfile{Command: []string{"/bin/bash", "-c", script}, Directory: work, Writable: []string{item.home, work}, Environment: []string{"HOME=" + item.home, "FENBASE_SESSION_TOKEN=" + item.token, "FENBASE_URL=" + listener.URL + "/mcp/"}, NetworkAllow: []string{strings.TrimPrefix(listener.URL, "http://")}}
		centralShell(&profile, item.home, socket)
		command, cleanup, err := sandboxCommand(profile)
		if err != nil {
			t.Fatal(err)
		}
		data, err := command.CombinedOutput()
		cleanup()
		stop()
		output := string(data)
		t.Logf("%s:\n%s", item.own, output)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{item.own + "    runta", "own-ok\nown=0", "Could not resolve hostname " + item.foreign, "foreign=255", "not one of this session's machines", "forced=255"} {
			if !strings.Contains(output, want) {
				t.Fatalf("%s: output lacks %q", item.own, want)
			}
		}
		if strings.Contains(output, item.foreign+"    runta") {
			t.Fatalf("%s lists %s", item.own, item.foreign)
		}
	}
}
