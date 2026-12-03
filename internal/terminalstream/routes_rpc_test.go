package terminalstream

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fennec/internal/cloudops"
	cloudruntime "fennec/internal/runtime"
	"fennec/internal/setup"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRouteRPCServiceChild(t *testing.T) {
	if os.Getenv("FENNEC_ROUTE_RPC_CHILD") != "1" {
		return
	}
	// The parent owns the home (routeRPCChild): this process ends with os.Exit,
	// which skips t.TempDir's cleanup and left one directory per run.
	home := os.Getenv("FENNEC_ROUTE_RPC_HOME")
	if home == "" {
		os.Exit(2)
	}
	runtime := cloudruntime.NewLocalRuntime(home)
	if binary := os.Getenv("FENNEC_RPC_TEST_BINARY"); binary != "" {
		for _, name := range []string{".local/fennec/node/bin/node", ".local/bin/herdr-core"} {
			path := filepath.Join(runtime.Home, name)
			if os.MkdirAll(filepath.Dir(path), 0700) != nil || os.Symlink(binary, path) != nil {
				os.Exit(2)
			}
		}
	}
	if err := ServeWithOperations(context.Background(), os.Stdin, os.Stdout, nil, nil, nil, cloudops.Operator(runtime)); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// routeRPCChild runs TestRouteRPCServiceChild as a resident whose home is a
// directory of t, removed when t ends.
func routeRPCChild(t *testing.T, executable string, env ...string) *exec.Cmd {
	command := exec.Command(executable, "-test.run=^TestRouteRPCServiceChild$")
	command.Env = append(append(os.Environ(), "FENNEC_ROUTE_RPC_CHILD=1", "FENNEC_ROUTE_RPC_HOME="+t.TempDir()), env...)
	return command
}

func TestRoutesReuseResidentProtocol(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := routeRPCChild(t, executable)
	transport, err := Start(command)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := transport.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if !transport.Supports("reconcile_routes") {
		t.Fatal("route capability missing")
	}
	if !transport.Supports("reconcile_routes_sync") {
		t.Fatal("synchronized route capability missing")
	}
	if !transport.Supports("model_accounts") {
		t.Fatal("account capability missing")
	}
	_, err = transport.Operate(ctx, cloudops.Operation{Kind: "model_accounts", Accounts: &setup.ModelAccountsRequest{Version: 1, Files: map[string]string{"unapproved.json": base64.StdEncoding.EncodeToString([]byte(`{"secret":"fixture-private-value"}`))}}})
	if err == nil {
		t.Fatal("invalid credential store accepted")
	}
	for _, agent := range []string{"codex", "pi"} {
		raw, err := transport.Operate(ctx, cloudops.Operation{Kind: "reconcile_routes", Routes: []setup.AgentRoute{{Agent: agent, Problem: "model_selection_required"}}})
		var results []setup.RouteResult
		if err != nil || json.Unmarshal(raw, &results) != nil || len(results) != 1 || results[0].Agent != agent || results[0].Status != "model_selection_required" {
			t.Fatalf("resident route reply: %s %v", raw, err)
		}
	}
	if !transport.Alive() {
		t.Fatal("route operation closed shared transport")
	}
}

func TestNativeCredentialsReuseResidentChannelWithoutGateway(t *testing.T) {
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	command := routeRPCChild(t, executable)
	transport, e := Start(command)
	if e != nil {
		t.Fatal(e)
	}
	defer transport.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e = transport.Ready(ctx); e != nil {
		t.Fatal(e)
	}
	if !transport.Supports("native_accounts") {
		t.Fatal("native capability absent")
	}
	request := setup.ModelAccountsRequest{Version: 1, Native: true, Agents: []string{"codex"}, Files: map[string]string{"codex/auth.json": base64.StdEncoding.EncodeToString([]byte(`{"tokens":{"access_token":"fixture-secret"}}`)), "env.json": base64.StdEncoding.EncodeToString([]byte(`{}`))}}
	for i := 0; i < 2; i++ {
		raw, e := transport.Operate(ctx, cloudops.Operation{Kind: "model_accounts", Accounts: &request})
		if e != nil {
			t.Fatal(e)
		}
		result, e := setup.DecodeModelAccountsResult(raw, len(request.Files))
		if e != nil || !result.NativeReady["codex"] {
			t.Fatal("native readiness missing", e)
		}
	}
	if !transport.Alive() {
		t.Fatal("native sync closed resident channel")
	}
}

func TestReconfigurationUsesExistingResidentProtocol(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	trueBinary, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if err = os.Symlink(trueBinary, bin+"/codex"); err != nil {
		t.Fatal(err)
	}
	command := routeRPCChild(t, executable, "PATH="+bin, "FENNEC_RPC_TEST_BINARY="+trueBinary)
	transport, err := Start(command)
	if err != nil {
		t.Fatal(err)
	}
	defer transport.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err = transport.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if !transport.Supports("reconfigure_runtime") {
		t.Fatal("configuration capability missing")
	}
	pid := command.Process.Pid
	request := setup.RuntimeConfiguration{Accounts: setup.ModelAccountsRequest{Version: 1, Native: true, Agents: []string{"codex"}, Files: map[string]string{"env.json": base64.StdEncoding.EncodeToString([]byte(`{}`)), "codex/auth.json": base64.StdEncoding.EncodeToString([]byte(`{"tokens":{"access_token":"fixture-only"}}`))}}}
	for i := 0; i < 2; i++ {
		raw, err := transport.Operate(ctx, cloudops.Operation{Kind: "reconfigure_runtime", Configuration: &request})
		if err != nil {
			t.Fatal(err)
		}
		var result setup.RuntimeConfigurationResult
		if json.Unmarshal(raw, &result) != nil || result.NeedsSetup || len(result.Routes) != 1 || result.Routes[0].Status != "configured" {
			t.Fatal("configuration not verified", string(raw))
		}
		if !transport.Alive() || command.Process.Pid != pid {
			t.Fatal("configuration replaced the resident transport")
		}
	}
}
