package fenbase

import (
	"context"
	"strings"
	"testing"
)

func TestParseURISSHGateway(t *testing.T) {
	uri, err := ParseURI("fennec://alice:super-secret-pass@127.0.0.1:7443/demo?ssh=fenbase@rt-123.ssh.runta.xyz", false)
	if err != nil {
		t.Fatalf("ParseURI SSH loopback: %v", err)
	}
	if uri.Endpoint != "ws://127.0.0.1:7443/v1" {
		t.Fatalf("endpoint = %q, want ws://127.0.0.1:7443/v1", uri.Endpoint)
	}
	if uri.Username != "alice" || uri.Password != "super-secret-pass" || uri.Workspace != "demo" {
		t.Fatalf("parsed identity mismatch: %+v", uri)
	}
	if uri.SSH == nil || uri.SSH.User != "fenbase" || uri.SSH.Host != "rt-123.ssh.runta.xyz" || uri.SSH.Port != "22" {
		t.Fatalf("ssh gateway = %+v", uri.SSH)
	}
	if got := uri.SSH.Destination(); got != "fenbase@rt-123.ssh.runta.xyz" {
		t.Fatalf("destination = %q", got)
	}

	// Non-loopback target over SSH still uses wss, and still requires user "fenbase".
	remote, err := ParseURI("fennec://alice:super-secret-pass@fenbase.internal/demo?ssh=fenbase@bastion.example:2222", false)
	if err != nil {
		t.Fatalf("ParseURI SSH remote: %v", err)
	}
	if remote.Endpoint != "wss://fenbase.internal:7443/v1" {
		t.Fatalf("remote endpoint = %q, want wss://fenbase.internal:7443/v1", remote.Endpoint)
	}
	if remote.SSH == nil || remote.SSH.Port != "2222" || remote.SSH.Destination() != "fenbase@bastion.example:2222" {
		t.Fatalf("remote ssh gateway = %+v", remote.SSH)
	}

	// Dial without an SSH dialer must refuse SSH URIs.
	if _, err := Dial(context.Background(), uri); err == nil || !strings.Contains(err.Error(), "SSH") {
		t.Fatalf("Dial(SSH) = %v, want SSH error", err)
	}

	invalid := []string{
		"fennec://alice:secret@127.0.0.1/demo?foo=bar",
		"fennec://alice:secret@127.0.0.1/demo?ssh=",
		"fennec://alice:secret@127.0.0.1/demo?ssh=no-at-sign",
		"fennec://alice:secret@127.0.0.1/demo?ssh=@ssh.runta.xyz",
		"fennec://alice:secret@127.0.0.1/demo?ssh=root@rt-123.ssh.runta.xyz",
		"fennec://alice:secret@127.0.0.1/demo?ssh=rt-123@ssh.runta.xyz",
		"fennec://alice:secret@127.0.0.1/demo?ssh=fenbase@",
		"fennec://alice:secret@127.0.0.1/demo?ssh=fenbase@rt-123.ssh.runta.xyz:99999",
		"fennec://alice:secret@127.0.0.1/demo?ssh=fenbase@rt-123.ssh.runta.xyz&extra=1",
	}
	for _, raw := range invalid {
		if _, err := ParseURI(raw, false); err == nil {
			t.Fatalf("accepted invalid URI %q", raw)
		}
	}
}
