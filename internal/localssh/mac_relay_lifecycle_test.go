package localssh

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

func awaitRelayExit(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled relay is still serving its SSH connection")
	}
}

func TestMacRelayCancellationClosesConnection(t *testing.T) {
	for _, phase := range []string{"handshake", "dial", "idle", "command"} {
		t.Run(phase, func(t *testing.T) {
			h := newMacServer(t, 0)
			local, relay := socketPair(t)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			options := h.options()
			if phase == "dial" {
				options.Dial = func(ctx context.Context) (net.Conn, error) {
					<-ctx.Done()
					return nil, ctx.Err()
				}
			}
			go func() { RunMacRelay(ctx, relay, options); close(done) }()
			t.Cleanup(func() { cancel(); local.Close(); relay.Close(); awaitRelayExit(t, done) })
			if phase != "handshake" {
				connection, channels, requests, err := gossh.NewClientConn(local, "relay", &gossh.ClientConfig{
					User: "fennec", Auth: []gossh.AuthMethod{gossh.PublicKeys(h.identity)},
					HostKeyCallback: gossh.FixedHostKey(h.relayKey.PublicKey()),
				})
				if err != nil {
					t.Fatal(err)
				}
				client := gossh.NewClient(connection, channels, requests)
				t.Cleanup(func() { client.Close() })
				if phase == "command" {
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
				if phase == "idle" {
					if _, _, err := run(t, client, "true", ""); err != nil {
						t.Fatal(err)
					}
				}
				clientDone := make(chan struct{})
				go func() { client.Wait(); close(clientDone) }()
				cancel()
				awaitRelayExit(t, clientDone)
			} else {
				cancel()
			}
			awaitRelayExit(t, done)
		})
	}
}

func TestMacRelayRecoversAfterMacReturns(t *testing.T) {
	h := newMacServer(t, 0)
	options := h.options()
	dial := options.Dial
	var online atomic.Bool
	options.Dial = func(ctx context.Context) (net.Conn, error) {
		if !online.Load() {
			return nil, errors.New("connection refused")
		}
		return dial(ctx)
	}
	client := h.client(t, options)
	if _, _, err := run(t, client, "true", ""); err == nil {
		t.Fatal("offline command succeeded")
	}
	online.Store(true)
	if out, _, err := run(t, client, "after reconnect", ""); err != nil || out != "ran after reconnect\n" {
		t.Fatal(out, err)
	}
}

func TestMacRelayReplacesDisconnectedUpstream(t *testing.T) {
	h := newMacServer(t, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &macUpstream{ctx: ctx, options: h.options(), pool: make(chan pooledSession, relayPoolSize)}
	defer u.close()
	first, err := u.connect()
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(condition func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !condition() {
			if time.Now().After(deadline) {
				t.Fatal("upstream did not settle")
			}
			time.Sleep(time.Millisecond)
		}
	}
	waitFor(func() bool { return len(u.pool) == relayPoolSize })
	first.Close()
	waitFor(func() bool { u.mu.Lock(); defer u.mu.Unlock(); return u.client == nil })
	// Old pooled channels still exist. The next session must discard them
	// and use a new authenticated connection, not inherit their closed state.
	channel, requests, err := u.session()
	if err != nil {
		t.Fatal(err)
	}
	defer channel.Close()
	go gossh.DiscardRequests(requests)
	ok, err := channel.SendRequest("exec", true, gossh.Marshal(struct{ Command string }{"after disconnect"}))
	if err != nil || !ok {
		t.Fatal("command on recovered connection", ok, err)
	}
	output, err := io.ReadAll(channel)
	if err != nil || string(output) != "ran after disconnect\n" {
		t.Fatal(string(output), err)
	}
}

func TestRelayStdioCloseUnblocksRead(t *testing.T) {
	input, writer := io.Pipe()
	reader, output := io.Pipe()
	defer input.Close()
	defer writer.Close()
	defer output.Close()
	defer reader.Close()
	conn := stdioConn{Reader: input, WriteCloser: output}
	done := make(chan struct{})
	go func() { var b [1]byte; conn.Read(b[:]); close(done) }()
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	awaitRelayExit(t, done)
}

func TestMacRelayRetriesClosedConnectionBeforeSendingCommand(t *testing.T) {
	h := newMacServer(t, 0)
	u := &macUpstream{ctx: context.Background(), options: h.options(), pool: make(chan pooledSession, relayPoolSize)}
	defer u.close()
	// Deliberately omit watch: this reproduces the window after TCP has closed
	// but before its watcher has cleared the cached pointer.
	dead, err := u.dial()
	if err != nil {
		t.Fatal(err)
	}
	dead.Close()
	u.client = dead
	channel, requests, err := u.session()
	if err != nil {
		t.Fatal("cached closed connection was returned to the caller", err)
	}
	defer channel.Close()
	go gossh.DiscardRequests(requests)
	ok, err := channel.SendRequest("exec", true, gossh.Marshal(struct{ Command string }{"after stale cache"}))
	if err != nil || !ok {
		t.Fatal("command did not use a fresh connection", ok, err)
	}
	output, err := io.ReadAll(channel)
	if err != nil || string(output) != "ran after stale cache\n" {
		t.Fatal(string(output), err)
	}
	// A delayed watcher from the previous generation cannot clear the new one.
	u.mu.Lock()
	live := u.client
	u.mu.Unlock()
	u.invalidate(dead)
	u.mu.Lock()
	retained := u.client == live && live != nil && live != dead
	u.mu.Unlock()
	if !retained {
		t.Fatal("old failure retired the recovered connection")
	}
}

func shortRelayRetry(t *testing.T) {
	t.Helper()
	previousAttempts, previousBackoff, previousTimeout := relayDialAttempts, relayDialBackoff, relayDialTimeout
	relayDialAttempts, relayDialBackoff, relayDialTimeout = 3, time.Millisecond, 2*time.Second
	t.Cleanup(func() {
		relayDialAttempts, relayDialBackoff, relayDialTimeout = previousAttempts, previousBackoff, previousTimeout
	})
}

func closedRelayConnection(t *testing.T) net.Conn {
	t.Helper()
	conn, peer := socketPair(t)
	peer.Close()
	t.Cleanup(func() { conn.Close() })
	return conn
}

func TestMacRelayRetriesTransientHandshakeBeforeSendingCommand(t *testing.T) {
	shortRelayRetry(t)
	h := newMacServer(t, 0)
	options := h.options()
	dial := options.Dial
	var retries, dataDials, healthDials atomic.Int32
	options.Report = func(phase string, _ error) {
		if strings.HasPrefix(phase, "dial retry ") {
			retries.Add(1)
		}
	}
	options.Dial = func(ctx context.Context) (net.Conn, error) {
		switch relayDialRoleFromContext(ctx) {
		case relayDialData:
			dataDials.Add(1)
		case relayDialHealth:
			healthDials.Add(1)
		}
		if retries.Load() < 2 {
			return closedRelayConnection(t), nil
		}
		return dial(ctx)
	}
	client := h.client(t, options)
	out, stderr, err := run(t, client, "after handshake recovery", "")
	if err != nil || out != "ran after handshake recovery\n" {
		t.Fatal(out, stderr, err)
	}
	if retries.Load() != 2 || dataDials.Load() != 3 || healthDials.Load() != 3 {
		t.Fatalf("retries=%d dataDials=%d healthDials=%d, want 2 retries and 3 parallel data+health dials", retries.Load(), dataDials.Load(), healthDials.Load())
	}
	select {
	case <-h.opened:
	default:
		t.Fatal("command never reached the Mac")
	}
}

func TestMacRelayRetryFailureSaysCommandWasNotStarted(t *testing.T) {
	shortRelayRetry(t)
	h := newMacServer(t, 0)
	options := h.options()
	var dataDials, healthDials atomic.Int32
	options.Dial = func(ctx context.Context) (net.Conn, error) {
		switch relayDialRoleFromContext(ctx) {
		case relayDialData:
			dataDials.Add(1)
		case relayDialHealth:
			healthDials.Add(1)
		}
		return closedRelayConnection(t), nil
	}
	client := h.client(t, options)
	_, stderr, err := run(t, client, "must not run", "")
	if err == nil || dataDials.Load() != 3 || healthDials.Load() != 3 {
		t.Fatalf("error=%v dataDials=%d healthDials=%d", err, dataDials.Load(), healthDials.Load())
	}
	if !strings.Contains(stderr, "command was not started after 3 attempts") || !strings.Contains(stderr, "retry shortly") {
		t.Fatal(stderr)
	}
	select {
	case <-h.opened:
		t.Fatal("command was sent after failed handshakes")
	default:
	}
}

func TestMacRelayDoesNotRetryHostKeyFailure(t *testing.T) {
	shortRelayRetry(t)
	h := newMacServer(t, 0)
	options := h.options()
	options.MacHostKey = newSigner(t).PublicKey()
	dial := options.Dial
	var dataDials, retries atomic.Int32
	options.Report = func(phase string, _ error) {
		if strings.HasPrefix(phase, "dial retry ") {
			retries.Add(1)
		}
	}
	options.Dial = func(ctx context.Context) (net.Conn, error) {
		if relayDialRoleFromContext(ctx) == relayDialData {
			dataDials.Add(1)
		}
		return dial(ctx)
	}
	client := h.client(t, options)
	if _, _, err := run(t, client, "must not run", ""); err == nil {
		t.Fatal("relay accepted an unexpected Mac host key")
	}
	if dataDials.Load() != 1 || retries.Load() != 0 {
		t.Fatalf("retried a permanent host-key failure: dataDials=%d retries=%d", dataDials.Load(), retries.Load())
	}
}

func TestMacRelayChannelRejectionDoesNotRetireHealthyConnection(t *testing.T) {
	h := newMacServer(t, 0)
	u := &macUpstream{ctx: context.Background(), options: h.options(), pool: make(chan pooledSession, relayPoolSize)}
	defer u.close()
	client, err := u.connect()
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = u.openChannel(client, "not-supported", nil)
	if !channelRejected(err) {
		t.Fatal("explicit rejection was not preserved", err)
	}
	u.mu.Lock()
	retained := u.client == client
	u.mu.Unlock()
	if !retained {
		t.Fatal("channel policy rejection replaced a healthy connection")
	}
}
