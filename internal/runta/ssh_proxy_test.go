package runta

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func startTestSSHAndConnectProxy(t *testing.T) (proxyAddr string, hostKey ssh.PublicKey, proxyHits *atomic.Int32) {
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
		PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	serverCfg.AddHostKey(signer)
	sshLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sshLn.Close() })
	go func() {
		for {
			raw, err := sshLn.Accept()
			if err != nil {
				return
			}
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

	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proxyLn.Close() })
	var hits atomic.Int32
	go func() {
		for {
			clientConn, err := proxyLn.Accept()
			if err != nil {
				return
			}
			go func() {
				defer clientConn.Close()
				br := bufio.NewReader(clientConn)
				req, err := http.ReadRequest(br)
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				hits.Add(1)
				backend, err := net.DialTimeout("tcp", sshLn.Addr().String(), 5*time.Second)
				if err != nil {
					_, _ = io.WriteString(clientConn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				defer backend.Close()
				_, _ = io.WriteString(clientConn, "HTTP/1.1 200 Connection established\r\n\r\n")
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
	return proxyLn.Addr().String(), signer.PublicKey(), &hits
}

func TestPreparedAndSpeculativeSSHUseConnectProxy(t *testing.T) {
	proxyAddr, hostKey, hits := startTestSSHAndConnectProxy(t)
	t.Setenv("FENNEC_SSH_PROXY", "http://"+proxyAddr)
	t.Setenv("FEN_SSH_TRANSPORT", "")

	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}
	prepared := &SSHConnectionConfig{
		Address:   "ssh.runta.com:22",
		HostKey:   hostKey,
		ClientKey: clientSigner.PublicKey(),
		NoDelay:   true,
		Config: &ssh.ClientConfig{
			User:            "runtime-1",
			Auth:            []ssh.AuthMethod{ssh.PublicKeys(clientSigner)},
			HostKeyCallback: ssh.FixedHostKey(hostKey),
			Timeout:         20 * time.Second,
		},
	}

	// Prepared (non-speculative) dial path.
	client, err := connectPreparedSSH(context.Background(), nil, func(context.Context) (*SSHConnectionConfig, error) {
		return prepared, nil
	}, dialPreparedSSH)
	if err != nil {
		t.Fatalf("prepared SSH over proxy failed: %v", err)
	}
	client.Close()

	// Speculative (cached) dial path.
	specClient, err := connectPreparedSSH(context.Background(), prepared, func(context.Context) (*SSHConnectionConfig, error) {
		return prepared, nil
	}, dialPreparedSSH)
	if err != nil {
		t.Fatalf("speculative SSH over proxy failed: %v", err)
	}
	specClient.Close()

	if hits.Load() != 2 {
		t.Fatalf("expected 2 proxy connects (prepared + speculative), got %d", hits.Load())
	}
}

func TestProxySSHStdioRelaysThroughConnectProxyAndFailsClosed(t *testing.T) {
	proxyAddr, hostKey, hits := startTestSSHAndConnectProxy(t)
	t.Setenv("FENNEC_SSH_PROXY", "http://"+proxyAddr)

	// Fail closed on disallowed destination or missing allow function.
	allowRunta := func(host, port string) bool { return host == "ssh.runta.com" && port == "22" }
	if err := ProxySSHStdio(context.Background(), "evil.example.com", "22", allowRunta, true, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("expected disallowed host to be rejected")
	}
	if err := ProxySSHStdio(context.Background(), "ssh.runta.com", "22", nil, true, strings.NewReader(""), io.Discard); err == nil {
		t.Fatal("expected nil allow policy to reject target")
	}

	clientSide, proxySide := net.Pipe()
	defer clientSide.Close()
	defer proxySide.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- ProxySSHStdio(ctx, "ssh.runta.com", "22", allowRunta, true, proxySide, proxySide)
	}()

	sshConn, chans, reqs, err := ssh.NewClientConn(clientSide, "ssh.runta.com:22", &ssh.ClientConfig{
		User:            "runtime-1",
		HostKeyCallback: ssh.FixedHostKey(hostKey),
		Timeout:         10 * time.Second,
	})
	if err != nil {
		t.Fatalf("SSH handshake over ProxySSHStdio failed: %v", err)
	}
	client := ssh.NewClient(sshConn, chans, reqs)
	if _, _, err := client.SendRequest("keepalive@test", true, nil); err != nil {
		t.Fatalf("keepalive over ProxySSHStdio failed: %v", err)
	}
	client.Close()
	clientSide.Close()
	proxySide.Close()
	cancel()

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ProxySSHStdio did not exit after close")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 proxy connect, got %d", hits.Load())
	}
}
