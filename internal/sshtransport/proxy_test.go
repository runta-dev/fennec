package sshtransport

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"FENNEC_SSH_PROXY",
		"HTTPS_PROXY", "https_proxy",
		"ALL_PROXY", "all_proxy",
		"NO_PROXY", "no_proxy",
		"FEN_SSH_TRANSPORT",
	} {
		t.Setenv(name, "")
	}
}

func startFakeSSHServer(t *testing.T) (string, ssh.PublicKey, *atomic.Int32) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{
		NoClientAuth:  true,
		ServerVersion: "SSH-2.0-russh_0.65.0",
	}
	serverCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var accepts atomic.Int32
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			accepts.Add(1)
			go func() {
				defer raw.Close()
				conn, chans, reqs, err := ssh.NewServerConn(raw, serverCfg)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for ch := range chans {
					ch.Reject(ssh.UnknownChannelType, "test")
				}
			}()
		}
	}()
	return ln.Addr().String(), signer.PublicKey(), &accepts
}

type fakeProxyOptions struct {
	backendAddr    string
	statusLine     string
	requireAuth    string
	coalesceBanner bool
	stallTarget    string
	closeTarget    string
}

type fakeProxy struct {
	addr         string
	mu           sync.Mutex
	targets      []string
	authHeaders  []string
	connectCount atomic.Int32
}

func startFakeConnectProxy(t *testing.T, opts fakeProxyOptions) *fakeProxy {
	t.Helper()
	if opts.statusLine == "" {
		opts.statusLine = "HTTP/1.1 200 Connection established"
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	fp := &fakeProxy{addr: ln.Addr().String()}
	go func() {
		for {
			clientConn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer clientConn.Close()
				br := bufio.NewReader(clientConn)
				req, err := http.ReadRequest(br)
				if err != nil {
					return
				}
				if req.Method != http.MethodConnect {
					_, _ = io.WriteString(clientConn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
					return
				}
				fp.connectCount.Add(1)
				fp.mu.Lock()
				fp.targets = append(fp.targets, req.Host)
				fp.authHeaders = append(fp.authHeaders, req.Header.Get("Proxy-Authorization"))
				fp.mu.Unlock()

				if opts.requireAuth != "" && req.Header.Get("Proxy-Authorization") != opts.requireAuth {
					_, _ = io.WriteString(clientConn, "HTTP/1.1 407 Proxy Authentication Required\r\nProxy-Authenticate: Basic realm=\"test\"\r\n\r\n")
					return
				}
				if !strings.HasPrefix(opts.statusLine, "HTTP/1.1 2") {
					_, _ = io.WriteString(clientConn, opts.statusLine+"\r\n\r\n")
					return
				}
				if opts.stallTarget != "" && req.Host == opts.stallTarget {
					if _, err := io.WriteString(clientConn, opts.statusLine+"\r\n\r\n"); err != nil {
						return
					}
					_, _ = io.Copy(io.Discard, br)
					return
				}
				if opts.closeTarget != "" && req.Host == opts.closeTarget {
					_, _ = io.WriteString(clientConn, opts.statusLine+"\r\n\r\n")
					return
				}
				backend, err := net.DialTimeout("tcp", opts.backendAddr, 5*time.Second)
				if err != nil {
					_, _ = io.WriteString(clientConn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer backend.Close()

				if opts.coalesceBanner {
					// Read the SSH server's banner and send it in the same write as
					// the 200 response header so the client's bufio.Reader buffers it.
					banner := make([]byte, 256)
					_ = backend.SetReadDeadline(time.Now().Add(2 * time.Second))
					n, err := backend.Read(banner)
					_ = backend.SetReadDeadline(time.Time{})
					if err != nil || n == 0 {
						return
					}
					combined := append([]byte(opts.statusLine+"\r\n\r\n"), banner[:n]...)
					if _, err := clientConn.Write(combined); err != nil {
						return
					}
				} else {
					if _, err := io.WriteString(clientConn, opts.statusLine+"\r\n\r\n"); err != nil {
						return
					}
				}

				var wg sync.WaitGroup
				wg.Add(2)
				go func() {
					defer wg.Done()
					_, _ = io.Copy(backend, br)
					if cw, ok := backend.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					}
				}()
				go func() {
					defer wg.Done()
					_, _ = io.Copy(clientConn, backend)
					if cw, ok := clientConn.(interface{ CloseWrite() error }); ok {
						_ = cw.CloseWrite()
					}
				}()
				wg.Wait()
			}()
		}
	}()
	return fp
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

func TestDialViaFennecSSHProxyPreservesBufferedBannerAndHostPin(t *testing.T) {
	clearProxyEnv(t)
	sshAddr, hostKey, accepts := startFakeSSHServer(t)
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t-pass"))
	proxy := startFakeConnectProxy(t, fakeProxyOptions{
		backendAddr:    sshAddr,
		requireAuth:    wantAuth,
		coalesceBanner: true,
	})

	t.Setenv("FENNEC_SSH_PROXY", "http://alice:s3cr3t-pass@"+proxy.addr)
	logs := captureLogs(t)

	cfg := &ssh.ClientConfig{
		User:            "runtime-1",
		HostKeyCallback: ssh.FixedHostKey(hostKey),
		Timeout:         20 * time.Second,
	}
	client, err := Dial(context.Background(), "ssh.runta.com:22", "auto", cfg, true)
	if err != nil {
		t.Fatalf("Dial via proxy failed: %v", err)
	}
	defer client.Close()

	if _, _, err := client.SendRequest("keepalive@test", true, nil); err != nil {
		t.Fatalf("keepalive over proxied SSH failed: %v", err)
	}
	if proxy.connectCount.Load() != 1 || accepts.Load() != 1 {
		t.Fatalf("expected 1 proxy connect and 1 ssh accept, got proxy=%d ssh=%d", proxy.connectCount.Load(), accepts.Load())
	}
	proxy.mu.Lock()
	target := proxy.targets[0]
	auth := proxy.authHeaders[0]
	proxy.mu.Unlock()
	if target != "ssh.runta.com:22" {
		t.Fatalf("unexpected CONNECT target: %q", target)
	}
	if auth != wantAuth {
		t.Fatalf("unexpected Proxy-Authorization header: %q", auth)
	}

	logOutput := logs.String()
	lines := strings.Split(strings.TrimSpace(logOutput), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], proxy.addr) {
		t.Fatalf("expected one proxy log line with %s, got: %q", proxy.addr, logOutput)
	}
	for _, secret := range []string{"alice", "s3cr3t-pass", base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t-pass"))} {
		if strings.Contains(logOutput, secret) {
			t.Fatalf("proxy credential leaked to log: %q", logOutput)
		}
	}

	// Host-key pin must remain enforced through the proxy.
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherSigner, err := ssh.NewSignerFromKey(otherPriv)
	if err != nil {
		t.Fatal(err)
	}
	badCfg := &ssh.ClientConfig{
		User:            "runtime-1",
		HostKeyCallback: ssh.FixedHostKey(otherSigner.PublicKey()),
		Timeout:         20 * time.Second,
	}
	if badClient, err := Dial(context.Background(), "ssh.runta.com:22", "auto", badCfg, true); err == nil {
		badClient.Close()
		t.Fatal("expected host-key mismatch to fail through proxy")
	}
}

func TestDialViaProxyRejectionsReturnClearErrorWithoutLeakingCredentials(t *testing.T) {
	for _, tc := range []struct {
		name       string
		statusLine string
		wantCode   int
	}{
		{"407", "HTTP/1.1 407 Proxy Authentication Required", 407},
		{"502", "HTTP/1.1 502 Bad Gateway", 502},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearProxyEnv(t)
			proxy := startFakeConnectProxy(t, fakeProxyOptions{statusLine: tc.statusLine})
			t.Setenv("FENNEC_SSH_PROXY", "http://bob:topsecret-pw@"+proxy.addr)
			logs := captureLogs(t)

			_, hostKey, _ := startFakeSSHServer(t)
			cfg := &ssh.ClientConfig{
				User:            "runtime-1",
				HostKeyCallback: ssh.FixedHostKey(hostKey),
				Timeout:         5 * time.Second,
			}
			client, err := Dial(context.Background(), "ssh.runta.com:22", "auto", cfg, true)
			if client != nil {
				client.Close()
			}
			if err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
			var proxyErr *ProxyError
			if !errors.As(err, &proxyErr) || proxyErr.StatusCode != tc.wantCode {
				t.Fatalf("expected ProxyError with status %d, got %T: %v", tc.wantCode, err, err)
			}
			if !strings.Contains(err.Error(), tc.name) || !strings.Contains(err.Error(), proxy.addr) {
				t.Fatalf("error missing status or proxy host:port: %v", err)
			}
			combined := err.Error() + "\n" + logs.String()
			for _, secret := range []string{"bob", "topsecret-pw", base64.StdEncoding.EncodeToString([]byte("bob:topsecret-pw"))} {
				if strings.Contains(combined, secret) {
					t.Fatalf("proxy credential leaked: %q", combined)
				}
			}
		})
	}
}

func TestDialDirectWhenNoProxyEnv(t *testing.T) {
	clearProxyEnv(t)
	sshAddr, hostKey, accepts := startFakeSSHServer(t)
	logs := captureLogs(t)

	cfg := &ssh.ClientConfig{
		User:            "runtime-1",
		HostKeyCallback: ssh.FixedHostKey(hostKey),
		Timeout:         5 * time.Second,
	}
	client, err := Dial(context.Background(), sshAddr, "auto", cfg, true)
	if err != nil {
		t.Fatalf("direct Dial failed: %v", err)
	}
	defer client.Close()

	if accepts.Load() != 1 {
		t.Fatalf("expected 1 direct accept, got %d", accepts.Load())
	}
	if logs.Len() != 0 {
		t.Fatalf("unexpected proxy log on direct dial: %q", logs.String())
	}
}

func TestStandardProxyEnvPrecedenceAndNoProxy(t *testing.T) {
	t.Run("HTTPS_PROXY and ALL_PROXY live dial", func(t *testing.T) {
		for _, envName := range []string{"HTTPS_PROXY", "https_proxy", "ALL_PROXY"} {
			t.Run(envName, func(t *testing.T) {
				clearProxyEnv(t)
				sshAddr, hostKey, _ := startFakeSSHServer(t)
				proxy := startFakeConnectProxy(t, fakeProxyOptions{backendAddr: sshAddr})
				t.Setenv(envName, "http://"+proxy.addr)

				cfg := &ssh.ClientConfig{
					User:            "runtime-1",
					HostKeyCallback: ssh.FixedHostKey(hostKey),
					Timeout:         5 * time.Second,
				}
				client, err := Dial(context.Background(), "ssh.runta.com:22", "auto", cfg, true)
				if err != nil {
					t.Fatalf("Dial via %s failed: %v", envName, err)
				}
				client.Close()
				if proxy.connectCount.Load() != 1 {
					t.Fatalf("expected proxy connect via %s, got %d", envName, proxy.connectCount.Load())
				}
			})
		}
	})

	t.Run("NO_PROXY honored", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			address   string
			noProxy   string
			wantProxy bool
		}{
			{"exact host", "ssh.runta.com:22", "ssh.runta.com", false},
			{"domain suffix", "ssh.runta.com:22", "runta.com", false},
			{"leading dot suffix", "ssh.runta.com:22", ".runta.com", false},
			{"host and matching port", "ssh.runta.com:22", "ssh.runta.com:22", false},
			{"host and different port", "ssh.runta.com:22", "ssh.runta.com:2222", true},
			{"wildcard", "ssh.runta.com:22", "*", false},
			{"cidr", "10.2.3.4:22", "10.0.0.0/8", false},
			{"unrelated host", "ssh.runta.com:22", "example.com,notrunta.com", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env := map[string]string{
					"HTTPS_PROXY": "http://127.0.0.1:8080",
					"NO_PROXY":    tc.noProxy,
				}
				u, err := resolveProxy(tc.address, func(k string) string { return env[k] })
				if err != nil {
					t.Fatal(err)
				}
				if (u != nil) != tc.wantProxy {
					t.Fatalf("resolveProxy(%q, NO_PROXY=%q) = %v, wantProxy=%v", tc.address, tc.noProxy, u, tc.wantProxy)
				}
			})
		}
	})

	t.Run("NO_PROXY bypasses proxy on live dial", func(t *testing.T) {
		clearProxyEnv(t)
		sshAddr, hostKey, accepts := startFakeSSHServer(t)
		proxy := startFakeConnectProxy(t, fakeProxyOptions{statusLine: "HTTP/1.1 502 Bad Gateway"})
		t.Setenv("HTTPS_PROXY", "http://"+proxy.addr)
		t.Setenv("NO_PROXY", "127.0.0.1")

		cfg := &ssh.ClientConfig{
			User:            "runtime-1",
			HostKeyCallback: ssh.FixedHostKey(hostKey),
			Timeout:         5 * time.Second,
		}
		client, err := Dial(context.Background(), sshAddr, "auto", cfg, true)
		if err != nil {
			t.Fatalf("expected direct dial when NO_PROXY matches, got: %v", err)
		}
		client.Close()
		if proxy.connectCount.Load() != 0 || accepts.Load() != 1 {
			t.Fatalf("expected 0 proxy connects and 1 direct accept, got proxy=%d direct=%d", proxy.connectCount.Load(), accepts.Load())
		}
	})

	t.Run("FENNEC_SSH_PROXY precedence and validation", func(t *testing.T) {
		env := map[string]string{
			"FENNEC_SSH_PROXY": "http://127.0.0.1:9001",
			"HTTPS_PROXY":      "http://127.0.0.1:9002",
			"ALL_PROXY":        "http://127.0.0.1:9003",
		}
		u, err := resolveProxy("ssh.runta.com:22", func(k string) string { return env[k] })
		if err != nil || ProxyHostPort(u) != "127.0.0.1:9001" {
			t.Fatalf("expected FENNEC_SSH_PROXY precedence, got %v err=%v", u, err)
		}

		// Unsupported explicit scheme returns error without leaking credentials.
		badEnv := map[string]string{"FENNEC_SSH_PROXY": "socks5://user:hiddenpw@127.0.0.1:1080"}
		if _, err := resolveProxy("ssh.runta.com:22", func(k string) string { return badEnv[k] }); err == nil || strings.Contains(err.Error(), "hiddenpw") {
			t.Fatalf("expected sanitized error for socks5 FENNEC_SSH_PROXY, got %v", err)
		}

		// Ambient non-HTTP ALL_PROXY is safely ignored.
		socksEnv := map[string]string{"ALL_PROXY": "socks5://127.0.0.1:1080"}
		if u, err := resolveProxy("ssh.runta.com:22", func(k string) string { return socksEnv[k] }); err != nil || u != nil {
			t.Fatalf("expected ambient socks5 ALL_PROXY to be ignored, got %v err=%v", u, err)
		}
	})
}

func startFakeWebSocketSSHServer(t *testing.T) (wsURL, hostPort string, hostKey ssh.PublicKey, accepts *atomic.Int32) {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	serverCfg := &ssh.ServerConfig{
		NoClientAuth:  true,
		ServerVersion: "SSH-2.0-russh_0.65.0",
	}
	serverCfg.AddHostKey(signer)
	upgrader := websocket.Upgrader{Subprotocols: []string{"fen-ssh-v1"}}
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer socket.Close()
		count.Add(1)
		wsConn := &webSocketConn{Conn: socket.UnderlyingConn(), socket: socket}
		conn, chans, reqs, err := ssh.NewServerConn(wsConn, serverCfg)
		if err != nil {
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(reqs)
		for ch := range chans {
			ch.Reject(ssh.UnknownChannelType, "test")
		}
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return "ws" + strings.TrimPrefix(srv.URL, "http"), u.Host, signer.PublicKey(), &count
}

func TestHTTPSModeUsesFennecSSHProxyAndHonorsNoProxy(t *testing.T) {
	t.Run("FENNEC_SSH_PROXY routes https websocket dial with credentials redacted", func(t *testing.T) {
		clearProxyEnv(t)
		wsURL, wsAddr, hostKey, wsAccepts := startFakeWebSocketSSHServer(t)
		wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:ws-s3cr3t"))
		proxy := startFakeConnectProxy(t, fakeProxyOptions{
			backendAddr: wsAddr,
			requireAuth: wantAuth,
		})
		t.Setenv("FENNEC_SSH_PROXY", "http://alice:ws-s3cr3t@"+proxy.addr)
		t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
		logs := captureLogs(t)

		cfg := &ssh.ClientConfig{
			User:            "runtime-1",
			HostKeyCallback: ssh.FixedHostKey(hostKey),
		}
		client, err := dialResolved(context.Background(), "ssh.runta.com:22", "https", cfg, true, func(string) string { return wsURL }, dialTCP, dialWebSocket)
		if err != nil {
			t.Fatalf("https dial via FENNEC_SSH_PROXY failed: %v", err)
		}
		defer client.Close()

		if _, _, err := client.SendRequest("keepalive@test", true, nil); err != nil {
			t.Fatalf("keepalive over proxied websocket failed: %v", err)
		}
		if proxy.connectCount.Load() != 1 || wsAccepts.Load() != 1 {
			t.Fatalf("expected 1 proxy connect and 1 ws accept, got proxy=%d ws=%d", proxy.connectCount.Load(), wsAccepts.Load())
		}
		proxy.mu.Lock()
		target := proxy.targets[0]
		auth := proxy.authHeaders[0]
		proxy.mu.Unlock()
		if target != wsAddr {
			t.Fatalf("unexpected CONNECT target: %q, want %q", target, wsAddr)
		}
		if auth != wantAuth {
			t.Fatalf("unexpected Proxy-Authorization header: %q", auth)
		}
		logOutput := logs.String()
		for _, secret := range []string{"alice", "ws-s3cr3t", base64.StdEncoding.EncodeToString([]byte("alice:ws-s3cr3t"))} {
			if strings.Contains(logOutput, secret) {
				t.Fatalf("proxy credential leaked to log: %q", logOutput)
			}
		}
	})

	t.Run("NO_PROXY bypasses FENNEC_SSH_PROXY in https mode", func(t *testing.T) {
		clearProxyEnv(t)
		wsURL, _, hostKey, wsAccepts := startFakeWebSocketSSHServer(t)
		proxy := startFakeConnectProxy(t, fakeProxyOptions{statusLine: "HTTP/1.1 502 Bad Gateway"})
		t.Setenv("FENNEC_SSH_PROXY", "http://alice:ws-s3cr3t@"+proxy.addr)
		t.Setenv("NO_PROXY", "127.0.0.1")

		cfg := &ssh.ClientConfig{
			User:            "runtime-1",
			HostKeyCallback: ssh.FixedHostKey(hostKey),
		}
		client, err := dialResolved(context.Background(), "ssh.runta.com:22", "https", cfg, true, func(string) string { return wsURL }, dialTCP, dialWebSocket)
		if err != nil {
			t.Fatalf("expected NO_PROXY to bypass FENNEC_SSH_PROXY in https mode, got: %v", err)
		}
		defer client.Close()

		if _, _, err := client.SendRequest("keepalive@test", true, nil); err != nil {
			t.Fatalf("keepalive over direct websocket failed: %v", err)
		}
		if proxy.connectCount.Load() != 0 || wsAccepts.Load() != 1 {
			t.Fatalf("expected 0 proxy connects and 1 ws accept, got proxy=%d ws=%d", proxy.connectCount.Load(), wsAccepts.Load())
		}
	})

	t.Run("webSocketProxy precedence and NO_PROXY rules", func(t *testing.T) {
		req, err := http.NewRequest(http.MethodGet, "https://runfennec.com/connect/ssh", nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			name      string
			env       map[string]string
			wantProxy string
			wantErr   bool
		}{
			{"FENNEC_SSH_PROXY precedence", map[string]string{"FENNEC_SSH_PROXY": "http://127.0.0.1:9001", "HTTPS_PROXY": "http://127.0.0.1:9002", "ALL_PROXY": "http://127.0.0.1:9003"}, "127.0.0.1:9001", false},
			{"HTTPS_PROXY beats ALL_PROXY", map[string]string{"HTTPS_PROXY": "http://127.0.0.1:9002", "ALL_PROXY": "http://127.0.0.1:9003"}, "127.0.0.1:9002", false},
			{"ALL_PROXY fallback", map[string]string{"ALL_PROXY": "http://127.0.0.1:9003"}, "127.0.0.1:9003", false},
			{"NO_PROXY host bypasses FENNEC_SSH_PROXY", map[string]string{"FENNEC_SSH_PROXY": "http://127.0.0.1:9001", "NO_PROXY": "runfennec.com"}, "", false},
			{"NO_PROXY default port 443", map[string]string{"FENNEC_SSH_PROXY": "http://127.0.0.1:9001", "NO_PROXY": "runfennec.com:443"}, "", false},
			{"NO_PROXY different port keeps proxy", map[string]string{"FENNEC_SSH_PROXY": "http://127.0.0.1:9001", "NO_PROXY": "runfennec.com:8443"}, "127.0.0.1:9001", false},
			{"invalid FENNEC_SSH_PROXY sanitized", map[string]string{"FENNEC_SSH_PROXY": "socks5://user:hiddenpw@127.0.0.1:1080"}, "", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				u, err := webSocketProxyWithEnv(req, func(k string) string { return tc.env[k] })
				if tc.wantErr {
					if err == nil || strings.Contains(err.Error(), "hiddenpw") {
						t.Fatalf("expected sanitized error, got u=%v err=%v", u, err)
					}
					return
				}
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got := ProxyHostPort(u); got != tc.wantProxy {
					t.Fatalf("proxy=%q, want %q", got, tc.wantProxy)
				}
			})
		}
	})
}
