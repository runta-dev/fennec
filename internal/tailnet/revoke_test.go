package tailnet

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestRevokeRequiresCurrentWorkerIdentity(t *testing.T) {
	previous := dial
	dial = func(context.Context, paths, string, int) (net.Conn, error) {
		t.Fatal("must not connect to a missing, offline or policy-authorized worker")
		return nil, errors.New("unexpected dial")
	}
	t.Cleanup(func() { dial = previous })
	for _, peer := range []*node{
		{ID: "different-node", Online: true, TailscaleIPs: []string{"100.64.0.1"}},
		{ID: "worker", Online: false, TailscaleIPs: []string{"100.64.0.1"}},
		{ID: "worker", Online: true, TailscaleIPs: []string{"100.64.0.1"}, SSH_HostKeys: []string{"advertised-host-key"}},
	} {
		p := paths{t.TempDir()}
		if err := os.MkdirAll(p.bin(), 0700); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(backend{BackendState: "Running", Peer: map[string]*node{"peer": peer}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p.tailscale(), []byte("#!/bin/sh\nprintf '%s' '"+string(data)+"'\n"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := revokeComputer(context.Background(), p, Computer{ID: "worker", Host: "100.64.0.1", User: "worker"}); err == nil {
			t.Fatal("unsafe worker revocation was accepted")
		}
	}
}

func TestRevokeOnlyExactPublicKey(t *testing.T) {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	fields := strings.Fields(line)
	for _, fixture := range []struct{ input, want string }{
		{line + " old-comment\n" + AuthorizeLine(line) + "\n", ""},
		{"# " + line + "\nssh-ed25519 OTHER " + line + "\n", "# " + line + "\nssh-ed25519 OTHER " + line + "\n"},
		{`command="echo hello world",from="100.64.0.0/10" ` + line + "\n", ""},
		{`command="echo \"quoted\"" ` + line + "\n", ""},
		{"ssh-ed25519 " + fields[1] + "SUFFIX keep\n", "ssh-ed25519 " + fields[1] + "SUFFIX keep\n"},
	} {
		home := t.TempDir()
		directory := filepath.Join(home, ".ssh")
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(directory, "authorized_keys")
		if err := os.WriteFile(path, []byte(fixture.input), 0600); err != nil {
			t.Fatal(err)
		}
		for attempt := 0; attempt < 2; attempt++ {
			command := exec.Command("sh", "-c", revokeKeyCommand(key))
			command.Env = append(os.Environ(), "HOME="+home)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("revoke: %v %s", err, output)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != fixture.want {
				t.Fatalf("revoked another key or retained target: %q want %q: %v", data, fixture.want, err)
			}
		}
	}
}

func TestRemoveRetainsWorkerUntilRevoked(t *testing.T) {
	p := paths{t.TempDir()}
	list := []Computer{{ID: "worker-a", Host: "100.64.0.1", User: "worker", Alias: "worker-a"}, {ID: "worker-b", Host: "100.64.0.2", User: "worker", Alias: "worker-b"}}
	if err := saveComputers(p, list); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(p.sshConfig())
	if err != nil {
		t.Fatal(err)
	}
	failure := errors.New("offline")
	err = removeComputer(context.Background(), p, "worker-a", func(context.Context, paths, Computer) error { return failure })
	if !errors.Is(err, failure) || len(loadComputers(p)) != 2 {
		t.Fatal("failed revocation must retain its retryable local record")
	}
	after, _ := os.ReadFile(p.sshConfig())
	if string(before) != string(after) {
		t.Fatal("failed revocation removed SSH configuration")
	}
	called := false
	err = removeComputer(context.Background(), p, "worker-a", func(_ context.Context, _ paths, computer Computer) error {
		called = true
		if computer.ID != "worker-a" || len(loadComputers(p)) != 2 {
			t.Fatal("local record removed before remote revocation")
		}
		return nil
	})
	if err != nil || !called || len(loadComputers(p)) != 1 || loadComputers(p)[0].ID != "worker-b" {
		t.Fatalf("unexpected removal: %v %+v", err, loadComputers(p))
	}
}
