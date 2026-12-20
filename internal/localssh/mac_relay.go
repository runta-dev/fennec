package localssh

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// Every `ssh <device> command` on the cloud computer opens a new SSH session
// channel, and the Mac must confirm a channel before a command can be sent on
// it: two round trips over a link of about 170 ms, even on a multiplexed
// connection. The device alias therefore reaches the Mac through a relay
// (its ProxyCommand). The ssh client's handshake and channel opens terminate
// at the relay on the cloud computer itself; the relay holds one SSH
// connection to the Mac and keeps session channels open there ahead of use,
// so a command needs only one round trip: the request and its result.
//
// The relay forwards every channel request, data and exit status unchanged.
// The Mac still checks pairing, approval, sandbox and audit for each command,
// and verifies the cloud identity; the relay verifies the Mac's host key.
// Agents keep using plain `ssh <alias> command`, scp, rsync and sftp.

// MacRelayCommand is the fennec-terminal subcommand an alias uses as its
// ProxyCommand: mac-relay <device> <port>.
const MacRelayCommand = "mac-relay"

const (
	relayHostKeyFile    = "relay_host_key"
	relayKnownHostsFile = "relay_known_hosts"
	relayHostKeyAlias   = "fennec-relay"
	// Channels kept open on the Mac; a burst larger than this opens the rest
	// on demand, as plain ssh would.
	relayPoolSize = 2
)

var deviceIDPattern = regexp.MustCompile(`^[a-f0-9]{8,64}$`)

// MacRelayOptions configures one relay. Dial reaches the Mac's SSH service
// through the reverse tunnel.
type MacRelayOptions struct {
	Dial       func(context.Context) (net.Conn, error)
	HostKey    gossh.Signer    // presented to the local ssh client
	Identity   gossh.Signer    // this cloud computer's identity on the Mac
	MacHostKey gossh.PublicKey // the paired Mac's host key
	Report     func(phase string, err error)
	// Wait, when set, is told that the Mac stayed unreachable past
	// macWaitGrace (true) or was reached again (false), so the request that
	// needs it can show it is waiting (FEN-830). Only the relay's first
	// connection reports: a ControlMaster relay outlives the command that
	// started it and is shared by other sessions.
	Wait func(waiting bool)
	// OnMacReachability, when set, is called when a session's relay dial fails
	// (false) or succeeds (true), so mac-online delivery only wakes sessions
	// that actually depend on this Mac (FEN-872).
	OnMacReachability func(reachable bool)
}

var (
	relayDialTimeout  = 15 * time.Second
	relayDialBackoff  = 250 * time.Millisecond
	relayDialAttempts = 3
	// A Mac that is still unreachable this long after the dial attempts gave
	// up is asleep or offline, not reconnecting: a relay blip must not tell
	// the person their Mac is needed (FEN-830). The command still starts if
	// the Mac comes back within it.
	macWaitGrace = 45 * time.Second
	macWaitProbe = 2 * time.Second
	// A relay that already reached the Mac waits through a daemon upgrade
	// restart (typically 10-30s) before failing new commands (FEN-855).
	relayReconnectGrace        = 65 * time.Second
	relayReconnectProbe        = time.Second
	relayReconnectAttemptLimit = 5 * time.Second
)

// macUnreachable is a dial that gave up on a transient error: the Mac or its
// tunnel is not there, rather than refusing the relay.
type macUnreachable struct{ error }

func (e macUnreachable) Unwrap() error { return e.error }

// ServeMacRelay runs the relay for one ssh client on its ProxyCommand stdio.
func ServeMacRelay(ctx context.Context, home, device, port string, input io.Reader, output io.WriteCloser) error {
	if !deviceIDPattern.MatchString(device) {
		return fmt.Errorf("invalid device")
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return fmt.Errorf("invalid port")
	}
	dir := filepath.Join(home, ".ssh", "fennec")
	readSigner := func(name string) (gossh.Signer, error) {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		return gossh.ParsePrivateKey(data)
	}
	hostKey, err := readSigner(relayHostKeyFile)
	if err != nil {
		return fmt.Errorf("relay host key: %w", err)
	}
	identity, err := pairedIdentity(home, device)
	if err != nil {
		return fmt.Errorf("device identity: %w", err)
	}
	macKey, err := knownHostKey(filepath.Join(dir, device+".known_hosts"), "fennec-"+device)
	if err != nil {
		return err
	}
	options := MacRelayOptions{HostKey: hostKey, Identity: identity, MacHostKey: macKey, Dial: func(ctx context.Context) (net.Conn, error) {
		state, err := inspectExistingRelay(ctx, home, device, os.ReadFile)
		if err != nil {
			return nil, err
		}
		if !state.Ready {
			return nil, fmt.Errorf("device relay unavailable")
		}
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(state.AgentPort)))
	}}
	options.Report = func(phase string, err error) {
		message := "mac relay " + phase
		if err != nil {
			message = fmt.Sprintf("mac relay %s: %v", phase, err)
		}
		appendRelayLog(filepath.Join(home, ".local/fennec/relay-"+device), message)
	}
	session := detectCallerSession(home)
	options.Wait = macWaitReporterForSession(home, device, session)
	if session != "" {
		options.OnMacReachability = func(reachable bool) {
			if reachable {
				ClearMacOnlineInterest(home, device, session)
			} else {
				_ = MarkMacOnlineInterest(home, device, session)
			}
		}
	}
	return RunMacRelay(ctx, stdioConn{Reader: input, WriteCloser: output}, options)
}

func knownHostKey(path, host string) (gossh.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("Mac host key: %w", err)
	}
	for len(data) > 0 {
		_, hosts, key, _, rest, err := gossh.ParseKnownHosts(data)
		if err != nil {
			break
		}
		for _, name := range hosts {
			if name == host {
				return key, nil
			}
		}
		data = rest
	}
	return nil, fmt.Errorf("Mac host key for %s not found", host)
}

// RunMacRelay serves one local ssh client connection until it closes.
func RunMacRelay(ctx context.Context, local net.Conn, options MacRelayOptions) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	identity := options.Identity.PublicKey().Marshal()
	config := &gossh.ServerConfig{PublicKeyCallback: func(_ gossh.ConnMetadata, key gossh.PublicKey) (*gossh.Permissions, error) {
		if bytes.Equal(key.Marshal(), identity) {
			return nil, nil
		}
		return nil, fmt.Errorf("unknown key")
	}}
	config.AddHostKey(options.HostKey)
	upstream := &macUpstream{options: options, ctx: ctx, pool: make(chan pooledSession, relayPoolSize), reached: &atomic.Bool{}}
	upstream.lanes = newRelayLanes(upstream)
	defer upstream.close()
	// Cancellation must retire the local SSH connection as well as the Mac
	// connection. Otherwise ControlMaster keeps accepting commands against a
	// permanently canceled dial context and reports an online Mac as offline.
	// Install this before the handshake, which can itself block indefinitely.
	stop := context.AfterFunc(ctx, func() {
		local.Close()
		upstream.close()
	})
	defer stop()
	defer local.Close()
	connection, channels, requests, err := gossh.NewServerConn(local, config)
	if err != nil {
		return err
	}
	defer connection.Close()
	upstream.downstream = connection
	go upstream.connect()
	go upstream.relayRequests(requests)
	var sessions sync.WaitGroup
	for channel := range channels {
		sessions.Add(1)
		go func(channel gossh.NewChannel) {
			defer sessions.Done()
			switch channel.ChannelType() {
			case "session":
				upstream.relaySession(channel)
			case "direct-tcpip":
				upstream.relayChannel(channel)
			default:
				channel.Reject(gossh.UnknownChannelType, "not supported by Fennec")
			}
		}(channel)
	}
	cancel()
	upstream.close()
	sessions.Wait()
	return nil
}

type pooledSession struct {
	client   *gossh.Client
	channel  gossh.Channel
	requests <-chan *gossh.Request
}

type macUpstream struct {
	options MacRelayOptions
	ctx     context.Context

	mu          sync.Mutex
	client      *gossh.Client
	clientEnded chan struct{} // closed when client.Wait() returns
	dialing     chan struct{} // closed when the current dial attempt ends
	err         error
	filling     *gossh.Client
	closed      bool
	pool        chan pooledSession
	downstream  *gossh.ServerConn
	forwardUsed bool         // a lost Mac connection must not leave a successful -R alive
	health      sync.Map     // data client -> independent authenticated health connection
	lanes       *relayLanes  // the relay's upstream only: sessions spread over lanes
	reached     *atomic.Bool // shared across lanes; some dial reached the Mac
}

func (u *macUpstream) hasReached() bool {
	return u.reached != nil && u.reached.Load()
}

func (u *macUpstream) markReached() bool {
	if u.reached == nil {
		return false
	}
	return u.reached.Swap(true)
}

// connect returns the live connection to the Mac, dialing once for all
// waiting sessions.
func (u *macUpstream) connect() (*gossh.Client, error) {
	u.mu.Lock()
	if u.closed {
		u.mu.Unlock()
		return nil, net.ErrClosed
	}
	if u.client != nil {
		client := u.client
		u.mu.Unlock()
		return client, nil
	}
	if u.dialing != nil {
		wait := u.dialing
		u.mu.Unlock()
		<-wait
		u.mu.Lock()
		client, err := u.client, u.err
		u.mu.Unlock()
		if client == nil && err == nil {
			err = net.ErrClosed
		}
		return client, err
	}
	done := make(chan struct{})
	u.dialing = done
	u.mu.Unlock()
	client, err := u.dial()
	u.mu.Lock()
	u.dialing = nil
	if err == nil && u.closed {
		client.Close()
		u.closeHealth(client)
		client, err = nil, net.ErrClosed
	}
	var ended chan struct{}
	if err == nil {
		ended = make(chan struct{})
	}
	u.err = err
	u.client = client
	u.clientEnded = ended
	u.mu.Unlock()
	close(done)
	if err != nil {
		return nil, err
	}
	go u.watch(client, ended)
	go u.fill(client)
	return client, nil
}

// dial reaches the Mac. A first connection that cannot reach it keeps trying
// for macWaitGrace, then reports the wait and gives up. A relay that already
// reached the Mac waits through relayReconnectGrace so commands survive a
// daemon upgrade restart without failing or duplicating execution (FEN-855).
func (u *macUpstream) dial() (*gossh.Client, error) {
	notify := func(reachable bool) {
		if u.options.OnMacReachability != nil {
			u.options.OnMacReachability(reachable)
		}
	}
	previouslyReached := u.hasReached()
	client, err := u.dialRound()
	wait := u.options.Wait
	if err == nil {
		if !u.markReached() && wait != nil {
			wait(false)
		}
		notify(true)
		return client, nil
	}
	var unreachable macUnreachable
	if !errors.As(err, &unreachable) {
		notify(false)
		return nil, err
	}
	if previouslyReached {
		client, err = u.waitReconnect(err)
		notify(err == nil)
		return client, err
	}
	if wait == nil {
		notify(false)
		return nil, err
	}
	deadline := time.Now().Add(macWaitGrace)
	for time.Now().Before(deadline) {
		timer := time.NewTimer(macWaitProbe)
		select {
		case <-u.ctx.Done():
			timer.Stop()
			notify(false)
			return nil, err
		case <-timer.C:
		}
		next, nextErr := u.dialRound()
		if nextErr == nil {
			u.markReached()
			wait(false)
			notify(true)
			return next, nil
		}
		if !errors.As(nextErr, &unreachable) {
			notify(false)
			return nil, nextErr
		}
		err = nextErr
	}
	wait(true)
	notify(false)
	return nil, fmt.Errorf("the Mac is asleep or offline, so this command was not started; the request now shows it is waiting for this Mac. Keep the request working (thread progress), retry this command every few minutes, and continue once the Mac is back (last error: %w)", err)
}

// waitReconnect keeps probing after a previously connected Mac drops (such as
// during a 10-30s daemon upgrade restart) until it returns or
// relayReconnectGrace expires. No command bytes have been sent yet.
func (u *macUpstream) waitReconnect(initialErr error) (*gossh.Client, error) {
	if relayReconnectGrace <= 0 {
		return nil, initialErr
	}
	if u.options.Report != nil {
		u.options.Report("reconnect wait", initialErr)
	}
	lastErr := initialErr
	deadline := time.Now().Add(relayReconnectGrace)
	for time.Now().Before(deadline) {
		timer := time.NewTimer(relayReconnectProbe)
		select {
		case <-u.ctx.Done():
			timer.Stop()
			return nil, u.ctx.Err()
		case <-timer.C:
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			break
		}
		limit := min(remaining, relayReconnectAttemptLimit)
		attemptCtx, cancel := context.WithTimeout(u.ctx, limit)
		client, err := u.dialOnce(attemptCtx)
		cancel()
		if err == nil {
			if u.options.Report != nil {
				u.options.Report("reconnected", nil)
			}
			return client, nil
		}
		if u.ctx.Err() != nil {
			return nil, u.ctx.Err()
		}
		if !transientRelayError(err) {
			return nil, err
		}
		lastErr = err
	}
	failure := fmt.Errorf("Mac relay is reconnecting; command was not started after waiting %s for daemon restart; retry shortly (last error: %w)", relayReconnectGrace.Round(time.Second), lastErr)
	if u.options.Report != nil {
		u.options.Report("dial failed", failure)
	}
	return nil, macUnreachable{failure}
}

func (u *macUpstream) dialRound() (*gossh.Client, error) {
	ctx, cancel := context.WithTimeout(u.ctx, relayDialTimeout)
	defer cancel()
	exhausted := func(attempt int, err error) error {
		failure := fmt.Errorf("Mac relay is reconnecting; command was not started after %d attempts; retry shortly (last error: %w)", attempt, err)
		if u.options.Report != nil {
			u.options.Report("dial failed", failure)
		}
		return macUnreachable{failure}
	}
	delay := relayDialBackoff
	for attempt := 1; ; attempt++ {
		client, err := u.dialOnce(ctx)
		if err == nil {
			return client, nil
		}
		if u.ctx.Err() != nil {
			return nil, u.ctx.Err()
		}
		if !transientRelayError(err) || attempt >= relayDialAttempts || ctx.Err() != nil {
			if transientRelayError(err) {
				return nil, exhausted(attempt, err)
			}
			return nil, err
		}
		if u.options.Report != nil {
			u.options.Report(fmt.Sprintf("dial retry %d/%d", attempt+1, relayDialAttempts), err)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, exhausted(attempt, err)
		case <-timer.C:
		}
		delay = min(2*delay, time.Second)
	}
}

func transientRelayError(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) {
		return true
	}
	var networkError net.Error
	if errors.As(err, &networkError) && networkError.Timeout() {
		return true
	}
	message := err.Error()
	return strings.Contains(message, "device relay unavailable") || strings.Contains(message, "device relay is not ready") || strings.Contains(message, "resident connector unavailable")
}

type relayDialRoleKey struct{}

type relayDialRole string

const (
	relayDialData   relayDialRole = "data"
	relayDialHealth relayDialRole = "health"
)

func withRelayDialRole(ctx context.Context, role relayDialRole) context.Context {
	return context.WithValue(ctx, relayDialRoleKey{}, role)
}

func relayDialRoleFromContext(ctx context.Context) relayDialRole {
	role, _ := ctx.Value(relayDialRoleKey{}).(relayDialRole)
	return role
}

func (u *macUpstream) dialOnce(ctx context.Context) (*gossh.Client, error) {
	attemptCtx, cancelAttempt := context.WithCancel(ctx)
	defer cancelAttempt()

	var (
		errMu    sync.Mutex
		firstErr error
	)
	fail := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancelAttempt()
	}

	type controlResult struct {
		client *gossh.Client
		err    error
	}
	controlCh := make(chan controlResult, 1)
	go func() {
		control, err := u.dialSSH(withRelayDialRole(attemptCtx, relayDialHealth))
		if err != nil {
			fail(err)
		}
		controlCh <- controlResult{client: control, err: err}
	}()

	var (
		client     *gossh.Client
		registered bool
		dataErr    error
	)
	data := &relayDataConn{}
	data.Conn, dataErr = u.options.Dial(withRelayDialRole(attemptCtx, relayDialData))
	if dataErr == nil {
		client, dataErr = u.handshakeSSH(attemptCtx, data)
	}
	if dataErr == nil {
		stop := context.AfterFunc(attemptCtx, func() { client.Close() })
		registered, _, dataErr = client.SendRequest(registerConnectionHealth, true, nil)
		if !stop() {
			client.Close()
			client = nil
			if dataErr == nil {
				dataErr = attemptCtx.Err()
			}
		} else if dataErr != nil {
			client.Close()
			client = nil
		}
	}
	if dataErr != nil {
		fail(dataErr)
	}

	ctrl := <-controlCh
	if ctx.Err() != nil {
		if client != nil {
			client.Close()
		}
		if ctrl.client != nil {
			ctrl.client.Close()
		}
		return nil, ctx.Err()
	}
	if dataErr != nil || ctrl.err != nil {
		if client != nil {
			client.Close()
		}
		if ctrl.client != nil {
			ctrl.client.Close()
		}
		return nil, firstErr
	}

	u.health.Store(client, &macRelayHealth{data: data, client: ctrl.client, registered: registered})
	forwarded := client.HandleChannelOpen("forwarded-tcpip")
	go func() {
		for channel := range forwarded {
			go u.relayReverseChannel(client, channel)
		}
	}()
	return client, nil
}

// Each inner SSH connection is a byte stream on the existing resident link;
// this does not create another Mac-to-cloud gateway connection or daemon.
func (u *macUpstream) dialSSH(ctx context.Context) (*gossh.Client, error) {
	conn, err := u.options.Dial(ctx)
	if err != nil {
		return nil, err
	}
	return u.handshakeSSH(ctx, conn)
}

func (u *macUpstream) handshakeSSH(ctx context.Context, conn net.Conn) (*gossh.Client, error) {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	connection, channels, requests, err := gossh.NewClientConn(conn, "fennec-mac", &gossh.ClientConfig{
		User:            "fennec",
		Auth:            []gossh.AuthMethod{gossh.PublicKeys(u.options.Identity)},
		HostKeyCallback: gossh.FixedHostKey(u.options.MacHostKey),
	})
	if !stop() {
		if err == nil {
			connection.Close()
		} else {
			conn.Close()
		}
		return nil, ctx.Err()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return gossh.NewClient(connection, channels, requests), nil
}

// watch keeps the connection alive and forgets it once it ends, so the next
// session dials again.
func (u *macUpstream) watch(client *gossh.Client, ended chan struct{}) {
	defer u.closeHealth(client)
	go func() {
		client.Wait()
		close(ended)
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ended:
			u.invalidate(client)
			return
		case <-ticker.C:
			if !u.probeHealth(client, ended) {
				u.invalidate(client)
				return
			}
		case <-u.ctx.Done():
			return
		}
	}
}

// fill keeps relayPoolSize session channels open on the Mac.
func (u *macUpstream) fill(client *gossh.Client) {
	u.mu.Lock()
	if u.filling == client || u.client != client || u.closed {
		u.mu.Unlock()
		return
	}
	u.filling = client
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		if u.filling == client {
			u.filling = nil
		}
		u.mu.Unlock()
	}()
	for len(u.pool) < cap(u.pool) {
		channel, requests, err := client.OpenChannel("session", nil)
		if err != nil {
			if !channelRejected(err) {
				u.invalidate(client)
			}
			return
		}
		// Serialize publication with close: a channel opened during shutdown
		// must not be left in the pool after close has drained it.
		u.mu.Lock()
		if u.closed || u.client != client {
			u.mu.Unlock()
			channel.Close()
			return
		}
		select {
		case u.pool <- pooledSession{client: client, channel: channel, requests: requests}:
			u.mu.Unlock()
		default:
			u.mu.Unlock()
			channel.Close()
			return
		}
	}
}

// session returns an open session channel on the Mac: a waiting one when
// there is one, otherwise a new one.
func (u *macUpstream) session() (gossh.Channel, <-chan *gossh.Request, error) {
	client, err := u.connect()
	if err != nil {
		return nil, nil, err
	}
	for {
		select {
		case pooled := <-u.pool:
			if pooled.client != client || u.clientDead(client) {
				pooled.channel.Close()
				if pooled.client == client {
					u.invalidate(client)
					client, err = u.connect()
					if err != nil {
						return nil, nil, err
					}
				}
				continue
			}
			go u.fill(client)
			return pooled.channel, pooled.requests, nil
		default:
			go u.fill(client)
			return u.openChannel(client, "session", nil)
		}
	}
}

func (u *macUpstream) clientDead(client *gossh.Client) bool {
	if value, ok := u.health.Load(client); ok && value.(*macRelayHealth).data.ended.Load() {
		return true
	}
	u.mu.Lock()
	var ended chan struct{}
	if u.client == client {
		ended = u.clientEnded
	} else {
		u.mu.Unlock()
		return true
	}
	u.mu.Unlock()
	if ended == nil {
		return false
	}
	select {
	case <-ended:
		return true
	default:
		return false
	}
}

func channelRejected(err error) bool {
	var rejected *gossh.OpenChannelError
	return errors.As(err, &rejected)
}

// invalidate fences one failed generation immediately. Waiting for the watch
// goroutine alone lets a concurrent command reuse a connection that just died.
func (u *macUpstream) invalidate(client *gossh.Client) {
	u.mu.Lock()
	closeDownstream := u.client == client && u.forwardUsed
	if u.client == client {
		u.client = nil
		u.clientEnded = nil
	}
	u.mu.Unlock()
	client.Close()
	u.closeHealth(client)
	u.drainPool(client)
	if closeDownstream && u.downstream != nil {
		u.downstream.Close()
	}
}

func (u *macUpstream) drainPool(client *gossh.Client) {
	for range cap(u.pool) {
		select {
		case pooled := <-u.pool:
			if pooled.client == client {
				pooled.channel.Close()
				continue
			}
			select {
			case u.pool <- pooled:
			default:
				pooled.channel.Close()
			}
		default:
			return
		}
	}
}

// A failed channel open has sent no exec/shell/subsystem request. Reconnect
// once at this boundary only; never replay a command after forwarding begins.
// An explicit channel rejection is not evidence that the connection died.
func (u *macUpstream) openChannel(client *gossh.Client, kind string, data []byte) (gossh.Channel, <-chan *gossh.Request, error) {
	channel, requests, err := client.OpenChannel(kind, data)
	if err == nil || channelRejected(err) || u.ctx.Err() != nil {
		return channel, requests, err
	}
	u.invalidate(client)
	client, err = u.connect()
	if err != nil {
		return nil, nil, err
	}
	channel, requests, err = client.OpenChannel(kind, data)
	if err != nil && !channelRejected(err) {
		u.invalidate(client)
	}
	return channel, requests, err
}

func (u *macUpstream) close() {
	u.closeLanes()
	u.mu.Lock()
	u.closed = true
	client := u.client
	u.client = nil
	u.mu.Unlock()
	if client != nil {
		client.Close()
	}
	u.health.Range(func(key, _ any) bool { u.closeHealth(key.(*gossh.Client)); return true })
	for {
		select {
		case pooled := <-u.pool:
			pooled.channel.Close()
		default:
			return
		}
	}
}

// relaySession carries one ssh session to the Mac. The local channel is
// accepted at once, so the client's requests are already on their way while
// a channel on the Mac is taken.
func (u *macUpstream) relaySession(incoming gossh.NewChannel) {
	local, localRequests, err := incoming.Accept()
	if err != nil {
		return
	}
	defer local.Close()
	lane, release := u.acquireLane()
	defer release()
	remote, remoteRequests, err := lane.session()
	if err != nil {
		// Answer like a server whose command failed, so ssh prints the reason
		// and exits 255 as it does for an unreachable host.
		for request := range localRequests {
			if request.WantReply {
				request.Reply(true, nil)
			}
			switch request.Type {
			case "exec", "shell", "subsystem":
				go gossh.DiscardRequests(localRequests)
				io.WriteString(local.Stderr(), "Fennec: could not open the Mac relay connection: "+err.Error()+"\n")
				local.SendRequest("exit-status", false, gossh.Marshal(struct{ Status uint32 }{255}))
				local.CloseWrite()
				return
			}
		}
		return
	}
	defer remote.Close()
	relayStreams(local, localRequests, remote, remoteRequests)
}

// relayChannel carries a forwarded TCP connection (ssh -L/-D).
func (u *macUpstream) relayChannel(incoming gossh.NewChannel) {
	lane, release := u.acquireLane()
	defer release()
	client, err := lane.connect()
	if err != nil {
		incoming.Reject(gossh.ConnectionFailed, "this Mac is not reachable")
		return
	}
	remote, remoteRequests, err := lane.openChannel(client, incoming.ChannelType(), incoming.ExtraData())
	if err != nil {
		var open *gossh.OpenChannelError
		if errors.As(err, &open) {
			incoming.Reject(open.Reason, open.Message)
		} else {
			incoming.Reject(gossh.ConnectionFailed, "this Mac is not reachable")
		}
		return
	}
	defer remote.Close()
	local, localRequests, err := incoming.Accept()
	if err != nil {
		return
	}
	defer local.Close()
	relayStreams(local, localRequests, remote, remoteRequests)
}

// relayStreams copies data, stderr, EOF and channel requests both ways until
// the Mac closes the channel or the client goes away.
func relayStreams(local gossh.Channel, localRequests <-chan *gossh.Request, remote gossh.Channel, remoteRequests <-chan *gossh.Request) {
	var requestReply sync.Mutex
	inputDone := make(chan struct{})
	go func() {
		// Requests keep their order; one awaiting a reply holds the next.
		for request := range localRequests {
			requestReply.Lock()
			ok, err := remote.SendRequest(request.Type, request.WantReply, request.Payload)
			if request.WantReply {
				request.Reply(ok && err == nil, nil)
			}
			requestReply.Unlock()
		}
		// Channel close can arrive before io.Copy drains its buffered data.
		// Preserve that final data before propagating the close to the peer.
		<-inputDone
		remote.Close()
	}()
	go func() {
		io.Copy(remote, local)
		remote.CloseWrite()
		close(inputDone)
	}()
	var output sync.WaitGroup
	outputDone := make(chan struct{})
	output.Add(2)
	go func() { defer output.Done(); io.Copy(local, remote) }()
	go func() { defer output.Done(); io.Copy(local.Stderr(), remote.Stderr()) }()
	go func() {
		output.Wait()
		// TCP peers may wait for EOF before sending a response. Forward the
		// half-close without waiting for the remote channel to close entirely.
		local.CloseWrite()
		close(outputDone)
	}()
	for request := range remoteRequests { // exit-status, exit-signal, keepalives
		if request.Type == "exit-status" || request.Type == "exit-signal" {
			// sshd sends output, EOF, then the status; the Mac's reaches the
			// relay while output may still be buffered for a slow client. A
			// client can finish on the status (OpenSSH multiplexing does), so
			// pass it on only after all output and EOF, or the tail is lost.
			<-outputDone
		}
		ok, err := local.SendRequest(request.Type, request.WantReply, request.Payload)
		if request.WantReply {
			request.Reply(ok && err == nil, nil)
		}
	}
	<-outputDone
	// A fast command can close the remote channel while its exec reply is
	// still being forwarded. Send that reply before closing the local side,
	// or the client reports EOF instead of accepting the command's result.
	requestReply.Lock()
	defer requestReply.Unlock()
}

// EnsureRelayHostKey creates the relay's host key and the known_hosts file
// the alias uses to verify it.
func EnsureRelayHostKey(dir string) error {
	path := filepath.Join(dir, relayHostKeyFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		_, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return err
		}
		block, err := gossh.MarshalPrivateKey(private, "Fennec Mac relay")
		if err != nil {
			return err
		}
		data = pem.EncodeToMemory(block)
		if err := atomicAliasWrite(path, data); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	signer, err := gossh.ParsePrivateKey(data)
	if err != nil {
		return err
	}
	known := relayHostKeyAlias + " " + string(gossh.MarshalAuthorizedKey(signer.PublicKey()))
	if existing, err := os.ReadFile(filepath.Join(dir, relayKnownHostsFile)); err == nil && string(existing) == known {
		return nil
	}
	return atomicAliasWrite(filepath.Join(dir, relayKnownHostsFile), []byte(known))
}

// stdioConn presents ProxyCommand stdio as a connection.
type stdioConn struct {
	io.Reader
	io.WriteCloser
}

type stdioAddr struct{}

func (stdioAddr) Network() string { return "stdio" }
func (stdioAddr) String() string  { return "stdio" }

func (stdioConn) LocalAddr() net.Addr              { return stdioAddr{} }
func (stdioConn) RemoteAddr() net.Addr             { return stdioAddr{} }
func (stdioConn) SetDeadline(time.Time) error      { return nil }
func (stdioConn) SetReadDeadline(time.Time) error  { return nil }
func (stdioConn) SetWriteDeadline(time.Time) error { return nil }
func (conn stdioConn) Close() error {
	// Closing stdout alone leaves NewServerConn or the SSH reader blocked on
	// stdin. Real ProxyCommand input is an *os.File and must be closed too.
	var readErr error
	if input, ok := conn.Reader.(io.Closer); ok {
		readErr = input.Close()
	}
	return errors.Join(readErr, conn.WriteCloser.Close())
}
