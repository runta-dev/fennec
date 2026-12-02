package terminalstream

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fennec/internal/commandstream"
	"fmt"
	"io"
	"net"
	"sync"
)

// DialSocket adapts a whitelisted resident byte stream to net.Conn. It never
// opens an SSH channel. A dedicated frame reader handles input credits even
// while the application has stopped reading output; the unread data budget is
// bounded by the protocol window. The returned connection owns only its stream.
// As with net.Dialer, ctx bounds opening, not the returned connection's lifetime.
func (t *Transport) DialSocket(ctx context.Context, target, device string) (net.Conn, error) {
	if err := t.Ready(ctx); err != nil {
		return nil, err
	}
	if target == SocketMagpieWeb && !t.Supports(CapabilityMagpieWeb) {
		return nil, fmt.Errorf("resident Magpie panel unavailable")
	}
	if target == SocketPreview && !t.Supports(CapabilityPreview) {
		return nil, fmt.Errorf("update the cloud client to use previews")
	}
	if target == SocketComputer && !t.Supports(CapabilityComputer) {
		return nil, fmt.Errorf("update the cloud client to use the browser")
	}
	if target == SocketBoard && !t.Supports(CapabilityBoard) {
		return nil, fmt.Errorf("update the cloud client to use projects")
	}
	if target == SocketDeviceRelay && !t.Supports(CapabilityDeviceRelay) {
		return nil, fmt.Errorf("resident device relay unavailable")
	}
	if target == SocketCommand && !t.Supports(CapabilityCommand) {
		return nil, commandstream.ErrUnsupported
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	session, err := t.Launch(Frame{Type: "socket", ID: hex.EncodeToString(nonce[:]), Target: target, Message: device})
	if err != nil {
		return nil, err
	}
	// A command needs no answer from the open before it is sent: with
	// CapabilitySocketEarlyInput the request goes right behind it, and the
	// receipt (or the refusal) is read with the output. That is one round
	// trip per command instead of two (FEN-248). Other targets keep waiting
	// for the receipt, which some of them use (compression, stream labels).
	// Near the service's command allowance (16 per connection) the open may
	// be refused; that has to come back from DialSocket, as before, not as a
	// failed read later, so wait for the receipt there.
	if target == SocketCommand {
		t.commandSockets.Add(1)
	}
	release := func() {
		if target == SocketCommand {
			t.commandSockets.Add(-1)
		}
	}
	// FEN-324: board requests (one HTTP exchange per socket) go early too:
	// from a Mac every board call paid that extra round trip, ~0.3–0.5 s,
	// e.g. on each message sent in a project's channel. A refused open
	// shows up as a failed read, so the HTTP request fails without having
	// reached the board, and the caller's retry is safe.
	early := t.Supports(CapabilitySocketEarlyInput) &&
		((target == SocketCommand && t.commandSockets.Load() <= earlyCommandSockets) || target == SocketBoard)
	if !early {
		frame, err := session.Next(ctx)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil || frame.Type != "receipt" {
			session.Close()
			release()
			if err == nil {
				err = fmt.Errorf("resident socket open failed")
			}
			return nil, err
		}
	}
	local, remote := net.Pipe()
	life, cancel := context.WithCancel(context.Background())
	window := NewCreditWindow()
	received := newSocketBuffer()
	stop := context.AfterFunc(life, func() { window.Close(); received.close(net.ErrClosed); remote.Close() })
	conn := &socketConn{Conn: local, cancel: cancel}
	var workers sync.WaitGroup
	workers.Add(3)
	go func() {
		defer workers.Done()
		for {
			frame, err := session.Next(life)
			if err != nil {
				received.close(err)
				window.Close()
				return
			}
			switch frame.Type {
			case "receipt":
				if !early {
					cancel()
					return
				}
				early = false // only one, before any output
			case "error":
				// The open was refused (early): the command never ran.
				received.close(fmt.Errorf("resident socket open failed: %s", frame.Message))
				window.Close()
				return
			case "data":
				if err = received.push(frame.Data); err != nil {
					cancel()
					return
				}
			case "input_credit":
				if !window.Add(frame.Bytes) {
					cancel()
					return
				}
			case "exit":
				received.close(io.EOF)
				window.Close()
				return
			default:
				cancel()
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		defer cancel()
		data := make([]byte, OutputChunk)
		for {
			n, err := remote.Read(data)
			if n > 0 {
				for offset := 0; offset < n; {
					count := window.Take(n - offset)
					if count == 0 {
						return
					}
					if session.Send(Frame{Type: "input", Data: data[offset : offset+count]}) != nil {
						return
					}
					offset += count
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		defer workers.Done()
		defer cancel()
		for {
			data, err := received.next(life)
			if err != nil {
				return
			}
			n, err := remote.Write(data)
			if n > 0 {
				if session.Send(Frame{Type: "credit", Bytes: n}) != nil {
					return
				}
			}
			if err != nil || n != len(data) {
				return
			}
		}
	}()
	go func() { workers.Wait(); stop(); session.Close(); release() }()
	return conn, nil
}

// earlyCommandSockets is how many command sockets may be open at once and
// still skip the receipt; the service allows 16, and a closed one leaves its
// count there a little later than here.
const earlyCommandSockets = 12

type socketConn struct {
	net.Conn
	cancel context.CancelFunc
}

func (c *socketConn) Close() error { c.cancel(); return c.Conn.Close() }

// Copy payloads into one bounded byte buffer rather than retaining arbitrarily
// many tiny frame structures. Credits are returned only after the caller reads.
type socketBuffer struct {
	mu      sync.Mutex
	data    bytes.Buffer
	changed chan struct{}
	err     error
}

func newSocketBuffer() *socketBuffer { return &socketBuffer{changed: make(chan struct{})} }
func (b *socketBuffer) notify()      { close(b.changed); b.changed = make(chan struct{}) }
func (b *socketBuffer) push(data []byte) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err != nil {
		return b.err
	}
	if len(data) > Window-b.data.Len() {
		return fmt.Errorf("socket receive window exceeded")
	}
	b.data.Write(data)
	b.notify()
	return nil
}
func (b *socketBuffer) close(err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.err == nil {
		b.err = err
		b.notify()
	}
}
func (b *socketBuffer) next(ctx context.Context) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.mu.Lock()
		if b.data.Len() > 0 {
			data := append([]byte(nil), b.data.Next(min(b.data.Len(), OutputChunk))...)
			b.mu.Unlock()
			return data, nil
		}
		if b.err != nil {
			err := b.err
			b.mu.Unlock()
			return nil, err
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
