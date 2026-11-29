package sshpatch

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// slowConn delivers what the client writes after delay, in order, so each
// client→server step costs about delay: elapsed time counts round trips.
type slowConn struct {
	net.Conn
	delay time.Duration
	queue chan []byte
	once  sync.Once
}

func newSlowConn(c net.Conn, delay time.Duration) *slowConn {
	s := &slowConn{Conn: c, delay: delay, queue: make(chan []byte, 1024)}
	go func() {
		type item struct {
			due  time.Time
			data []byte
		}
		pending := make(chan item, 1024)
		go func() {
			for it := range pending {
				time.Sleep(time.Until(it.due))
				if _, err := c.Write(it.data); err != nil {
					return
				}
			}
		}()
		for data := range s.queue {
			pending <- item{time.Now().Add(delay), data}
		}
		close(pending)
	}()
	return s
}

func (s *slowConn) Write(p []byte) (int, error) {
	s.queue <- append([]byte(nil), p...)
	return len(p), nil
}

func (s *slowConn) Close() error {
	s.once.Do(func() { close(s.queue) })
	return s.Conn.Close()
}

// TestOneKeyLogsInWithoutProbes: with one public key, the client neither
// sends "none" first nor asks whether the key is acceptable before signing.
// After the key exchange that is two client→server steps (new keys plus
// service request, then the signed request), not four.
func TestOneKeyLogsInWithoutProbes(t *testing.T) {
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, _ := ssh.NewSignerFromKey(hostPriv)
	_, userPriv, _ := ed25519.GenerateKey(rand.Reader)
	userKey, _ := ssh.NewSignerFromKey(userPriv)

	var mu sync.Mutex
	var methods []string
	server := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			return nil, nil
		},
		AuthLogCallback: func(_ ssh.ConnMetadata, method string, _ error) {
			mu.Lock()
			methods = append(methods, method)
			mu.Unlock()
		},
	}
	server.AddHostKey(hostKey)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		c, err := listener.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		conn, channels, requests, err := ssh.NewServerConn(c, server)
		if err != nil {
			return
		}
		defer conn.Close()
		go ssh.DiscardRequests(requests)
		for ch := range channels {
			ch.Reject(ssh.Prohibited, "")
		}
	}()

	const delay = 200 * time.Millisecond
	raw, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	conn := newSlowConn(raw, delay)
	defer conn.Close()
	var keyed time.Time
	config := &ssh.ClientConfig{
		User: "fennec",
		Auth: []ssh.AuthMethod{ssh.PublicKeys(userKey)},
		HostKeyCallback: func(string, net.Addr, ssh.PublicKey) error {
			keyed = time.Now()
			return nil
		},
	}
	c, channels, requests, err := ssh.NewClientConn(conn, "test", config)
	if err != nil {
		t.Fatal(err)
	}
	ssh.NewClient(c, channels, requests).Close()
	elapsed := time.Since(keyed)

	mu.Lock()
	defer mu.Unlock()
	if len(methods) != 1 || methods[0] != "publickey" {
		t.Errorf("server saw auth requests %v, want only the signed publickey", methods)
	}
	// Two steps take 2×delay; the upstream client's four take 4×delay.
	if elapsed < 2*delay || elapsed >= 3*delay {
		t.Errorf("login after the key exchange took %v, want two steps of %v", elapsed, delay)
	}
}
