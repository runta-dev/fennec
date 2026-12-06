package localssh

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

// DialExistingRelay accepts a paired device, never a caller-provided port or
// filesystem path. Validate the recorded process before reaching its loopback
// bridge. The inner SSH layer still verifies the Mac key and authorizes commands.
func DialExistingRelay(ctx context.Context, home, device string) (net.Conn, error) {
	if !deviceIDPattern.MatchString(device) {
		return nil, fmt.Errorf("invalid relay device")
	}
	state, err := inspectExistingRelay(ctx, home, device, os.ReadFile)
	if err != nil {
		return nil, err
	}
	if !state.Ready {
		return nil, fmt.Errorf("device relay is not ready")
	}
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(state.BridgePort)))
}

// bridgeIdleLimit bounds how long a parked bridge waits for the cloud relay to
// claim it before it is closed and reopened. A variable for tests.
var bridgeIdleLimit = 60 * time.Second

// relayFlushGrace is how long a draining relay lets an active stream deliver
// what the Mac already wrote (a command's last output and exit status) before
// closing it (FEN-828).
var relayFlushGrace = time.Second

// serveResidentRelay preserves parked-bridge capacity, cancellation and local
// SSH authentication while carrying bytes through the prioritized resident
// protocol. A stopped link closes only its streams, never the shared transport.
func serveResidentRelay(ctx context.Context, dial func(context.Context) (net.Conn, error), local string, observers ...func(string, error)) error {
	return serveResidentRelayWithDrain(ctx, dial, local, nil, observers...)
}

func serveResidentRelayWithDrain(ctx context.Context, dial func(context.Context) (net.Conn, error), local string, drain *RelayDrain, observers ...func(string, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idleCtx, cancelIdle := context.WithCancel(ctx)
	defer cancelIdle()
	if drain != nil {
		go func() {
			select {
			case <-drain.Channel():
				// Close idle parked bridges so no new commands land on this
				// retiring daemon, while keeping active forward() streams open.
				cancelIdle()
			case <-idleCtx.Done():
			}
		}()
	}
	var workers sync.WaitGroup
	active := make(chan struct{}, maxRelayConnections)
	report := func(phase string, err error) {
		if ctx.Err() == nil && idleCtx.Err() == nil {
			for _, observe := range observers {
				if observe != nil {
					observe(phase, err)
				}
			}
		}
	}
	// bridgeClosed logs one parked bridge ending outside a shutdown or drain,
	// with the stream's bridge= ID that the cloud terminal serve logs too, so
	// the two sides can be joined to tell who closed it (FEN-1049). Call it
	// before closing remote, or the local close is reported as the cause.
	bridgeClosed := func(phase string, remote net.Conn, err error) {
		if ctx.Err() != nil || idleCtx.Err() != nil {
			return
		}
		if diagnosed, ok := remote.(interface{ BridgeDiagnostics() string }); ok {
			log.Printf("device relay bridge closed: phase=%s %s wait_err=%v", phase, diagnosed.BridgeDiagnostics(), err)
		}
	}
	forward := func(remote net.Conn) {
		defer workers.Done()
		defer func() { <-active }()
		defer remote.Close()
		target, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", local)
		if err != nil {
			report("local_dial", err)
			return
		}
		defer target.Close()
		done := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			// Retiring after a drain: the command finished, but its exit status
			// may still be on its way to the client. Tell the local server the
			// client is done and let it flush, then close.
			if drain.Draining() {
				closeWrite(target)
				select {
				case <-done:
				case <-time.After(relayFlushGrace):
				}
			}
			target.Close()
			remote.Close()
		})
		defer stop()
		go func() { io.Copy(remote, target); remote.Close(); close(done) }()
		io.Copy(target, remote)
		// Half-close: what the server still sends reaches the client.
		closeWrite(target)
		<-done
	}
	for range parkedBridges {
		workers.Add(1)
		go func() {
			defer workers.Done()
			delay := 100 * time.Millisecond
			retry := func(phase string, err error) bool {
				report(phase, err)
				timer := time.NewTimer(delay)
				defer timer.Stop()
				delay = min(2*delay, 2*time.Second)
				select {
				case <-idleCtx.Done():
					return false
				case <-timer.C:
					return true
				}
			}
			for idleCtx.Err() == nil {
				opening, stopOpening := context.WithTimeout(idleCtx, 10*time.Second)
				remote, err := dial(opening)
				stopOpening()
				if err != nil {
					if !retry("bridge_open", err) {
						return
					}
					continue
				}
				stop := context.AfterFunc(idleCtx, func() { remote.Close() })
				// A parked bridge must not wait forever: if its stream stops
				// delivering (the cloud's claim never arrives), nothing errors and
				// the pool drains for good. Recycle idle bridges instead.
				idle := time.AfterFunc(bridgeIdleLimit, func() { remote.Close() })
				var marker [1]byte
				_, err = io.ReadFull(remote, marker[:])
				stop()
				if !idle.Stop() {
					// Expired while idle: replace it at once. Not a failure, but
					// the cloud logs this Mac-side close, so log it here too.
					bridgeClosed("bridge_idle", remote, err)
					remote.Close()
					delay = 100 * time.Millisecond
					continue
				}
				if err != nil {
					bridgeClosed("bridge_wait", remote, err)
					remote.Close()
					// One lost idle bridge is not a failure of active streams or
					// the Mac. Replace it through the shared resident recovery path.
					if !retry("bridge_wait", err) {
						return
					}
					continue
				}
				if marker[0] != 'F' && marker[0] != 'H' {
					if marker[0] != 'R' {
						bridgeClosed("bridge_marker", remote, fmt.Errorf("invalid bridge marker"))
					}
					remote.Close()
					if marker[0] == 'R' {
						delay = 100 * time.Millisecond
						continue
					}
					if !retry("bridge_marker", fmt.Errorf("invalid bridge marker")) {
						return
					}
					continue
				}
				if marker[0] == 'H' {
					if err := acknowledgeRelayClaim(ctx, remote); err != nil {
						bridgeClosed("bridge_ack", remote, err)
						remote.Close()
						if !retry("bridge_ack", err) {
							return
						}
						continue
					}
				}
				delay = 100 * time.Millisecond
				select {
				case active <- struct{}{}:
					workers.Add(1)
					go forward(remote)
				default:
					remote.Close()
				}
			}
		}()
	}
	<-ctx.Done()
	workers.Wait()
	return fmt.Errorf("device relay disconnected")
}

// closeWrite half-closes a TCP connection, or closes any other.
func closeWrite(conn net.Conn) {
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.CloseWrite()
		return
	}
	conn.Close()
}
