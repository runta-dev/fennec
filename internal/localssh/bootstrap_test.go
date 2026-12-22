package localssh

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	gliderssh "github.com/gliderlabs/ssh"
	"golang.org/x/crypto/ssh"
)

func TestRelayProcessSurvivesServerRename(t *testing.T) {
	root := filepath.Join(t.TempDir(), ".local/fennec")
	device := "aabbccdd"
	base := filepath.Join(root, "relay-"+device)
	for _, name := range []string{"fennec-server", "fennec-terminal"} {
		path := filepath.Join(root, "bin", name)
		args := []byte(path + "\x00relay-serve\x00" + device + "\x00" + relayRevision + "\x00")
		if !relayProcessMatches(args, base, device) {
			t.Errorf("did not recognize running %s", name)
		}
		if relayProcessMatches(args, base, "11223344") || relayProcessMatches(args, filepath.Join(root, "other", "relay-"+device), device) {
			t.Errorf("accepted %s with the wrong device or installation path", name)
		}
	}
}

func TestExistingRelayRequiresRevisionProcessIdentityAndListener(t *testing.T) {
	home := t.TempDir()
	device := "aabbccdd"
	base := filepath.Join(home, ".local/fennec/relay-"+device)
	if err := os.MkdirAll(base, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	state := map[string]any{"pid": 123, "bridge_port": port, "agent_port": port, "revision": relayRevision}
	save := func() {
		raw, _ := json.Marshal(state)
		if err := os.WriteFile(filepath.Join(base, "state.json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	save()
	read := func(string) ([]byte, error) {
		return []byte(filepath.Join(home, ".local/fennec/bin/fennec-server") + "\x00relay-serve\x00" + device + "\x00"), nil
	}
	process, err := inspectRelayProcess(home, device, read)
	if err != nil || !process.Ready || process.BridgePort != port || process.AgentPort != port {
		t.Fatalf("valid relay process: %+v %v", process, err)
	}
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if connection, err := listener.Accept(); err == nil {
		connection.Close()
		t.Fatal("process inspection opened a connection and could consume a parked bridge")
	} else if networkError, ok := err.(net.Error); !ok || !networkError.Timeout() {
		t.Fatalf("accept: %v", err)
	}
	if err := listener.(*net.TCPListener).SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	result, err := inspectExistingRelay(context.Background(), home, device, read)
	if err != nil || !result.Ready || result.NeedsSetup {
		t.Fatalf("valid relay: %+v %v", result, err)
	}
	state["revision"] = legacyRelayRevision
	save()
	result, err = inspectExistingRelay(context.Background(), home, device, read)
	if err != nil || !result.Ready || result.Revision != legacyRelayRevision {
		t.Fatalf("legacy Mac relay was rejected after cloud upgrade: %+v %v", result, err)
	}
	state["revision"] = relayRevision
	save()
	if _, err = inspectExistingRelay(context.Background(), home, device, func(string) ([]byte, error) { return []byte("unrelated process"), nil }); err == nil {
		t.Fatal("accepted unrelated process at recorded PID")
	}
	result, err = inspectExistingRelay(context.Background(), home, device, func(string) ([]byte, error) { return nil, os.ErrNotExist })
	if err != nil || !result.NeedsSetup {
		t.Fatal("dead relay did not request cold setup", result, err)
	}
	state["revision"] = "old"
	save()
	result, err = inspectExistingRelay(context.Background(), home, device, read)
	if err != nil || !result.NeedsSetup {
		t.Fatal("stale relay revision reused", result, err)
	}
	state["revision"] = relayRevision
	agentListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	state["agent_port"] = agentListener.Addr().(*net.TCPAddr).Port
	agentListener.Close()
	save()
	result, err = inspectExistingRelay(context.Background(), home, device, read)
	if err != nil || !result.NeedsSetup {
		t.Fatal("closed agent port reused", result, err)
	}
	state["agent_port"] = port
	save()
	listener.Close()
	result, err = inspectExistingRelay(context.Background(), home, device, read)
	if err != nil || !result.NeedsSetup {
		t.Fatal("closed relay port reused", result, err)
	}
}

func TestResidentConnectorFailureNeverReplaysOrClosesPeers(t *testing.T) {
	for _, ambiguous := range []bool{false, true} {
		var commands atomic.Int32
		client := linkLeaseClient(t, func(server *gliderssh.Server) {
			server.Handler = func(s gliderssh.Session) { commands.Add(1); s.Exit(0) }
		})
		expected := errors.New("reply lost after mutation")
		config := LinkConfig{RuntimeID: "owned", Directory: t.TempDir(), VerifiedOwner: "owner", SharedSSH: func(context.Context) (*ssh.Client, error) { return client, nil }, Bootstrap: func(_ context.Context, request LinkBootstrap) (LinkBootstrapResult, error) {
			if request.RelayRevision != relayRevision {
				t.Fatal("updated Mac did not advertise acknowledged bridge support")
			}
			if ambiguous {
				return LinkBootstrapResult{}, nil
			}
			return LinkBootstrapResult{}, expected
		}}
		err := linkOnce(context.Background(), nil, config, "aabbccdd", "fixture.local", "unused", "owner", func(string, string) {})
		if err == nil || (!ambiguous && !errors.Is(err, expected)) || commands.Load() != 0 {
			t.Fatal("uncertain bootstrap retried over exec", err, commands.Load())
		}
		session, err := client.NewSession()
		if err != nil {
			t.Fatal("peer connection closed", err)
		}
		session.Close()
	}
}
