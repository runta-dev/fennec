package localssh

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A protocol revision, not a binary hash: compatible builds reuse the service.
const relayRevision = "go-relay-v2"
const legacyRelayRevision = "go-relay-v1"

const cloudBridgeIdleLimit = 30 * time.Second

type parkedRelayBridge struct {
	net.Conn
	parkedAt time.Time
}

func retireIdleRelayBridge(parked []parkedRelayBridge, now time.Time) []parkedRelayBridge {
	if len(parked) > 1 && now.Sub(parked[0].parkedAt) >= cloudBridgeIdleLimit {
		parked[0].SetWriteDeadline(time.Now().Add(100 * time.Millisecond))
		parked[0].Write([]byte{'R'})
		parked[0].Close()
		return parked[1:]
	}
	return parked
}

type relayState struct {
	Bridge   int    `json:"bridge_port"`
	Agent    int    `json:"agent_port"`
	PID      int    `json:"pid"`
	Revision string `json:"revision"`
}

// EnsureRelay serializes repair and never signals a process without checking its
// device-specific command line. It also migrates the legacy Python service.
func EnsureRelay(ctx context.Context, home, device string, force ...bool) (LinkBootstrapResult, error) {
	return EnsureRelayProtocol(ctx, home, device, relayRevision, force...)
}

func EnsureRelayProtocol(ctx context.Context, home, device, revision string, force ...bool) (LinkBootstrapResult, error) {
	if revision != relayRevision && revision != legacyRelayRevision {
		return LinkBootstrapResult{}, fmt.Errorf("unsupported relay revision")
	}
	if !deviceIDPattern.MatchString(device) {
		return LinkBootstrapResult{}, fmt.Errorf("invalid device")
	}
	base := filepath.Join(home, ".local/fennec/relay-"+device)
	if err := os.MkdirAll(base, 0700); err != nil {
		return LinkBootstrapResult{}, err
	}
	lock, err := os.OpenFile(filepath.Join(base, "setup.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return LinkBootstrapResult{}, err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK {
			return LinkBootstrapResult{}, err
		}
		select {
		case <-ctx.Done():
			return LinkBootstrapResult{}, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	current, err := inspectExistingRelay(ctx, home, device, os.ReadFile)
	if err != nil {
		return current, err
	}
	if current.Ready && current.Revision == revision && (len(force) == 0 || !force[0]) {
		return current, nil
	}
	path := filepath.Join(base, "state.json")
	raw, readErr := os.ReadFile(path)
	if readErr == nil {
		var state relayState
		if json.Unmarshal(raw, &state) != nil || state.PID <= 1 {
			return current, fmt.Errorf("invalid relay state")
		}
		args, e := os.ReadFile(filepath.Join("/proc", strconv.Itoa(state.PID), "cmdline"))
		if e == nil && len(args) > 0 {
			if !relayProcessMatches(args, base, device) {
				return current, fmt.Errorf("relay process identity mismatch")
			}
			appendRelayLog(base, fmt.Sprintf("repair: stopping relay-serve %d (ready=%v, forced=%v)", state.PID, current.Ready, len(force) > 0 && force[0]))
			if e = syscall.Kill(state.PID, syscall.SIGTERM); e != nil && e != syscall.ESRCH {
				return current, e
			}
			// The new service uses fresh ephemeral ports; old streams are already
			// unhealthy. Do not wait for unrelated sessions or stop the resident.
		} else if e != nil && !os.IsNotExist(e) {
			return current, e
		}
	} else if !os.IsNotExist(readErr) {
		return current, readErr
	}
	if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
		return current, err
	}
	logFile, err := os.OpenFile(filepath.Join(base, "log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return current, err
	}
	defer logFile.Close()
	binary := filepath.Join(home, ".local/fennec/bin/fennec-terminal")
	child := exec.Command(binary, "relay-serve", device, revision)
	child.Env = append(os.Environ(), "HOME="+home)
	child.Stdout = logFile
	child.Stderr = logFile
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = child.Start(); err != nil {
		return current, err
	}
	go child.Wait()
	for {
		current, err = inspectExistingRelay(ctx, home, device, os.ReadFile)
		if err != nil || current.Ready {
			return current, err
		}
		select {
		case <-ctx.Done():
			return current, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func relayProcessMatches(raw []byte, base, device string) bool {
	args := splitRelayArgs(raw)
	binary := filepath.Join(filepath.Dir(base), "bin/fennec-terminal")
	validRevision := len(args) == 4 || (len(args) == 5 && (string(args[3]) == relayRevision || string(args[3]) == legacyRelayRevision))
	return (validRevision && string(args[0]) == binary && string(args[1]) == "relay-serve" && string(args[2]) == device) ||
		(containsArg(args, filepath.Join(base, "relay.py")) && containsArg(args, "--state") && containsArg(args, filepath.Join(base, "state.json")))
}

// ServeRelay owns only loopback byte forwarding; SSH authentication stays on Mac.
func ServeRelay(ctx context.Context, home, device string, revisions ...string) error {
	revision := relayRevision
	if len(revisions) > 0 {
		revision = revisions[0]
	}
	if revision != relayRevision && revision != legacyRelayRevision {
		return fmt.Errorf("unsupported relay revision")
	}
	if !deviceIDPattern.MatchString(device) {
		return fmt.Errorf("invalid device")
	}
	bridges, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer bridges.Close()
	agents, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer agents.Close()
	base := filepath.Join(home, ".local/fennec/relay-"+device)
	state := relayState{bridges.Addr().(*net.TCPAddr).Port, agents.Addr().(*net.TCPAddr).Port, os.Getpid(), revision}
	raw, _ := json.Marshal(state)
	if err = os.WriteFile(filepath.Join(base, "state.json.next"), raw, 0600); err != nil {
		return err
	}
	if err = os.Rename(filepath.Join(base, "state.json.next"), filepath.Join(base, "state.json")); err != nil {
		return err
	}
	relayLog("relay-serve %d started: bridge %d, agent %d", state.PID, state.Bridge, state.Agent)
	err = serveRelayListeners(ctx, bridges, agents, revision)
	relayLog("relay-serve %d stopped: %v", state.PID, relayStopReason(ctx, err))
	if ctx.Err() != nil {
		// SIGTERM from a repair is the normal end, not an accept failure.
		return nil
	}
	return err
}

// relayLog appends one timestamped line to the relay log (the service's
// stderr), so restarts can be matched with link failures.
func relayLog(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "%s "+format+"\n", append([]any{time.Now().UTC().Format(time.RFC3339Nano)}, args...)...)
}

func relayStopReason(ctx context.Context, err error) string {
	if ctx.Err() != nil {
		return "signaled"
	}
	return fmt.Sprint(err)
}

func serveRelayListeners(ctx context.Context, bridges, agents net.Listener, revisions ...string) error {
	acknowledged := len(revisions) == 0 || revisions[0] == relayRevision
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { bridges.Close(); agents.Close() })
	defer stop()
	var mu sync.Mutex
	var parked []parkedRelayBridge
	wake := make(chan struct{}, 1)
	var workers sync.WaitGroup
	defer func() {
		cancel()
		workers.Wait()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range parked {
			c.Close()
		}
	}()
	workers.Add(1)
	go func() {
		defer workers.Done()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				mu.Lock()
				if acknowledged {
					parked = retireIdleRelayBridge(parked, now)
				}
				mu.Unlock()
			}
		}
	}()
	workers.Add(1)
	go func() {
		defer workers.Done()
		for {
			c, e := bridges.Accept()
			if e != nil {
				cancel()
				return
			}
			mu.Lock()
			live := parked[:0]
			for _, p := range parked {
				if idleRelayAlive(p.Conn) {
					live = append(live, p)
				} else {
					p.Close()
				}
			}
			parked = live
			if len(parked) >= 16 {
				parked[0].Close()
				parked = parked[1:]
			}
			parked = append(parked, parkedRelayBridge{Conn: c, parkedAt: time.Now()})
			mu.Unlock()
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}()
	capacity := make(chan struct{}, maxRelayConnections)
	var sequence uint64
	for {
		agent, e := agents.Accept()
		if e != nil {
			return e
		}
		sequence++
		id := sequence
		select {
		case capacity <- struct{}{}:
		default:
			relayLog("conn %d refused: %d connections at capacity", id, maxRelayConnections)
			agent.Close()
			continue
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			defer func() { <-capacity }()
			defer agent.Close()
			accepted := time.Now()
			claim, cancelClaim := context.WithTimeout(ctx, 5*time.Second)
			defer cancelClaim()
			var bridge net.Conn
			for bridge == nil {
				if claim.Err() != nil {
					return
				}
				mu.Lock()
				for len(parked) > 0 {
					p := parked[0]
					parked = parked[1:]
					if idleRelayAlive(p.Conn) {
						bridge = p.Conn
						break
					}
					p.Close()
				}
				mu.Unlock()
				if bridge != nil {
					if !acknowledged {
						bridge.SetWriteDeadline(time.Now().Add(time.Second))
						_, err := bridge.Write([]byte{'F'})
						bridge.SetWriteDeadline(time.Time{})
						if err == nil {
							break
						}
						bridge.Close()
						bridge = nil
						continue
					}
					if err := claimRelayBridge(claim, bridge); err == nil {
						break
					} else {
						relayLog("conn %d ignored stale bridge before forwarding: %v", id, err)
					}
					bridge.Close()
					bridge = nil
					continue
				}
				select {
				case <-claim.Done():
					mu.Lock()
					waiting := len(parked)
					mu.Unlock()
					relayLog("conn %d dropped: no Mac bridge within %s (parked %d)", id, time.Since(accepted).Round(time.Millisecond), waiting)
					return
				case <-wake:
				}
			}
			cancelClaim()
			claimed := time.Since(accepted)
			defer bridge.Close()
			stop := context.AfterFunc(ctx, func() { agent.Close(); bridge.Close() })
			defer stop()
			done := make(chan struct{})
			var up int64
			go func() { up, _ = io.Copy(bridge, agent); bridge.(*net.TCPConn).CloseWrite(); close(done) }()
			down, downErr := io.Copy(agent, bridge)
			agent.(*net.TCPConn).CloseWrite()
			<-done
			// Slow claims and errors only: a healthy relay stays quiet.
			if claimed > time.Second || downErr != nil {
				relayLog("conn %d ended after %s (claim %s, up %d B, down %d B, err %v)", id, time.Since(accepted).Round(time.Millisecond), claimed.Round(time.Millisecond), up, down, downErr)
			}
		}()
	}
}

func claimRelayBridge(ctx context.Context, bridge net.Conn) error {
	deadline := time.Now().Add(3 * time.Second)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	bridge.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { bridge.Close() })
	defer stop()
	if _, err := bridge.Write([]byte{'H'}); err != nil {
		return err
	}
	var reply [1]byte
	if _, err := io.ReadFull(bridge, reply[:]); err != nil {
		return err
	}
	if reply[0] != 'A' {
		return fmt.Errorf("invalid bridge claim acknowledgement")
	}
	if !stop() {
		return ctx.Err()
	}
	return bridge.SetDeadline(time.Time{})
}

func idleRelayAlive(c net.Conn) bool {
	tcp, ok := c.(*net.TCPConn)
	if !ok {
		return false
	}
	raw, e := tcp.SyscallConn()
	if e != nil {
		return false
	}
	alive := false
	e = raw.Control(func(fd uintptr) {
		var b [1]byte
		_, _, err := unix.Recvfrom(int(fd), b[:], unix.MSG_PEEK|unix.MSG_DONTWAIT)
		alive = err == unix.EAGAIN || err == unix.EWOULDBLOCK
	})
	return e == nil && alive
}

func appendRelayLog(base, line string) {
	file, err := os.OpenFile(filepath.Join(base, "log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), line)
}
