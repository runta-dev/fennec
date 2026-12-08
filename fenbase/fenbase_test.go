package fenbase

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(main *testing.M) {
	if NetworkProxyMain() || SandboxMain() || OpenCodeBridgeMain() || MachineCLIMain() {
		return
	}
	if os.Getenv("FENBASE_NETWORK_PROBE") == "1" {
		response, err := http.Get(os.Getenv("FENBASE_ALLOWED_ENDPOINT"))
		if err != nil {
			os.Exit(91)
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || string(data) != "allowed" {
			os.Exit(92)
		}
		connection, err := net.DialTimeout("tcp", os.Getenv("FENBASE_DENIED_ENDPOINT"), time.Second)
		if err == nil {
			connection.Close()
			os.Exit(93)
		}
		fmt.Print("network confinement verified")
		return
	}
	os.Exit(main.Run())
}

func TestSCRAMProofAndReplay(t *testing.T) {
	verifier, err := NewVerifier("test-password-1130")
	if err != nil {
		t.Fatal(err)
	}
	first := "n=alice,r=" + randomToken()
	exchange, err := beginSCRAM("alice", first, verifier)
	if err != nil {
		t.Fatal(err)
	}
	proof, expected, err := clientProof("test-password-1130", first, exchange.server)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := exchange.finish(proof)
	if err != nil || actual != expected {
		t.Fatalf("SCRAM: %s %v", actual, err)
	}
	other, _ := beginSCRAM("alice", first, verifier)
	if _, err = other.finish(proof); err == nil {
		t.Fatal("replayed proof accepted")
	}
	wrong, _, _ := clientProof("wrong-password", first, exchange.server)
	if _, err = exchange.finish(wrong); err == nil {
		t.Fatal("wrong password accepted")
	}
}

func TestConnectionURIPorts(t *testing.T) {
	for _, example := range []struct{ uri, endpoint string }{
		{"fennec://alice:mock-password@host/foo", "wss://host:7443/v1"},
		{"fennec://alice:mock-password@host:8443/foo", "wss://host:8443/v1"},
		{"fennec://alice:mock-password@[::1]/foo", "wss://[::1]:7443/v1"},
		{"fennec://alice:mock-password@[::1]:8443/foo", "wss://[::1]:8443/v1"},
	} {
		value, err := ParseURI(example.uri, false)
		if err != nil || value.Endpoint != example.endpoint {
			t.Fatalf("URI endpoint: %s %v", value.Endpoint, err)
		}
	}
	for _, uri := range []string{"fennec://alice@host:0/foo", "fennec://alice@host:65536/foo", "fennec://alice@host:/foo", "fennec://alice@host/foo/../bar"} {
		if _, err := ParseURI(uri, false); err == nil {
			t.Fatal("accepted invalid URI")
		}
	}
}

func TestWorkspaceNamesGrantsFilesAndRecovery(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "data")
	store, err := OpenStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.AddUser("alice", "test-password-alice", false); err != nil {
		t.Fatal(err)
	}
	if err = store.AddUser("bob", "test-password-bob", false); err != nil {
		t.Fatal(err)
	}
	alice, _ := userByName(store.Snapshot(), "alice")
	bob, _ := userByName(store.Snapshot(), "bob")
	workspace, err := store.CreateWorkspace(alice, "foo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.CreateWorkspace(bob, "foo"); err == nil {
		t.Fatal("globally duplicate name accepted")
	}
	if canAccess(bob, workspace) {
		t.Fatal("ungranted user has access")
	}
	if err = writeFile(store.WorkPath(workspace.ID), workspace.Quota, FileWrite{Path: "hello", Data: []byte("one")}); err != nil {
		t.Fatal(err)
	}
	if err = writeFile(store.WorkPath(workspace.ID), workspace.Quota, FileWrite{Path: "hello", Data: []byte("two")}); err == nil {
		t.Fatal("stale write accepted")
	}
	outside := filepath.Join(directory, "private")
	os.WriteFile(outside, []byte("secret"), 0600)
	os.Symlink(outside, filepath.Join(store.WorkPath(workspace.ID), "escape"))
	if _, err = readFile(store.WorkPath(workspace.ID), "escape", 0, 128); err == nil {
		t.Fatal("symlink escape accepted")
	}
	if _, err = readFile(store.WorkPath(workspace.ID), "../../private", 0, 128); err == nil {
		t.Fatal("traversal accepted")
	}
	store.Close()
	file, _ := os.OpenFile(filepath.Join(directory, "state.log"), os.O_APPEND|os.O_WRONLY, 0600)
	file.WriteString("{partial")
	file.Close()
	store, err = OpenStore(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if recovered, found := workspaceByName(store.Snapshot(), "foo"); !found || recovered.ID != workspace.ID {
		t.Fatal("workspace recovery lost identity")
	}
}

func TestProtocolAuthorizationAndSharedWorker(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	store.AddUser("alice", "test-password-alice", true)
	store.AddUser("bob", "test-password-bob", false)
	alice, _ := userByName(store.Snapshot(), "alice")
	workspace, _ := store.CreateWorkspace(alice, "foo")
	server := NewServer(store, Config{HBA: []HBARule{{"127.0.0.0/8", "*", "*", "scram-sha-256"}}})
	httpServer := httptest.NewServer(server.Handler())
	defer httpServer.Close()
	endpoint := "ws" + strings.TrimPrefix(httpServer.URL, "http") + "/v1"
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if client, err := Dial(ctx, ConnectionURI{Endpoint: endpoint, Username: "bob", Password: "test-password-bob", Workspace: "foo"}); err == nil {
		client.Close()
		t.Fatal("ungranted login accepted")
	}
	client, err := Dial(ctx, ConnectionURI{Endpoint: endpoint, Username: "alice", Password: "test-password-alice", Workspace: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = client.Call(ctx, "workspace.grant", "", map[string]string{"user": "bob"}, nil); err != nil {
		t.Fatal(err)
	}
	bob, err := Dial(ctx, ConnectionURI{Endpoint: endpoint, Username: "bob", Password: "test-password-bob", Workspace: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	defer bob.Close()
	if err = bob.Call(ctx, "files.write", "", map[string]any{"change": FileWrite{Path: "shared.txt", Data: []byte("before")}}, nil); err != nil {
		t.Fatal(err)
	}
	var session Session
	if err = client.Call(ctx, "session.create", "", map[string]string{"harness": "codex"}, &session); err != nil {
		t.Fatal(err)
	}
	worker, err := Dial(ctx, ConnectionURI{Endpoint: endpoint, Username: "alice", Password: "test-password-alice", Workspace: "foo"})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	ready := make(chan struct{})
	go func() {
		worker.Call(ctx, "worker.attach", "", map[string]string{"name": "test-worker"}, nil)
		close(ready)
		for event := range worker.Events() {
			if event.Type != "worker.execute" {
				continue
			}
			var job ToolJob
			json.Unmarshal(event.Data, &job)
			result := runJob(ctx, worker, t.TempDir(), job)
			worker.Call(ctx, "worker.result", "", map[string]any{"job": job.ID, "result": result}, nil)
		}
	}()
	<-ready
	var result ToolResult
	if err = client.Call(ctx, "compute.execute", session.ID, map[string]any{"command": []string{"/bin/sh", "-c", "printf after > shared.txt; printf REMOTE_OK"}}, &result); err != nil {
		t.Fatal(err)
	}
	if result.Error != "" || result.Output != "REMOTE_OK" {
		t.Fatalf("remote result: %+v", result)
	}
	data, err := readFile(store.WorkPath(workspace.ID), "shared.txt", 0, 128)
	if err != nil || string(data) != "after" {
		t.Fatalf("workspace: %q %v", data, err)
	}
	if err = client.Call(ctx, "workspace.revoke", "", map[string]string{"user": "bob"}, nil); err != nil {
		t.Fatal(err)
	}
	if err = bob.Call(ctx, "files.list", "", nil, nil); err == nil {
		t.Fatal("revoked client retained access")
	}
}

func TestSandboxDeniesFilesAndWorkspaceExec(t *testing.T) {
	if os.Getenv("FENBASE_SANDBOX_TEST") != "1" {
		t.Skip("requires an admitted Linux sandbox experiment")
	}
	work := t.TempDir()
	private := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(private, []byte("secret"), 0600)
	profile := sandboxProfile{Command: []string{"/bin/sh", "-c", "printf allowed > allowed; if read line < \"$1\"; then exit 90; fi; /usr/bin/cp /usr/bin/true ./t && exec ./t; exit 91", "probe", private}, Directory: work, ReadOnly: []string{"/usr", "/lib", "/lib64", "/dev/null"}, Writable: []string{work}, Environment: []string{"PATH=/usr/bin:/bin"}}
	command, cleanup, err := sandboxCommand(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("a program in the workspace ran: %s", output)
	}
	if data, readErr := os.ReadFile(filepath.Join(work, "allowed")); readErr != nil || string(data) != "allowed" {
		t.Fatalf("sandbox failed to bootstrap: %s %v", output, err)
	}
	if !strings.Contains(string(output), "Operation not permitted") && !strings.Contains(string(output), "Permission denied") {
		t.Fatalf("unexpected failure: %s", output)
	}
}

func TestSandboxNetworkAllowlist(t *testing.T) {
	if os.Getenv("FENBASE_SANDBOX_TEST") != "1" {
		t.Skip("requires an admitted Linux sandbox experiment")
	}
	allowed := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { fmt.Fprint(writer, "allowed") }))
	defer allowed.Close()
	denied := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) { fmt.Fprint(writer, "denied") }))
	defer denied.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	profile := sandboxProfile{Command: []string{executable}, Directory: work, Writable: []string{work}, ReadOnly: []string{"/usr", "/lib", "/lib64", "/dev/null"}, NetworkAllow: []string{strings.TrimPrefix(allowed.URL, "http://")}, Environment: []string{"FENBASE_NETWORK_PROBE=1", "FENBASE_ALLOWED_ENDPOINT=" + allowed.URL, "FENBASE_DENIED_ENDPOINT=" + strings.TrimPrefix(denied.URL, "http://")}}
	command, cleanup, err := sandboxCommand(profile)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	output, err := command.CombinedOutput()
	if err != nil || string(output) != "network confinement verified" {
		t.Fatalf("network isolation: %s %v", output, err)
	}
}

func TestCloudBudgetAndHBA(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	server := NewServer(store, Config{})
	if err := server.reserveCloud(Lease{ID: "disabled", Provider: "runta", State: "provisioning"}); err == nil {
		t.Fatal("disabled cloud provisioning admitted")
	}
	t.Setenv("FENBASE_TEST_CLOUD_TOKEN", "mock-only")
	server.Config.Cloud = CloudConfig{Endpoint: "https://example.invalid", TokenEnv: "FENBASE_TEST_CLOUD_TOKEN", MaxRuntimes: 1}
	if err := server.reserveCloud(Lease{ID: "first", Provider: "runta", State: "provisioning-unknown"}); err != nil {
		t.Fatal(err)
	}
	if err := server.reserveCloud(Lease{ID: "second", Provider: "runta", State: "provisioning"}); err == nil {
		t.Fatal("unknown allocation did not consume budget")
	}
	rules := []HBARule{{CIDR: "127.0.0.0/8", User: "alice", Workspace: "private", Method: "reject"}, {CIDR: "127.0.0.0/8", User: "*", Workspace: "*", Method: "scram-sha-256"}}
	if allowedHBA(rules, "127.0.0.1:2000", "alice", "private") || allowedHBA(rules, "10.0.0.1:2000", "alice", "public") || !allowedHBA(rules, "127.0.0.1:2000", "alice", "public") {
		t.Fatal("HBA rule ordering or implicit deny failed")
	}
}
