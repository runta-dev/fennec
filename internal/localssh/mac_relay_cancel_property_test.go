package localssh

import (
	"context"
	"math/rand"
	"net"
	"os"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"fennec/internal/proptest"
)

// Cancelling a Mac relay ends it and its local SSH connection in every phase,
// over a socket or ProxyCommand stdio, so ControlMaster cannot keep using it.
func TestPropertyCanceledMacRelayRetiresLocalConnection(t *testing.T) {
	proptest.Run(t, 12, func(t *testing.T, r *rand.Rand) {
		phase := proptest.Pick(r, "handshake", "dial", "idle", "command")
		transport := proptest.Pick(r, "socket", "stdio")
		h := newMacServer(t, 0)
		var local, relay net.Conn
		if transport == "socket" {
			local, relay = socketPair(t)
		} else {
			fromClient, toRelay, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			fromRelay, toClient, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			relay = stdioConn{Reader: fromClient, WriteCloser: toClient}
			local = stdioConn{Reader: fromRelay, WriteCloser: toRelay}
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		options := h.options()
		if phase == "dial" {
			options.Dial = func(ctx context.Context) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
		done := make(chan struct{})
		go func() { RunMacRelay(ctx, relay, options); close(done) }()
		defer func() {
			cancel()
			local.Close()
			relay.Close()
			<-done
		}()
		clientDone := make(chan struct{})
		if phase == "handshake" {
			close(clientDone)
		} else {
			connection, channels, requests, err := gossh.NewClientConn(local, "relay", &gossh.ClientConfig{
				User: "fennec", Auth: []gossh.AuthMethod{gossh.PublicKeys(h.identity)},
				HostKeyCallback: gossh.FixedHostKey(h.relayKey.PublicKey()),
			})
			if err != nil {
				t.Fatal(err)
			}
			client := gossh.NewClient(connection, channels, requests)
			defer client.Close()
			switch phase {
			case "idle":
				if _, _, err := run(t, client, "true", ""); err != nil {
					t.Fatal(err)
				}
			case "command":
				session, err := client.NewSession()
				if err != nil {
					t.Fatal(err)
				}
				defer session.Close()
				stdin, err := session.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				defer stdin.Close()
				if err := session.Start("cat"); err != nil {
					t.Fatal(err)
				}
			}
			go func() { client.Wait(); close(clientDone) }()
		}
		time.Sleep(time.Duration(r.Intn(3)) * time.Millisecond)
		cancel()
		for _, ended := range []chan struct{}{done, clientDone} {
			select {
			case <-ended:
			case <-time.After(time.Second):
				t.Fatalf("%s over %s: canceled relay is still serving its SSH connection", phase, transport)
			}
		}
	})
}
