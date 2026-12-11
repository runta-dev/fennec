package fenbaselink

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fennec/fenbase"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestSSHURIRedactAndDefaultName(t *testing.T) {
	home := isolate(t)
	raw := "fennec://owner:super-secret-password@127.0.0.1:7443/demo?ssh=fenbase@01a215a7-9396-70a3-ba79-b249287951d2.ssh.runta.xyz"
	if got := Redact(raw); got != "fennec://owner@127.0.0.1:7443/demo?ssh=fenbase@01a215a7-9396-70a3-ba79-b249287951d2.ssh.runta.xyz" {
		t.Fatalf("Redact = %q", got)
	}
	if got := DefaultName(raw); got != "demo@01a215a7-9396-70a3-ba79-b249287951d2" {
		t.Fatalf("DefaultName = %q", got)
	}
	saved, err := Login(home, raw, "", false, "runta")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if saved.Name != "demo@01a215a7-9396-70a3-ba79-b249287951d2" || strings.Contains(saved.Server, "super-secret-password") {
		t.Fatalf("saved = %+v", saved)
	}
	resolved, err := ResolveCurrent(home)
	if err != nil {
		t.Fatalf("ResolveCurrent: %v", err)
	}
	if !strings.Contains(resolved.URI, "super-secret-password") || !strings.Contains(resolved.URI, "?ssh=fenbase@01a215a7-9396-70a3-ba79-b249287951d2.ssh.runta.xyz") {
		t.Fatalf("resolved URI = %q", resolved.URI)
	}
	if resolved.Home != home {
		t.Fatalf("resolved Home = %q, want %q", resolved.Home, home)
	}
}

func TestRuntaAPIEndpointForSSHHost(t *testing.T) {
	cases := map[string]string{
		"ssh.runta.com": "https://api.runta.com",
		"ssh.runta.xyz": "https://api.runta.xyz",
		"ssh.runta.me":  "https://api.runta.me",
		"ssh.custom.io": "https://api.custom.io",
	}
	for host, want := range cases {
		got, ok := runtaAPIEndpointForSSHHost("", host)
		if !ok || got != want {
			t.Fatalf("runtaAPIEndpointForSSHHost(%q) = (%q, %t), want (%q, true)", host, got, ok, want)
		}
	}
	rtID, gwHost, api, ok := parseRuntaGatewayHost("", "01a215a7-9396-70a3-ba79-b249287951d2.ssh.runta.xyz")
	if !ok || rtID != "01a215a7-9396-70a3-ba79-b249287951d2" || gwHost != "ssh.runta.xyz" || api != "https://api.runta.xyz" {
		t.Fatalf("parseRuntaGatewayHost = (%q, %q, %q, %t)", rtID, gwHost, api, ok)
	}
}

// startTestSSHGateway starts an in-process SSH server that accepts public-key
// auth and handles direct-tcpip channels, mimicking Runta's SSH gateway.
func startTestSSHGateway(t *testing.T) (addr string, clientCfg *ssh.ClientConfig, closeAll func()) {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}

	serverCfg := &ssh.ServerConfig{
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			return &ssh.Permissions{}, nil
		},
	}
	serverCfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var mu sync.Mutex
	conns := map[net.Conn]struct{}{}
	track := func(c net.Conn) {
		mu.Lock()
		conns[c] = struct{}{}
		mu.Unlock()
	}
	untrack := func(c net.Conn) {
		mu.Lock()
		delete(conns, c)
		mu.Unlock()
	}
	closeAll = func() {
		mu.Lock()
		for c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
	}

	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			track(raw)
			go func(c net.Conn) {
				defer func() {
					untrack(c)
					_ = c.Close()
				}()
				_, chans, reqs, err := ssh.NewServerConn(c, serverCfg)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "direct-tcpip" {
						_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					var payload struct {
						DestHost string
						DestPort uint32
						OrigHost string
						OrigPort uint32
					}
					if err := ssh.Unmarshal(newChan.ExtraData(), &payload); err != nil {
						_ = newChan.Reject(ssh.ConnectionFailed, "bad payload")
						continue
					}
					targetAddr := net.JoinHostPort(payload.DestHost, itoa(int(payload.DestPort)))
					upstream, err := net.DialTimeout("tcp", targetAddr, 5*time.Second)
					if err != nil {
						_ = newChan.Reject(ssh.ConnectionFailed, err.Error())
						continue
					}
					ch, requests, err := newChan.Accept()
					if err != nil {
						_ = upstream.Close()
						continue
					}
					go ssh.DiscardRequests(requests)
					go func() {
						defer ch.Close()
						defer upstream.Close()
						_, _ = io.Copy(upstream, ch)
					}()
					go func() {
						defer ch.Close()
						defer upstream.Close()
						_, _ = io.Copy(ch, upstream)
					}()
				}
			}(raw)
		}
	}()

	return ln.Addr().String(), &ssh.ClientConfig{
		User:            "rt-test-1",
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(clientSigner)},
		HostKeyCallback: ssh.FixedHostKey(hostSigner.PublicKey()),
		Timeout:         5 * time.Second,
	}, closeAll
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestLinkConnectAndReconnectViaSSHGateway(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "fenbase")
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		t.Fatal(err)
	}
	const password = "ssh-gateway-test-password"
	if err := fenbase.Init(dataDir, "owner", password); err != nil {
		t.Fatal(err)
	}
	store, err := fenbase.OpenStore(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := fenbase.Config{
		Listen:           "127.0.0.1:0",
		InsecureLoopback: true,
		HBA:              []fenbase.HBARule{{CIDR: "127.0.0.0/8", User: "*", Workspace: "*", Method: "scram-sha-256"}},
	}
	srv := fenbase.NewServer(store, cfg)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	srv.Start(ctx)
	t.Cleanup(srv.Close)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	httpSrv := &http.Server{Handler: srv.Handler()}
	go httpSrv.Serve(ln)
	t.Cleanup(func() { _ = httpSrv.Close() })

	gwAddr, sshCfg, dropGateways := startTestSSHGateway(t)

	var dials atomic.Int32
	uri := "fennec://owner:" + password + "@" + ln.Addr().String() + "/?ssh=fenbase@rt-test-1.ssh.runta.xyz"
	link, err := New(Settings{
		URI: uri,
		DialSSH: func(ctx context.Context, gw fenbase.SSHGateway) (*ssh.Client, error) {
			if gw.User != "fenbase" || gw.Host != "rt-test-1.ssh.runta.xyz" {
				t.Errorf("unexpected gateway %+v", gw)
			}
			dials.Add(1)
			return ssh.Dial("tcp", gwAddr, sshCfg)
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	link.Start(ctx)
	defer link.Close()

	callCtx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if err := link.Call(callCtx, "workspace.create", "", map[string]string{"name": "demo"}, nil); err != nil {
		t.Fatalf("workspace.create via SSH gateway: %v", err)
	}
	var listed []struct {
		Name string `json:"name"`
	}
	if err := link.Call(callCtx, "workspace.list", "", nil, &listed); err != nil {
		t.Fatalf("workspace.list via SSH gateway: %v", err)
	}
	if len(listed) != 1 || listed[0].Name != "demo" {
		t.Fatalf("workspaces = %+v", listed)
	}

	// Simulate SSH gateway disconnect and verify automatic reconnect!
	dropGateways()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if dials.Load() >= 2 {
			if err := link.Call(callCtx, "workspace.list", "", nil, &listed); err == nil {
				return
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("did not reconnect via SSH gateway (dials=%d)", dials.Load())
}
