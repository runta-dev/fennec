package terminalstream

import (
	"bytes"
	"context"
	"encoding/json"
	"fennec/internal/cloudops"
	"io"
	"net"
	"testing"
	"time"
)

func socketTransport(t *testing.T, dial SocketDialer) *Transport {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- ServeWithSockets(ctx, input, output, nil, nil, nil, func(context.Context, cloudops.Operation) (json.RawMessage, error) {
			return json.RawMessage(`{}`), nil
		}, dial)
	}()
	transport := StartPipes(send, receive)
	t.Cleanup(func() {
		transport.Close()
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("socket service did not stop")
		}
	})
	return transport
}

func TestSocketConnFullDuplexWhileReaderStalls(t *testing.T) {
	payload := bytes.Repeat([]byte("full-duplex-data!"), 8192)
	targetReady := make(chan net.Conn, 1)
	transport := socketTransport(t, func(ctx context.Context, target string) (net.Conn, error) {
		if target != SocketDeviceRelay || SocketDevice(ctx) != "1234abcd" {
			t.Error("relay identity lost")
		}
		local, remote := net.Pipe()
		targetReady <- remote
		return local, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := transport.DialSocket(ctx, SocketDeviceRelay, "1234abcd")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	remote := <-targetReady
	defer remote.Close()
	downloads := make(chan error, 1)
	go func() { _, err := remote.Write(payload); downloads <- err }()
	uploads := make(chan error, 1)
	go func() {
		got := make([]byte, len(payload))
		_, err := io.ReadFull(remote, got)
		if err == nil && !bytes.Equal(got, payload) {
			err = io.ErrUnexpectedEOF
		}
		uploads <- err
	}()
	// The peer writes more than the output window, and this client deliberately
	// reads nothing yet. Upload credits must nevertheless keep flowing.
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	written := make(chan error, 1)
	go func() { _, err := conn.Write(payload); written <- err }()
	for range 10 {
		if rtt, err := transport.Ping(ctx); err != nil || rtt > 100*time.Millisecond {
			t.Fatalf("stalled reader delayed ping: %s %v", rtt, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case err := <-written:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("stalled reader also stopped uploads")
	}
	if err := <-uploads; err != nil {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil || !bytes.Equal(got, payload) {
		t.Fatal("download changed", err)
	}
	if err := <-downloads; err != nil {
		t.Fatal(err)
	}
	if _, err := transport.Ping(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSocketConnDrainsDataBeforeEOFAndHonorsDeadline(t *testing.T) {
	target := make(chan net.Conn, 1)
	transport := socketTransport(t, func(context.Context, string) (net.Conn, error) {
		local, remote := net.Pipe()
		target <- remote
		return local, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := transport.DialSocket(ctx, SocketCodexAppServer, "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	peer := <-target
	conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	var one [1]byte
	if _, err := conn.Read(one[:]); err == nil {
		t.Fatal("read deadline ignored")
	} else if timeout, ok := err.(net.Error); !ok || !timeout.Timeout() {
		t.Fatal(err)
	}
	conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	payload := bytes.Repeat([]byte("tail"), 800)
	go func() { peer.Write(payload); peer.Close() }()
	got, err := io.ReadAll(conn)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatal("lost tail at EOF", len(got), err)
	}
	if _, err := transport.Ping(ctx); err != nil {
		t.Fatal("closing socket damaged shared transport", err)
	}
}

// Desktop holds one stream per open cloud tab; 16 open tabs used to make the
// next attach fail with "session already exists or capacity exhausted".
func TestManyOpenStreamsLeaveRoomForMoreAndForControl(t *testing.T) {
	transport := socketTransport(t, func(ctx context.Context, _ string) (net.Conn, error) {
		local, remote := net.Pipe()
		context.AfterFunc(ctx, func() { remote.Close() })
		return local, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var conns []net.Conn
	defer func() {
		for _, conn := range conns {
			conn.Close()
		}
	}()
	for range 40 {
		conn, err := transport.DialSocket(ctx, SocketCodexAppServer, "")
		if err != nil {
			t.Fatal("stream capacity exhausted at", len(conns), err)
		}
		conns = append(conns, conn)
	}
	if _, err := transport.Operate(ctx, cloudops.Operation{Kind: "list"}); err != nil {
		t.Fatal("open streams exhausted control capacity", err)
	}
}

func TestDeviceRelayCapacityLeavesNormalStreamsAvailable(t *testing.T) {
	transport := socketTransport(t, func(ctx context.Context, _ string) (net.Conn, error) {
		local, remote := net.Pipe()
		context.AfterFunc(ctx, func() { remote.Close() })
		return local, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var conns []net.Conn
	defer func() {
		for _, conn := range conns {
			conn.Close()
		}
	}()
	for range 80 {
		conn, err := transport.DialSocket(ctx, SocketDeviceRelay, "1234abcd")
		if err != nil {
			t.Fatal("relay capacity exhausted early", len(conns), err)
		}
		conns = append(conns, conn)
	}
	if conn, err := transport.DialSocket(ctx, SocketDeviceRelay, "1234abcd"); err == nil {
		conn.Close()
		t.Fatal("unbounded relay connections")
	}
	normal, err := transport.DialSocket(ctx, SocketCodexAppServer, "")
	if err != nil {
		t.Fatal("reverse connections exhausted normal streams", err)
	}
	defer normal.Close()
	if _, err := transport.Operate(ctx, cloudops.Operation{Kind: "list"}); err != nil {
		t.Fatal("reverse connections exhausted control capacity", err)
	}
}

func TestDeviceRelayRejectsUnscopedTargets(t *testing.T) {
	for _, device := range []string{"", "../device", "127.0.0.1:22", "a", "ABCDEF12"} {
		if (Frame{Type: "socket", ID: "12345678901234567890123456789012", Target: SocketDeviceRelay, Message: device}).validateOpen() == nil {
			t.Fatalf("invalid device accepted: %q", device)
		}
	}
}

// FEN-248: a command socket doesn't wait for the receipt. DialSocket returns
// while the target is still opening, the request written at once reaches it
// when it opens, and the answer comes back. FEN-324: a board socket too.
func TestCommandSocketSendsBeforeTheReceipt(t *testing.T) {
	socketSendsBeforeTheReceipt(t, SocketCommand)
}

func TestBoardSocketSendsBeforeTheReceipt(t *testing.T) { socketSendsBeforeTheReceipt(t, SocketBoard) }

func socketSendsBeforeTheReceipt(t *testing.T, target string) {
	release := make(chan struct{})
	opened := make(chan net.Conn, 1)
	transport := socketTransport(t, func(ctx context.Context, target string) (net.Conn, error) {
		<-release // a slow target: the receipt waits for this
		local, remote := net.Pipe()
		opened <- remote
		return local, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := transport.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if !transport.Supports(CapabilitySocketEarlyInput) {
		t.Fatal("service does not advertise early socket input")
	}
	dialed := make(chan net.Conn, 1)
	go func() {
		conn, err := transport.DialSocket(ctx, target, "")
		if err != nil {
			t.Error(err)
		}
		dialed <- conn
	}()
	var conn net.Conn
	select {
	case conn = <-dialed:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("DialSocket waited for the receipt")
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("request")); err != nil {
		t.Fatal(err)
	}
	close(release)
	remote := <-opened
	defer remote.Close()
	got := make([]byte, len("request"))
	if _, err := io.ReadFull(remote, got); err != nil || string(got) != "request" {
		t.Fatalf("target got %q, %v", got, err)
	}
	go remote.Write([]byte("answer"))
	answer := make([]byte, len("answer"))
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.ReadFull(conn, answer); err != nil || string(answer) != "answer" {
		t.Fatalf("client got %q, %v", answer, err)
	}
}

// A refused command (or board) socket ends the connection instead of hanging.
func TestCommandSocketRefusedAfterEarlyInputEnds(t *testing.T) {
	refusedAfterEarlyInputEnds(t, SocketCommand)
}

func TestBoardSocketRefusedAfterEarlyInputEnds(t *testing.T) {
	refusedAfterEarlyInputEnds(t, SocketBoard)
}

func refusedAfterEarlyInputEnds(t *testing.T, target string) {
	transport := socketTransport(t, func(context.Context, string) (net.Conn, error) {
		return nil, io.ErrUnexpectedEOF
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := transport.DialSocket(ctx, target, "")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Write([]byte("request"))
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(make([]byte, 8)); err == nil {
		t.Fatal("read from a refused socket succeeded")
	} else if ne, ok := err.(net.Error); ok && ne.Timeout() {
		t.Fatal("refused socket hung until the deadline")
	}
}
