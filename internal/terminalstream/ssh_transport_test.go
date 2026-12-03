package terminalstream

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fennec/internal/commandstream"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestSSHTransportClosePreservesSharedConnection(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)
	go func() {
		raw, err := listener.Accept()
		if err != nil {
			return
		}
		conn, channels, requests, err := ssh.NewServerConn(raw, config)
		if err != nil {
			raw.Close()
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(requests)
		for incoming := range channels {
			channel, requests, err := incoming.Accept()
			if err != nil {
				return
			}
			go func() {
				defer channel.Close()
				for request := range requests {
					if request.Type != "exec" {
						request.Reply(false, nil)
						continue
					}
					var command struct{ Command string }
					if ssh.Unmarshal(request.Payload, &command) != nil {
						request.Reply(false, nil)
						return
					}
					if command.Command == "terminal" && request.WantReply {
						t.Error("terminal startup waits for a redundant exec acknowledgement")
						return
					}
					request.Reply(true, nil)
					if command.Command == "terminal" {
						_ = Serve(context.Background(), channel, channel, nil)
					} else if command.Command == "terminal-command" {
						_ = ServeWithSockets(context.Background(), channel, channel, nil, nil, nil, nil, func(ctx context.Context, _ string) (net.Conn, error) {
							return commandstream.Dial(ctx), nil
						})
					} else if command.Command == "missing-terminal" {
						_, _ = channel.Stderr().Write([]byte("fennec-terminal: missing binary\n"))
						_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{127}))
						return
					} else {
						_, _ = channel.Write([]byte("still connected"))
					}
					_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
					return
				}
			}()
		}
	}()
	client, err := ssh.Dial("tcp", listener.Addr().String(), &ssh.ClientConfig{User: "test", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey()), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	probe, stopProbe := context.WithTimeout(context.Background(), 3*time.Second)
	defer stopProbe()
	if failed, err := ProbeSSHContext(probe, client, "missing-terminal"); err == nil {
		failed.Close()
		t.Fatal("missing terminal accepted")
	} else if !strings.Contains(err.Error(), "missing binary") {
		t.Fatalf("expected stderr tail in probe error, got: %v", err)
	}
	bootstrap, err := commandstream.NewSession(probe, client)
	if err != nil {
		t.Fatalf("failed probe poisoned bootstrap: %v", err)
	}
	data, err := bootstrap.Output("check")
	bootstrap.Close()
	if err != nil || string(data) != "still connected" {
		t.Fatalf("bootstrap after failed probe: %q %v", data, err)
	}
	transport, err := StartSSH(client, "terminal")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := transport.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if transport.Supports("reconcile_routes") {
		t.Fatal("non-operation server advertised route support")
	}
	transport.Close()
	peer, err := client.NewSession()
	if err != nil {
		t.Fatalf("shared SSH was closed: %v", err)
	}
	defer peer.Close()
	output, err := peer.Output("check")
	if err != nil || string(output) != "still connected" {
		t.Fatalf("peer channel failed: %q %v", output, err)
	}
	managed, err := StartSSH(client, "terminal-command")
	if err != nil {
		t.Fatal(err)
	}
	defer managed.Close()
	command, err := commandstream.NewSession(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	command.Stdin = bytes.NewBufferString("registered resident command")
	data, err = command.Output("cat")
	if err != nil || string(data) != "registered resident command" {
		t.Fatalf("resident command registration failed: %q %v", data, err)
	}
	managed.Close()
	<-managed.Done()
	if command, err := commandstream.NewSession(ctx, client); err == nil {
		command.Close()
		t.Fatal("closed resident reopened an unpaced exec channel")
	}
}
