package localssh

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	glider "github.com/gliderlabs/ssh"
	gossh "golang.org/x/crypto/ssh"
)

func TestMacRelayWaitsThroughDaemonRestartWithoutDuplicateExecution(t *testing.T) {
	downtime := 12 * time.Second
	if testing.Short() {
		downtime = 150 * time.Millisecond
		prevGrace, prevProbe, prevAttempts, prevBackoff := relayReconnectGrace, relayReconnectProbe, relayDialAttempts, relayDialBackoff
		relayReconnectGrace, relayReconnectProbe, relayDialAttempts, relayDialBackoff = 5*time.Second, 20*time.Millisecond, 2, 5*time.Millisecond
		t.Cleanup(func() {
			relayReconnectGrace, relayReconnectProbe, relayDialAttempts, relayDialBackoff = prevGrace, prevProbe, prevAttempts, prevBackoff
		})
	}

	macKey := newSigner(t)
	identity := newSigner(t)
	relayKey := newSigner(t)
	allowed := identity.PublicKey().Marshal()

	var execMu sync.Mutex
	executions := map[string]int{}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &glider.Server{
		PublicKeyHandler: func(_ glider.Context, key glider.PublicKey) bool {
			return bytes.Equal(key.Marshal(), allowed)
		},
		Handler: func(session glider.Session) {
			command := session.RawCommand()
			execMu.Lock()
			executions[command]++
			execMu.Unlock()
			io.WriteString(session, "ran "+command+"\n")
			session.Exit(0)
		},
	}
	server.AddHostKey(macKey)
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })

	var connMu sync.Mutex
	var activeConns []net.Conn
	var daemonUp atomic.Bool
	daemonUp.Store(true)

	options := MacRelayOptions{
		HostKey:    relayKey,
		Identity:   identity,
		MacHostKey: macKey.PublicKey(),
		Dial: func(ctx context.Context) (net.Conn, error) {
			if !daemonUp.Load() {
				return nil, syscall.ECONNREFUSED
			}
			var dialer net.Dialer
			conn, err := dialer.DialContext(ctx, "tcp", listener.Addr().String())
			if err != nil {
				return nil, err
			}
			connMu.Lock()
			if !daemonUp.Load() {
				connMu.Unlock()
				conn.Close()
				return nil, syscall.ECONNREFUSED
			}
			activeConns = append(activeConns, conn)
			connMu.Unlock()
			return conn, nil
		},
	}

	local, relay := socketPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { RunMacRelay(ctx, relay, options); close(done) }()
	connection, channels, requests, err := gossh.NewClientConn(local, "relay", &gossh.ClientConfig{
		User:            "fennec",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(identity)},
		HostKeyCallback: gossh.FixedHostKey(relayKey.PublicKey()),
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	client := gossh.NewClient(connection, channels, requests)
	t.Cleanup(func() { client.Close(); cancel(); <-done })

	// Warm command establishes reached state and fills the session pool.
	if out, stderr, err := run(t, client, "before-restart", ""); err != nil || out != "ran before-restart\n" {
		t.Fatalf("warm command failed: out=%q stderr=%q err=%v", out, stderr, err)
	}

	// Simulate Mac daemon upgrade restart: drop all live upstream connections
	// and keep the daemon unavailable for downtime (12s in normal runs).
	daemonUp.Store(false)
	connMu.Lock()
	for _, conn := range activeConns {
		conn.Close()
	}
	activeConns = nil
	connMu.Unlock()

	go func() {
		time.Sleep(downtime)
		daemonUp.Store(true)
	}()

	// Dispatch multiple commands during the restart window (exercises primary
	// and secondary lanes sharing reconnect state).
	commands := []string{"during-restart-1", "during-restart-2", "during-restart-3"}
	var wg sync.WaitGroup
	errs := make(chan error, len(commands))
	for _, cmd := range commands {
		wg.Add(1)
		go func(cmd string) {
			defer wg.Done()
			out, stderr, err := run(t, client, cmd, "")
			if err != nil {
				errs <- fmt.Errorf("%s failed: %w (stderr=%q)", cmd, err, stderr)
				return
			}
			if want := "ran " + cmd + "\n"; out != want {
				errs <- fmt.Errorf("%s output=%q want %q", cmd, out, want)
			}
		}(cmd)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	execMu.Lock()
	defer execMu.Unlock()
	for _, cmd := range append([]string{"before-restart"}, commands...) {
		if got := executions[cmd]; got != 1 {
			t.Fatalf("command %q executed %d times, want 1", cmd, got)
		}
	}
}

func TestMacRelayDiscardsDeadPooledChannelsAfterRestart(t *testing.T) {
	prevGrace, prevProbe := relayReconnectGrace, relayReconnectProbe
	relayReconnectGrace, relayReconnectProbe = 5*time.Second, 10*time.Millisecond
	t.Cleanup(func() {
		relayReconnectGrace, relayReconnectProbe = prevGrace, prevProbe
	})

	h := newMacServer(t, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &macUpstream{ctx: ctx, options: h.options(), pool: make(chan pooledSession, relayPoolSize), reached: &atomic.Bool{}}
	defer u.close()

	first, err := u.connect()
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(u.pool) < relayPoolSize {
		if time.Now().After(deadline) {
			t.Fatal("pool did not fill")
		}
		time.Sleep(time.Millisecond)
	}
	// Close the underlying connection; watch closes clientEnded and invalidates.
	u.mu.Lock()
	ended := u.clientEnded
	u.mu.Unlock()
	first.Close()
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Fatal("closed connection was not observed by watch")
	}
	assertRecoveredRelaySession(t, u)
}

func TestMacRelayDiscardsDeadPooledChannelsBeforeWatcherRuns(t *testing.T) {
	server := newMacServer(t, 0)
	upstream := &macUpstream{ctx: t.Context(), options: server.options(), pool: make(chan pooledSession, relayPoolSize), reached: &atomic.Bool{}}
	defer upstream.close()
	first, err := upstream.dial()
	if err != nil {
		t.Fatal(err)
	}
	upstream.client = first
	upstream.clientEnded = make(chan struct{})
	upstream.fill(first)
	if len(upstream.pool) != relayPoolSize {
		t.Fatal("pool did not fill")
	}
	first.Close()
	first.Wait()
	assertRecoveredRelaySession(t, upstream)
}

func assertRecoveredRelaySession(t *testing.T, upstream *macUpstream) {
	t.Helper()
	channel, requests, err := upstream.session()
	if err != nil {
		t.Fatalf("session after dead pool failed: %v", err)
	}
	defer channel.Close()
	go gossh.DiscardRequests(requests)
	ok, err := channel.SendRequest("exec", true, gossh.Marshal(struct{ Command string }{"after-dead-pool"}))
	if err != nil || !ok {
		t.Fatalf("exec on recovered session failed: ok=%v err=%v", ok, err)
	}
	out, err := io.ReadAll(channel)
	if err != nil || string(out) != "ran after-dead-pool\n" {
		t.Fatalf("output=%q err=%v", string(out), err)
	}
}
