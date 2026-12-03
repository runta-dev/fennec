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

func resetHTTPSPreference(t *testing.T) {
	t.Helper()
	clear := func() {
		httpsPreference.mu.Lock()
		httpsPreference.until = map[string]time.Time{}
		httpsPreference.mu.Unlock()
	}
	clear()
	t.Cleanup(func() {
		clear()
		now = time.Now
	})
}

func TestHandshakeTimeoutFallsBackAndPreservesConnection(t *testing.T) {
	resetHTTPSPreference(t)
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

func TestProxiedAutoModeFallsBackToWebSocketOnStalledOrEOFBanner(t *testing.T) {
	for _, tc := range []struct {
		name  string
		stall bool
	}{
		{"stalled banner after CONNECT 200", true},
		{"EOF after CONNECT 200", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearProxyEnv(t)
			wsURL, wsAddr, hostKey, wsAccepts := startFakeWebSocketSSHServer(t)
			opts := fakeProxyOptions{backendAddr: wsAddr}
			if tc.stall {
				opts.stallTarget = "ssh.runta.com:22"
			} else {
				opts.closeTarget = "ssh.runta.com:22"
			}
			proxy := startFakeConnectProxy(t, opts)
			t.Setenv("FENNEC_SSH_PROXY", "http://alice:s3cr3t@"+proxy.addr)
			logs := captureLogs(t)

			cfg := &ssh.ClientConfig{
				User:            "runtime-1",
				HostKeyCallback: ssh.FixedHostKey(hostKey),
				Timeout:         150 * time.Millisecond,
			}
			client, err := dialResolved(context.Background(), "ssh.runta.com:22", "auto", cfg, true, func(string) string { return wsURL }, dialTCP, dialWebSocket)
			if err != nil {
				t.Fatalf("expected auto mode to fall back to websocket, got: %v", err)
			}
			defer client.Close()

			if _, _, err := client.SendRequest("keepalive@test", true, nil); err != nil {
				t.Fatalf("keepalive over fallback websocket failed: %v", err)
			}
			if wsAccepts.Load() != 1 {
				t.Fatalf("expected 1 websocket accept, got %d", wsAccepts.Load())
			}
			proxy.mu.Lock()
			targets := append([]string(nil), proxy.targets...)
			proxy.mu.Unlock()
			if len(targets) != 2 || targets[0] != "ssh.runta.com:22" || targets[1] != wsAddr {
				t.Fatalf("expected proxy CONNECT targets [ssh.runta.com:22 %s], got %v", wsAddr, targets)
			}
			for _, secret := range []string{"alice", "s3cr3t"} {
				if strings.Contains(logs.String(), secret) {
					t.Fatalf("proxy credential leaked to log: %q", logs.String())
				}
			}
		})
	}
}

func TestProxiedSSHModeDoesNotFallBackAndIncludesHintOnTimeout(t *testing.T) {
	clearProxyEnv(t)
	_, hostKey, _ := startFakeSSHServer(t)
	proxy := startFakeConnectProxy(t, fakeProxyOptions{stallTarget: "ssh.runta.com:22"})
	t.Setenv("FENNEC_SSH_PROXY", "http://bob:topsecret@"+proxy.addr)
	logs := captureLogs(t)

	var tunnelCalls atomic.Int32
	neverTunnel := func(context.Context, string) (net.Conn, error) {
		tunnelCalls.Add(1)
		t.Error("ssh mode must not fall back to websocket")
		return nil, io.EOF
	}
	cfg := &ssh.ClientConfig{
		User:            "runtime-1",
		HostKeyCallback: ssh.FixedHostKey(hostKey),
		Timeout:         120 * time.Millisecond,
	}
	client, err := dialResolved(context.Background(), "ssh.runta.com:22", "ssh", cfg, true, Tunnel, dialTCP, neverTunnel)
	if client != nil {
		client.Close()
		t.Fatal("expected stalled ssh mode dial to fail")
	}
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if tunnelCalls.Load() != 0 {
		t.Fatalf("expected 0 tunnel calls, got %d", tunnelCalls.Load())
	}
	if proxy.connectCount.Load() != 1 {
		t.Fatalf("expected 1 proxy connect, got %d", proxy.connectCount.Load())
	}
	if !isTimeoutError(err) {
		t.Fatalf("expected timeout error, got %T: %v", err, err)
	}
	for _, want := range []string{proxy.addr, "transport=ssh", "try FEN_SSH_TRANSPORT=https"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q missing %q", err.Error(), want)
		}
	}
	combined := err.Error() + "\n" + logs.String()
	for _, secret := range []string{"bob", "topsecret"} {
		if strings.Contains(combined, secret) {
			t.Fatalf("proxy credential leaked: %q", combined)
		}
	}
}

func TestProxyHandshakeTimeoutBudget(t *testing.T) {
	if got := proxyHandshakeTimeout("auto", &ssh.ClientConfig{Timeout: 20 * time.Second}); got != HandshakeTimeout {
		t.Fatalf("auto with 20s config timeout = %v, want %v", got, HandshakeTimeout)
	}
	if got := proxyHandshakeTimeout("auto", nil); got != HandshakeTimeout {
		t.Fatalf("auto with nil config = %v, want %v", got, HandshakeTimeout)
	}
	if got := proxyHandshakeTimeout("auto", &ssh.ClientConfig{Timeout: 2 * time.Second}); got != 2*time.Second {
		t.Fatalf("auto with 2s config timeout = %v, want 2s", got)
	}
	if got := proxyHandshakeTimeout("ssh", nil); got != ProxyHandshakeTimeout {
		t.Fatalf("ssh with nil config = %v, want %v", got, ProxyHandshakeTimeout)
	}
	if got := proxyHandshakeTimeout("ssh", &ssh.ClientConfig{Timeout: 20 * time.Second}); got != 20*time.Second {
		t.Fatalf("ssh with 20s config timeout = %v, want 20s", got)
	}
}

type preferenceCalls struct{ direct, tunnel int }

func countingDialers(working dialFunc, directErr, tunnelErr error) (*preferenceCalls, dialFunc, dialFunc) {
	calls := &preferenceCalls{}
	direct := func(ctx context.Context, address string) (net.Conn, error) {
		calls.direct++
		if directErr != nil {
			return nil, directErr
		}
		return working(ctx, address)
	}
	tunnel := func(ctx context.Context, address string) (net.Conn, error) {
		calls.tunnel++
		if tunnelErr != nil {
			return nil, tunnelErr
		}
		return working(ctx, address)
	}
	return calls, direct, tunnel
}

func preferenceDial(t *testing.T, mode string, direct, tunnel dialFunc) (*ssh.Client, error) {
	t.Helper()
	config, _ := sshFixture(t)
	return dial(context.Background(), "ssh.runta.com:22", mode, config, true, time.Second, direct, tunnel)
}

func TestHTTPSPreferredAfterDirectFailureAndExpires(t *testing.T) {
	resetHTTPSPreference(t)
	clock := time.Now()
	now = func() time.Time { return clock }
	config, working := sshFixture(t)
	calls, direct, tunnel := countingDialers(working, io.EOF, nil)
	run := func() {
		t.Helper()
		client, err := dial(context.Background(), "ssh.runta.com:22", "auto", config, true, time.Second, direct, tunnel)
		if err != nil {
			t.Fatal(err)
		}
		client.Close()
	}
	run()
	if calls.direct != 1 || calls.tunnel != 1 {
		t.Fatalf("first dial direct=%d tunnel=%d", calls.direct, calls.tunnel)
	}
	clock = clock.Add(httpsPreferredFor - time.Second)
	run()
	if calls.direct != 1 || calls.tunnel != 2 {
		t.Fatalf("preferred dial direct=%d tunnel=%d", calls.direct, calls.tunnel)
	}
	clock = clock.Add(2 * time.Second)
	run()
	if calls.direct != 2 || calls.tunnel != 3 {
		t.Fatalf("expired dial direct=%d tunnel=%d", calls.direct, calls.tunnel)
	}
	run()
	if calls.direct != 2 || calls.tunnel != 4 {
		t.Fatalf("renewed preference direct=%d tunnel=%d", calls.direct, calls.tunnel)
	}
}

func TestPreferredHTTPSFailureFallsBackToDirectAndClearsPreference(t *testing.T) {
	resetHTTPSPreference(t)
	config, working := sshFixture(t)
	failTunnel := false
	calls, direct, _ := countingDialers(working, nil, nil)
	tunnel := func(ctx context.Context, address string) (net.Conn, error) {
		calls.tunnel++
		if failTunnel {
			return nil, errors.New("tunnel down")
		}
		return working(ctx, address)
	}
	preferHTTPS("ssh.runta.com:22")
	failTunnel = true
	client, err := dial(context.Background(), "ssh.runta.com:22", "auto", config, true, time.Second, direct, tunnel)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	if calls.tunnel != 1 || calls.direct != 1 || httpsPreferred("ssh.runta.com:22") {
		t.Fatalf("tunnel=%d direct=%d preferred=%v", calls.tunnel, calls.direct, httpsPreferred("ssh.runta.com:22"))
	}
	client, err = dial(context.Background(), "ssh.runta.com:22", "auto", config, true, time.Second, direct, tunnel)
	if err != nil {
		t.Fatal(err)
	}
	client.Close()
	if calls.tunnel != 1 || calls.direct != 2 {
		t.Fatalf("direct should be first again: tunnel=%d direct=%d", calls.tunnel, calls.direct)
	}
}

func TestPreferredHTTPSAndDirectBothFailingReportsBoth(t *testing.T) {
	resetHTTPSPreference(t)
	_, direct, tunnel := countingDialers(nil, io.EOF, errors.New("tunnel down"))
	preferHTTPS("ssh.runta.com:22")
	client, err := preferenceDial(t, "auto", direct, tunnel)
	if client != nil || err == nil || !strings.Contains(err.Error(), "SSH connection failed") || !strings.Contains(err.Error(), "tunnel down") {
		t.Fatalf("client=%v err=%v", client, err)
	}
	if !httpsPreferred("ssh.runta.com:22") {
		t.Fatal("preference dropped although neither path worked")
	}
}

func TestSSHAndHTTPSModesIgnoreHTTPSPreference(t *testing.T) {
	for _, mode := range []string{"ssh", "https"} {
		t.Run(mode, func(t *testing.T) {
			resetHTTPSPreference(t)
			config, working := sshFixture(t)
			calls, direct, tunnel := countingDialers(working, io.EOF, nil)
			if mode == "https" {
				direct = func(context.Context, string) (net.Conn, error) {
					t.Error("direct dial in https mode")
					return nil, io.EOF
				}
			}
			if mode == "ssh" {
				if _, err := dial(context.Background(), "ssh.runta.com:22", mode, config, true, time.Second, direct, tunnel); err == nil {
					t.Fatal("expected direct failure")
				}
				if httpsPreferred("ssh.runta.com:22") || calls.tunnel != 0 {
					t.Fatalf("ssh mode recorded or used the tunnel: tunnel=%d", calls.tunnel)
				}
				calls, direct, tunnel = countingDialers(working, nil, nil)
				preferHTTPS("ssh.runta.com:22")
				client, err := dial(context.Background(), "ssh.runta.com:22", mode, config, true, time.Second, direct, tunnel)
				if err != nil {
					t.Fatal(err)
				}
				client.Close()
				if calls.direct != 1 || calls.tunnel != 0 {
					t.Fatalf("ssh mode consulted the preference: direct=%d tunnel=%d", calls.direct, calls.tunnel)
				}
				return
			}
			client, err := dial(context.Background(), "ssh.runta.com:22", mode, config, true, time.Second, direct, tunnel)
			if err != nil {
				t.Fatal(err)
			}
			client.Close()
			if httpsPreferred("ssh.runta.com:22") || calls.tunnel != 1 {
				t.Fatalf("https mode recorded a preference: tunnel=%d", calls.tunnel)
			}
		})
	}
}
