package sshtransport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

func sshFixture(t *testing.T) (*ssh.ClientConfig, dialFunc) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	server := &ssh.ServerConfig{NoClientAuth: true}
	server.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer raw.Close()
				connection, channels, requests, err := ssh.NewServerConn(raw, server)
				if err != nil {
					return
				}
				defer connection.Close()
				go ssh.DiscardRequests(requests)
				for channel := range channels {
					channel.Reject(ssh.UnknownChannelType, "test")
				}
			}()
		}
	}()
	return &ssh.ClientConfig{User: "runtime", HostKeyCallback: ssh.FixedHostKey(signer.PublicKey())}, func(ctx context.Context, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", listener.Addr().String())
	}
}

func TestHandshakeTimeoutFallsBackAndPreservesConnection(t *testing.T) {
	config, working := sshFixture(t)
	var fallback atomic.Int32
	stalled := func(context.Context, string) (net.Conn, error) {
		client, server := net.Pipe()
		go func() { io.Copy(io.Discard, server); server.Close() }()
		return client, nil
	}
	client, err := dial(context.Background(), "ssh.runta.com:22", "auto", config, true, 100*time.Millisecond, stalled, func(ctx context.Context, endpoint string) (net.Conn, error) {
		fallback.Add(1)
		if endpoint != "wss://runfennec.com/connect/ssh" {
			t.Errorf("endpoint %s", endpoint)
		}
		return working(ctx, endpoint)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if fallback.Load() != 1 {
		t.Fatalf("fallback calls %d", fallback.Load())
	}
	time.Sleep(150 * time.Millisecond)
	_, _, err = client.SendRequest("keepalive@test", true, nil)
	if err != nil {
		t.Fatalf("handshake deadline leaked to live connection: %v", err)
	}
}

func TestTransportModesAndHostKeyFailures(t *testing.T) {
	config, working := sshFixture(t)
	for _, mode := range []string{"auto", "ssh", "https"} {
		t.Run(mode, func(t *testing.T) {
			var directCalls, tunnelCalls int
			client, err := dial(context.Background(), "ssh.runta.com:22", mode, config, true, time.Second, func(ctx context.Context, address string) (net.Conn, error) {
				directCalls++
				return working(ctx, address)
			}, func(ctx context.Context, address string) (net.Conn, error) {
				tunnelCalls++
				return working(ctx, address)
			})
			if err != nil {
				t.Fatal(err)
			}
			client.Close()
			if mode == "https" && (directCalls != 0 || tunnelCalls != 1) || mode != "https" && (directCalls != 1 || tunnelCalls != 0) {
				t.Fatalf("direct=%d tunnel=%d", directCalls, tunnelCalls)
			}
		})
	}
	config.HostKeyCallback = func(string, net.Addr, ssh.PublicKey) error { return errors.New("host key mismatch") }
	client, err := dial(context.Background(), "ssh.runta.com:22", "auto", config, true, time.Second, working, func(context.Context, string) (net.Conn, error) {
		t.Error("must not fall back on host key rejection")
		return nil, io.EOF
	})
	if client != nil || err == nil || !strings.Contains(err.Error(), "host key mismatch") {
		t.Fatalf("client=%v err=%v", client, err)
	}
}

func TestCanceledAndUnsupportedTransportsDoNotFallBack(t *testing.T) {
	config, working := sshFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	never := func(context.Context, string) (net.Conn, error) { t.Error("unexpected fallback"); return nil, io.EOF }
	if _, err := dial(ctx, "ssh.runta.com:22", "auto", config, true, time.Second, working, never); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, mode := range []string{"invalid", "https"} {
		if _, err := dial(context.Background(), "self-hosted:22", mode, config, true, time.Second, never, never); err == nil {
			t.Fatal("expected validation error")
		}
	}
}

func TestWebSocketPreservesBinaryStream(t *testing.T) {
	upgrader := websocket.Upgrader{Subprotocols: []string{"fen-ssh-v1"}}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		socket, err := upgrader.Upgrade(response, request, nil)
		if err != nil {
			return
		}
		defer socket.Close()
		for {
			kind, data, err := socket.ReadMessage()
			if err != nil {
				return
			}
			if err := socket.WriteMessage(kind, data); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	connection, err := dialWebSocket(context.Background(), "ws"+strings.TrimPrefix(server.URL, "http"))
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	connection.SetDeadline(time.Now().Add(3 * time.Second))
	want := bytes.Repeat([]byte{0, 255, 13, 10, 27}, 50000)
	done := make(chan error, 1)
	go func() { _, err := connection.Write(want); done <- err }()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(connection, got); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("stream changed")
	}
}

func TestLiveHTTPSKeyExchange(t *testing.T) {
	if os.Getenv("FEN_HTTPS_E2E") != "1" {
		t.Skip("set FEN_HTTPS_E2E=1 to probe the public relay")
	}
	reached := errors.New("key exchange reached the pinned-host verification stage")
	config := &ssh.ClientConfig{User: "https-probe", HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
		t.Logf("SSH host fingerprint: %s", ssh.FingerprintSHA256(key))
		return reached
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := Dial(ctx, "ssh.runta.com:22", "https", config, true)
	if !errors.Is(err, reached) {
		t.Fatalf("bidirectional HTTPS SSH key exchange failed: %v", err)
	}
}
