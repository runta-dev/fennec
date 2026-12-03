package cli

import (
	"context"
	"fennec/internal/connectivity"
	"fennec/internal/controlplane"
	"fennec/internal/launcher"
	"fennec/internal/launchprofile"
	"fennec/internal/terminalstream"
	"golang.org/x/crypto/ssh"
	"strconv"
	"sync"
	"time"
)

type terminalChannel struct {
	onListing       func(context.Context, []byte)
	ctx             context.Context
	network         *connectivity.Monitor
	shared          *launcher.SharedConnection
	preparedSSH     *ssh.Client
	connect         func(context.Context) (*ssh.Client, error)
	home, runtimeID string
	mu              sync.Mutex
	pending         chan struct{}
	transport       *terminalstream.Transport
	service         *fenSessionService
	err             error
	generation      uint64
	// downSince is when the channel last lost a usable transport; zero while
	// one is connected. It distinguishes a brief reconnect from a computer
	// that stays unreachable.
	downSince        time.Time
	connectionFailed bool
}

func (channel *terminalChannel) start() <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			channel.mu.Lock()
			pending := channel.pending
			channel.mu.Unlock()
			if pending != nil {
				<-pending
			}
			channel.mu.Lock()
			transport := channel.transport
			channel.mu.Unlock()
			if transport != nil {
				transport.Abort()
			}
		}()
		for {
			if channel.network != nil {
				if !channel.network.Online() {
					if transport := channel.peekAlive(); transport != nil {
						transport.Suspend()
					}
				}
				if channel.network.WaitOnline(channel.ctx) != nil {
					return
				}
			}
			var netChanged <-chan struct{}
			if channel.network != nil {
				netChanged = channel.network.Changes()
			}
			transport, _ := channel.get(channel.ctx)
			var disconnected <-chan struct{}
			if transport != nil {
				disconnected = transport.Done()
			}
			timer := time.NewTimer(5 * time.Second)
			select {
			case <-channel.ctx.Done():
				timer.Stop()
				return
			case <-netChanged:
				timer.Stop()
				if transport != nil {
					probe, cancel := context.WithTimeout(channel.ctx, topologyProbeTimeout)
					offline := channel.network != nil && !channel.network.Online()
					if offline {
						transport.Suspend()
					} else if !transport.Suspended() && transport.Probe(probe) != nil {
						launchprofile.Record("connection.retired_topology", time.Now(), 0)
						transport.Abort()
					}
					cancel()
				}
			case <-disconnected:
				timer.Stop()
			case <-timer.C:
			}
		}
	}()
	return done
}

func (channel *terminalChannel) peekAlive() *terminalstream.Transport {
	channel.mu.Lock()
	defer channel.mu.Unlock()
	if channel.transport != nil && channel.transport.Alive() {
		return channel.transport
	}
	return nil
}

func (channel *terminalChannel) get(ctx context.Context) (*terminalstream.Transport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if channel.network != nil && !channel.network.Online() {
		channel.mu.Lock()
		transport := channel.transport
		channel.err = connectivity.ErrOffline
		channel.mu.Unlock()
		if transport != nil {
			transport.Suspend()
		}
		return nil, connectivity.ErrOffline
	}
	channel.mu.Lock()
	if channel.pending == nil && channel.transport != nil && channel.transport.Alive() && !channel.transport.Suspended() {
		transport := channel.transport
		channel.mu.Unlock()
		return transport, nil
	}
	if channel.pending == nil && channel.downSince.IsZero() {
		channel.downSince = time.Now()
	}
	if channel.pending == nil {
		previousFailed := channel.transport != nil
		previous := channel.transport
		channel.pending = make(chan struct{})
		pending := channel.pending
		go func() {
			defer launchprofile.Begin("connection.recover")()
			started := time.Now()
			grace := reconnectChangeGrace
			operation, cancel := context.WithTimeout(channel.ctx, 35*time.Second)
			defer cancel()
			if channel.network != nil {
				changed := channel.network.Changes()
				go func() {
					for {
						if !channel.network.Online() {
							cancel()
							return
						}
						select {
						case <-changed:
							if !channel.network.Online() {
								cancel()
								return
							}
							// Ignore rapid macOS AF_ROUTE / RTM_IFINFO bursts while
							// still online so a freshly started reconnect can finish
							// (FEN-726). Only cancel if the attempt has been in flight
							// long enough to be stuck on a stale route.
							if time.Since(started) >= grace {
								cancel()
								return
							}
							changed = channel.network.Changes()
						case <-operation.Done():
							return
						}
					}
				}()
			}
			var transport *terminalstream.Transport
			var err error
			connectionFailed := false
			preserved := false
			if previous != nil && previous.Suspended() && previous.Alive() {
				reused, replacement, recoveryErr := raceConnectionRecovery(operation, func(probe context.Context) error {
					defer launchprofile.Begin("connection.resume_existing")()
					return previous.Resume(probe)
				}, channel.connect, func(client *ssh.Client) { client.Close() })
				if reused {
					transport = previous
					launchprofile.Record("connection.reused_after_outage", time.Now(), 0)
				} else if operation.Err() != nil && channel.ctx.Err() == nil && previous.Alive() {
					// Wi-Fi/VPN changes arrive as a burst of routing events. A
					// canceled attempt says nothing about the retained TCP socket.
					// Keep it for the next route snapshot instead of destroying it.
					previous.Suspend()
					transport, err, preserved = previous, operation.Err(), true
					if replacement != nil {
						replacement.Close()
					}
					launchprofile.Record("connection.preserved_topology_change", time.Now(), 0)
				} else {
					previous.Abort()
					channel.preparedSSH, err = replacement, recoveryErr
					connectionFailed = recoveryErr != nil
				}
				previousFailed = false
			}
			if transport == nil && previousFailed && channel.preparedSSH != nil {
				channel.preparedSSH.Close()
				channel.preparedSSH = nil
			}
			if transport == nil && err == nil && channel.preparedSSH == nil && channel.connect != nil {
				channel.preparedSSH, err = channel.connect(operation)
				connectionFailed = err != nil
			}
			if transport == nil && err == nil && channel.preparedSSH != nil {
				transport, err = terminalstream.StartSSHContext(operation, channel.preparedSSH, `"$HOME/.local/fennec/bin/fennec-terminal" serve --protocol=`+strconv.Itoa(terminalstream.ProtocolVersion))
				if err != nil {
					channel.preparedSSH.Close()
					channel.preparedSSH = nil
				}
			}
			if transport != nil {
				if err != nil && transport != nil && !preserved {
					transport.Close()
					transport = nil
				}
			}
			channel.mu.Lock()
			channel.transport = transport
			channel.connectionFailed = connectionFailed
			if err == nil && transport != nil {
				channel.generation++
			}
			channel.err = err
			channel.pending = nil
			close(pending)
			channel.mu.Unlock()
			if err == nil && transport != nil {
				// Publish first, then signal readiness. Otherwise a fast local
				// client can consume the wake before the new transport is visible.
				// Authorized requests may still be queued before the ready frame.
				go func() {
					readyCtx, cancel := context.WithTimeout(channel.ctx, 35*time.Second)
					defer cancel()
					if transport.Ready(readyCtx) != nil {
						transport.Abort()
						return
					}
					channel.mu.Lock()
					current := channel.transport == transport && channel.ctx.Err() == nil && channel.pending == nil && transport.IsReady()
					if current {
						channel.downSince = time.Time{}
						channel.err = nil
					}
					channel.mu.Unlock()
					if current {
						notifyConnectionReady(channel.home)
					}
				}()
			}
		}()
	}
	pending := channel.pending
	channel.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-pending:
	}
	channel.mu.Lock()
	defer channel.mu.Unlock()
	if channel.err != nil {
		return nil, channel.err
	}
	return channel.transport, channel.err
}

// unreachableAfter is how long the cloud computer may stay unreachable before
// the channel reports it, so an ordinary reconnect never changes the state.
const unreachableAfter = 15 * time.Second

// topologyProbeTimeout is how long a live-transport probe waits after a local
// route change before retiring the connection; 4 s absorbs transient cloud
// egress congestion while still retiring a dead socket quickly (FEN-726).
var topologyProbeTimeout = 4 * time.Second

// reconnectChangeGrace prevents online macOS AF_ROUTE / RTM_IFINFO bursts from
// repeatedly canceling an in-flight reconnect before it can complete (FEN-726).
var reconnectChangeGrace = 4 * time.Second

func (channel *terminalChannel) connectionStatus(now time.Time) string {
	if channel.network != nil && !channel.network.Online() {
		return "offline"
	}
	channel.mu.Lock()
	defer channel.mu.Unlock()
	if channel.transport != nil && channel.transport.IsReady() && channel.pending == nil {
		return "ready"
	}
	if channel.downSince.IsZero() || now.Sub(channel.downSince) < unreachableAfter {
		return "connecting"
	}
	if channel.err == nil && (channel.transport == nil || channel.transport.Alive()) {
		return "connecting"
	}
	if channel.connectionFailed {
		return "unreachable"
	}
	return "session_unavailable"
}

func (s *daemonServices) cloudConnection(epoch uint64) string {
	s.mu.Lock()
	channel, current := s.channel, s.epoch
	s.mu.Unlock()
	if channel == nil || current != epoch {
		return ""
	}
	return channel.connectionStatus(time.Now())
}

func (s *daemonServices) runningTerminal(epoch uint64, runtimeID string) *controlplane.TerminalStatus {
	s.mu.Lock()
	channel, current := s.channel, s.epoch
	s.mu.Unlock()
	if channel == nil || current != epoch || channel.runtimeID != runtimeID {
		return nil
	}
	transport := channel.peekAlive()
	if transport == nil {
		return nil
	}
	build, ok := transport.RunningBuild()
	if !ok {
		return nil
	}
	return &controlplane.TerminalStatus{Version: build.Version, SHA256: build.SHA256, Source: "running"}
}
