package sshtransport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
)

const HandshakeTimeout = 10 * time.Second

// httpsPreferredFor is how long auto mode dials the HTTPS tunnel first after a
// direct SSH handshake stalled and HTTPS then connected. Without it every
// reconnect on a network that accepts TCP but never forwards the SSH banner
// wastes a full HandshakeTimeout before the tunnel is tried.
const httpsPreferredFor = 5 * time.Minute

// now is replaced in tests to advance the preference clock.
var now = time.Now

var httpsPreference = struct {
	mu    sync.Mutex
	until map[string]time.Time
}{until: map[string]time.Time{}}

func httpsPreferred(address string) bool {
	httpsPreference.mu.Lock()
	defer httpsPreference.mu.Unlock()
	until, ok := httpsPreference.until[address]
	if ok && !now().Before(until) {
		delete(httpsPreference.until, address)
		return false
	}
	return ok
}

// preferHTTPS records the preference and reports whether it was new.
func preferHTTPS(address string) bool {
	httpsPreference.mu.Lock()
	defer httpsPreference.mu.Unlock()
	until, ok := httpsPreference.until[address]
	httpsPreference.until[address] = now().Add(httpsPreferredFor)
	return !ok || !now().Before(until)
}

func clearHTTPSPreference(address string) {
	httpsPreference.mu.Lock()
	delete(httpsPreference.until, address)
	httpsPreference.mu.Unlock()
}

func Mode() string {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("FEN_SSH_TRANSPORT")))
	if mode == "" {
		return "auto"
	}
	return mode
}

func Tunnel(address string) string {
	switch address {
	case "ssh.runta.com:22":
		return "wss://runfennec.com/connect/ssh"
	case "ssh.runta.xyz:22":
		return "wss://runfennec.com/connect/ssh/integration"
	}
	return ""
}

func Dial(ctx context.Context, address, mode string, config *ssh.ClientConfig, noDelay bool) (*ssh.Client, error) {
	return dialResolved(ctx, address, mode, config, noDelay, Tunnel, dialTCP, dialWebSocket)
}

func dialResolved(ctx context.Context, address, mode string, config *ssh.ClientConfig, noDelay bool, tunnelFor func(string) string, direct, tunnel dialFunc) (*ssh.Client, error) {
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "ssh" && mode != "https" {
		return nil, fmt.Errorf("FEN_SSH_TRANSPORT must be auto, ssh, or https")
	}
	if mode == "https" {
		return dialTransport(ctx, address, mode, config, noDelay, HandshakeTimeout, "", tunnelFor, direct, tunnel)
	}
	proxyURL, err := ResolveProxy(address)
	if err != nil {
		return nil, err
	}
	if proxyURL != nil {
		timeout := proxyHandshakeTimeout(mode, config)
		connect := func(ctx context.Context, addr string) (net.Conn, error) {
			return dialViaProxy(ctx, addr, proxyURL, noDelay)
		}
		return dialTransport(ctx, address, mode, config, noDelay, timeout, ProxyHostPort(proxyURL), tunnelFor, connect, tunnel)
	}
	return dialTransport(ctx, address, mode, config, noDelay, HandshakeTimeout, "", tunnelFor, direct, tunnel)
}

func proxyHandshakeTimeout(mode string, config *ssh.ClientConfig) time.Duration {
	if mode == "ssh" {
		if config != nil && config.Timeout > 0 {
			return config.Timeout
		}
		return ProxyHandshakeTimeout
	}
	timeout := HandshakeTimeout
	if config != nil && config.Timeout > 0 && config.Timeout < timeout {
		return config.Timeout
	}
	return timeout
}

type dialFunc func(context.Context, string) (net.Conn, error)

func dial(ctx context.Context, address, mode string, config *ssh.ClientConfig, noDelay bool, timeout time.Duration, direct, tunnel dialFunc) (*ssh.Client, error) {
	return dialTransport(ctx, address, mode, config, noDelay, timeout, "", Tunnel, direct, tunnel)
}

func dialTransport(ctx context.Context, address, mode string, config *ssh.ClientConfig, noDelay bool, timeout time.Duration, proxyHost string, tunnelFor func(string) string, direct, tunnel dialFunc) (*ssh.Client, error) {
	if mode == "" {
		mode = "auto"
	}
	if mode != "auto" && mode != "ssh" && mode != "https" {
		return nil, fmt.Errorf("FEN_SSH_TRANSPORT must be auto, ssh, or https")
	}
	endpoint := tunnelFor(address)
	if mode == "https" {
		if endpoint == "" {
			return nil, fmt.Errorf("HTTPS transport is not available for this SSH host")
		}
		client, err := handshake(ctx, endpoint, address, config, noDelay, timeout, tunnel)
		if err == nil {
			log.Printf("SSH transport: HTTPS connected to %s (forced)", address)
		}
		return client, err
	}
	sticky := mode == "auto" && proxyHost == "" && endpoint != ""
	if sticky && httpsPreferred(address) {
		client, httpsErr := handshake(ctx, endpoint, address, config, noDelay, timeout, tunnel)
		if httpsErr == nil {
			log.Printf("SSH transport: HTTPS connected to %s (preferred)", address)
			return client, nil
		}
		if ctx.Err() != nil {
			return nil, httpsErr
		}
		client, err := handshake(ctx, address, address, config, noDelay, timeout, direct)
		if err != nil {
			return nil, fmt.Errorf("SSH connection failed (%v); HTTPS fallback failed (%w). Check your internet connection and allow HTTPS to runfennec.com", err, httpsErr)
		}
		clearHTTPSPreference(address)
		return client, nil
	}
	client, err := handshake(ctx, address, address, config, noDelay, timeout, direct)
	if err != nil && proxyHost != "" && isTimeoutError(err) {
		err = fmt.Errorf("SSH handshake via proxy %s timed out (transport=%s, try FEN_SSH_TRANSPORT=https): %w", proxyHost, mode, err)
	}
	if err == nil || mode == "ssh" || endpoint == "" || ctx.Err() != nil || !networkFailure(err) {
		return client, err
	}
	client, fallbackErr := handshake(ctx, endpoint, address, config, noDelay, timeout, tunnel)
	if fallbackErr != nil {
		return nil, fmt.Errorf("SSH connection failed (%v); HTTPS fallback failed (%w). Check your internet connection and allow HTTPS to runfennec.com", err, fallbackErr)
	}
	if proxyHost != "" {
		log.Printf("SSH transport: HTTPS connected to %s after proxied SSH failed", address)
	} else {
		log.Printf("SSH transport: HTTPS connected to %s after direct SSH failed", address)
	}
	if sticky && preferHTTPS(address) {
		log.Printf("SSH transport: preferring HTTPS to %s for %s (direct SSH stalled)", address, httpsPreferredFor)
	}
	return client, nil
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var network net.Error
	return errors.As(err, &network) && network.Timeout()
}

func networkFailure(err error) bool {
	var proxyErr *ProxyError
	if errors.As(err, &proxyErr) {
		return false
	}
	var network net.Error
	return errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

func handshake(ctx context.Context, destination, address string, config *ssh.ClientConfig, noDelay bool, timeout time.Duration, connect dialFunc) (*ssh.Client, error) {
	opening, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := connect(opening, destination)
	if err != nil {
		return nil, err
	}
	configureTCPConn(raw, noDelay)
	stop := context.AfterFunc(opening, func() { raw.Close() })
	deadline, _ := opening.Deadline()
	_ = raw.SetDeadline(deadline)
	connection, channels, requests, err := ssh.NewClientConn(raw, address, config)
	stopped := stop()
	if err != nil || !stopped || opening.Err() != nil {
		raw.Close()
		if opening.Err() != nil {
			return nil, opening.Err()
		}
		if err == nil {
			err = context.Canceled
		}
		return nil, err
	}
	_ = raw.SetDeadline(time.Time{})
	return ssh.NewClient(connection, channels, requests), nil
}

func dialTCP(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{KeepAlive: 15 * time.Second}).DialContext(ctx, "tcp", address)
}

func dialWebSocket(ctx context.Context, endpoint string) (net.Conn, error) {
	dialer := websocket.Dialer{Proxy: webSocketProxy, HandshakeTimeout: HandshakeTimeout, WriteBufferSize: 32 << 10, ReadBufferSize: 32 << 10, Subprotocols: []string{"fen-ssh-v1"}}
	socket, response, err := dialer.DialContext(ctx, endpoint, nil)
	if err != nil {
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		return nil, fmt.Errorf("open HTTPS SSH transport: %w", err)
	}
	if socket.Subprotocol() != "fen-ssh-v1" {
		socket.Close()
		return nil, fmt.Errorf("HTTPS SSH transport protocol mismatch")
	}
	socket.SetReadLimit(64 << 10)
	return &webSocketConn{Conn: socket.UnderlyingConn(), socket: socket}, nil
}

type webSocketConn struct {
	net.Conn
	socket *websocket.Conn
	reader io.Reader
}

func (conn *webSocketConn) Read(buffer []byte) (int, error) {
	for {
		if conn.reader == nil {
			kind, reader, err := conn.socket.NextReader()
			if err != nil {
				return 0, err
			}
			if kind != websocket.BinaryMessage {
				return 0, fmt.Errorf("invalid HTTPS SSH frame")
			}
			conn.reader = reader
		}
		count, err := conn.reader.Read(buffer)
		if err == io.EOF {
			conn.reader = nil
			if count == 0 {
				continue
			}
			return count, nil
		}
		return count, err
	}
}

func (conn *webSocketConn) Write(buffer []byte) (int, error) {
	written := 0
	for len(buffer) > 0 {
		count := min(len(buffer), 32<<10)
		if err := conn.socket.WriteMessage(websocket.BinaryMessage, buffer[:count]); err != nil {
			return written, err
		}
		written += count
		buffer = buffer[count:]
	}
	return written, nil
}

func (conn *webSocketConn) SetWriteDeadline(deadline time.Time) error {
	return conn.socket.SetWriteDeadline(deadline)
}

func (conn *webSocketConn) SetDeadline(deadline time.Time) error {
	if err := conn.socket.SetReadDeadline(deadline); err != nil {
		return err
	}
	return conn.socket.SetWriteDeadline(deadline)
}

// DialStream opens a raw byte stream to an SSH server for a client that runs
// its own handshake (Fenbase relays an agent's ssh this way, FEN-1235). Like
// Dial in auto mode it uses direct TCP when the server's banner arrives and
// otherwise the HTTPS tunnel for known gateways.
func DialStream(ctx context.Context, address string) (net.Conn, error) {
	mode := Mode()
	endpoint := Tunnel(address)
	var directErr error
	if mode != "https" {
		opening, cancel := context.WithTimeout(ctx, HandshakeTimeout)
		connection, err := dialTCP(opening, address)
		cancel()
		if err == nil {
			connection.SetReadDeadline(time.Now().Add(HandshakeTimeout / 2))
			banner := make([]byte, 4)
			_, err = io.ReadFull(connection, banner)
			connection.SetReadDeadline(time.Time{})
			if err == nil && string(banner) == "SSH-" {
				return &prefixedConn{Conn: connection, prefix: banner}, nil
			}
			connection.Close()
			if err == nil {
				err = fmt.Errorf("%s did not answer with an SSH banner", address)
			}
		}
		directErr = err
		if mode == "ssh" || endpoint == "" || ctx.Err() != nil {
			return nil, err
		}
	}
	if endpoint == "" {
		return nil, fmt.Errorf("HTTPS transport is not available for this SSH host")
	}
	connection, err := dialWebSocket(ctx, endpoint)
	if err != nil && directErr != nil {
		return nil, fmt.Errorf("SSH connection failed (%v); HTTPS fallback failed (%w)", directErr, err)
	}
	return connection, err
}

type prefixedConn struct {
	net.Conn
	prefix []byte
}

func (conn *prefixedConn) Read(buffer []byte) (int, error) {
	if len(conn.prefix) > 0 {
		count := copy(buffer, conn.prefix)
		conn.prefix = conn.prefix[count:]
		return count, nil
	}
	return conn.Conn.Read(buffer)
}
