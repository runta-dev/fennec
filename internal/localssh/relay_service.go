package localssh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// A protocol revision, not a binary hash: compatible builds reuse the service.
const relayRevision = "go-relay-v2"
const legacyRelayRevision = "go-relay-v1"

const cloudBridgeIdleLimit = 30 * time.Second

// relayLogMaxBytes caps a single relay log file before rotating it to log.1,
// keeping two generations (<= 64 MiB) so daily 24h sampling never loses recent
// history while preventing unbounded growth during a connection storm.
const relayLogMaxBytes = 32 * 1024 * 1024

var relayLoggerMu sync.Mutex
var relayLogger *rotatingRelayLog

type rotatingRelayLog struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	file     *os.File
	approx   int64
	writes   int
}

func newRotatingRelayLog(path string, maxBytes int64) *rotatingRelayLog {
	return &rotatingRelayLog{path: path, maxBytes: maxBytes}
}

func (r *rotatingRelayLog) WriteLine(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file == nil {
		f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
		if err != nil {
			fmt.Fprint(os.Stderr, line)
			return
		}
		r.file = f
		if info, err := f.Stat(); err == nil {
			r.approx = info.Size()
		}
	}
	if r.maxBytes > 0 && (r.approx >= r.maxBytes || r.writes >= 256) {
		r.writes = 0
		if info, err := os.Stat(r.path); err == nil {
			r.approx = info.Size()
			if info.Size() >= r.maxBytes {
				_ = r.file.Close()
				r.file = nil
				_ = os.Rename(r.path, r.path+".1")
				f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
				if err != nil {
					fmt.Fprint(os.Stderr, line)
					return
				}
				r.file = f
				r.approx = 0
			}
		}
	}
	n, _ := r.file.WriteString(line)
	r.approx += int64(n)
	r.writes++
}

func (r *rotatingRelayLog) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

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
	forced := len(force) > 0 && force[0]
	if current.Ready && current.Revision == revision {
		if forced {
			// A ready same-revision relay is still accepting loopback traffic
			// on both bridge and agent listeners. Never SIGTERM it during a
			// transient probe timeout or version rollout: active forwarding
			// sessions must continue and binary upgrades wait for natural
			// replacement (FEN-955, FEN-1142).
			appendRelayLog(base, fmt.Sprintf("repair: keeping ready relay-serve %d (ready=true, forced=true, reason=already_ready)", current.PID))
		}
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
			reason := "not_ready"
			if current.Ready && current.Revision != revision {
				reason = "revision_mismatch"
			}
			appendRelayLog(base, fmt.Sprintf("repair: stopping relay-serve %d (ready=%v, forced=%v, reason=%s)", state.PID, current.Ready, forced, reason))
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
	binary := filepath.Join(home, ".local/fennec/bin/fennec-server")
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
	validRevision := len(args) == 4 || (len(args) == 5 && (string(args[3]) == relayRevision || string(args[3]) == legacyRelayRevision))
	if validRevision && string(args[1]) == "relay-serve" && string(args[2]) == device {
		// A running relay keeps the argv from before the CLI upgrade.
		bin := filepath.Join(filepath.Dir(base), "bin")
		return string(args[0]) == filepath.Join(bin, "fennec-server") || string(args[0]) == filepath.Join(bin, "fennec-terminal")
	}
	return containsArg(args, filepath.Join(base, "relay.py")) && containsArg(args, "--state") && containsArg(args, filepath.Join(base, "state.json"))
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
	logger := newRotatingRelayLog(filepath.Join(base, "log"), relayLogMaxBytes)
	relayLoggerMu.Lock()
	prevLogger := relayLogger
	relayLogger = logger
	relayLoggerMu.Unlock()
	defer func() {
		relayLoggerMu.Lock()
		if relayLogger == logger {
			relayLogger = prevLogger
		}
		relayLoggerMu.Unlock()
		logger.Close()
	}()
	state := relayState{bridges.Addr().(*net.TCPAddr).Port, agents.Addr().(*net.TCPAddr).Port, os.Getpid(), revision}
	raw, _ := json.Marshal(state)
	if err = os.WriteFile(filepath.Join(base, "state.json.next"), raw, 0600); err != nil {
		return err
	}
	if err = os.Rename(filepath.Join(base, "state.json.next"), filepath.Join(base, "state.json")); err != nil {
		return err
	}
	started := time.Now()
	relayLog("relay-serve %d started: bridge %d, agent %d", state.PID, state.Bridge, state.Agent)
	err = serveRelayListeners(ctx, bridges, agents, revision)
	relayLog("relay-serve %d stopped after %s: %v", state.PID, time.Since(started).Round(time.Millisecond), relayStopReason(ctx, err))
	if ctx.Err() != nil {
		// SIGTERM from a repair is the normal end, not an accept failure.
		return nil
	}
	return err
}

// relayLog appends one timestamped line to the relay log (rotating at
// relayLogMaxBytes when running inside ServeRelay, or writing to stderr in
// standalone tests), so restarts can be matched with link failures.
func relayLog(format string, args ...any) {
	line := fmt.Sprintf("%s "+format+"\n", append([]any{time.Now().UTC().Format(time.RFC3339Nano)}, args...)...)
	relayLoggerMu.Lock()
	logger := relayLogger
	relayLoggerMu.Unlock()
	if logger != nil {
		logger.WriteLine(line)
		return
	}
	fmt.Fprint(os.Stderr, line)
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
			now := time.Now()
			live := parked[:0]
			dead := 0
			var oldestDead time.Duration
			var deadPorts []int
			for _, p := range parked {
				if idleRelayAlive(p.Conn) {
					live = append(live, p)
				} else {
					if age := now.Sub(p.parkedAt); age > oldestDead {
						oldestDead = age
					}
					dead++
					deadPorts = append(deadPorts, relayBridgePort(p.Conn))
					p.Close()
				}
			}
			parked = live
			overflowPort, overflowAge := 0, time.Duration(0)
			if len(parked) >= 16 {
				overflowPort, overflowAge = relayBridgePort(parked[0].Conn), now.Sub(parked[0].parkedAt)
				parked[0].Close()
				parked = parked[1:]
			}
			parked = append(parked, parkedRelayBridge{Conn: c, parkedAt: now})
			remaining := len(parked)
			mu.Unlock()
			if dead > 0 {
				relayLog("parked bridges dropped: count=%d reason=peer_eof oldest_age=%s remaining=%d relay_ports=%s", dead, oldestDead.Round(time.Millisecond), remaining, formatRelayPorts(deadPorts))
			}
			if overflowPort != 0 {
				// Closed without an 'R': the Mac sees bridge_wait EOF, and the
				// cloud serve logs closer=relay_service with this relay_port.
				relayLog("parked bridge closed: reason=overflow relay_port=%d age=%s remaining=%d", overflowPort, overflowAge.Round(time.Millisecond), remaining)
			}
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
				dead := 0
				var oldestDead time.Duration
				var deadPorts []int
				now := time.Now()
				for len(parked) > 0 {
					p := parked[0]
					parked = parked[1:]
					if idleRelayAlive(p.Conn) {
						bridge = p.Conn
						break
					}
					if age := now.Sub(p.parkedAt); age > oldestDead {
						oldestDead = age
					}
					dead++
					deadPorts = append(deadPorts, relayBridgePort(p.Conn))
					p.Close()
				}
				remaining := len(parked)
				mu.Unlock()
				if dead > 0 {
					relayLog("parked bridges dropped: count=%d reason=peer_eof oldest_age=%s remaining=%d relay_ports=%s", dead, oldestDead.Round(time.Millisecond), remaining, formatRelayPorts(deadPorts))
				}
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
						relayLog("conn %d ignored stale bridge before forwarding: relay_port=%d err=%v", id, relayBridgePort(bridge), err)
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
			var upErr error
			var lastSend, lastRecv atomic.Int64
			var firstCloser atomic.Value
			noteCloser := func(side string) {
				firstCloser.CompareAndSwap(nil, side)
			}
			go func() {
				up, upErr = io.Copy(&relayTrackedWriter{w: bridge, last: &lastSend}, agent)
				if ctx.Err() != nil {
					noteCloser("relay_shutdown")
				} else {
					noteCloser("agent")
				}
				bridge.(*net.TCPConn).CloseWrite()
				close(done)
			}()
			down, downErr := io.Copy(&relayTrackedWriter{w: agent, last: &lastRecv}, bridge)
			if ctx.Err() != nil {
				noteCloser("relay_shutdown")
			} else {
				noteCloser("bridge")
			}
			agent.(*net.TCPConn).CloseWrite()
			<-done
			ended := time.Now()
			// Slow claims, errors, and shutdown interruptions only: a healthy relay stays quiet.
			if claimed > time.Second || downErr != nil || upErr != nil || ctx.Err() != nil {
				closer, _ := firstCloser.Load().(string)
				if closer == "" {
					closer = "unknown"
				}
				primaryErr := downErr
				if primaryErr == nil {
					primaryErr = upErr
				}
				reason := classifyRelayCloseReason(ctx.Err(), primaryErr)
				relayLog("conn %d ended after %s (claim %s, closer %s, reason %s, up %d B, down %d B, last_send %s, last_recv %s, err %v)",
					id, ended.Sub(accepted).Round(time.Millisecond), claimed.Round(time.Millisecond),
					closer, reason, up, down,
					formatRelayActivity(lastSend.Load(), ended),
					formatRelayActivity(lastRecv.Load(), ended),
					primaryErr,
				)
			}
		}()
	}
}

// relayBridgePort is a parked bridge's peer port: the cloud terminal serve's
// end of the loopback socket, which it logs as relay_port= with the bridge ID.
func relayBridgePort(c net.Conn) int {
	if tcp, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		return tcp.Port
	}
	return 0
}

func formatRelayPorts(ports []int) string {
	parts := make([]string, len(ports))
	for i, port := range ports {
		parts[i] = strconv.Itoa(port)
	}
	return strings.Join(parts, ",")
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
	logPath := filepath.Join(base, "log")
	if info, err := os.Stat(logPath); err == nil && info.Size() >= relayLogMaxBytes {
		_ = os.Rename(logPath, logPath+".1")
	}
	file, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), line)
}

type relayTrackedWriter struct {
	w    io.Writer
	last *atomic.Int64
}

func (t *relayTrackedWriter) Write(p []byte) (int, error) {
	n, err := t.w.Write(p)
	if n > 0 {
		t.last.Store(time.Now().UnixNano())
	}
	return n, err
}

func classifyRelayCloseReason(ctxErr, ioErr error) string {
	if ctxErr != nil {
		return "relay_shutdown"
	}
	if ioErr == nil {
		return "eof"
	}
	if errors.Is(ioErr, syscall.ECONNRESET) {
		return "upstream_reset"
	}
	if errors.Is(ioErr, syscall.EPIPE) || errors.Is(ioErr, io.ErrClosedPipe) {
		return "pipe_broken"
	}
	var netErr net.Error
	if errors.As(ioErr, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	return "io_error"
}

func formatRelayActivity(nano int64, now time.Time) string {
	if nano == 0 {
		return "never"
	}
	ts := time.Unix(0, nano)
	age := now.Sub(ts).Round(time.Millisecond)
	if age < 0 {
		age = 0
	}
	return fmt.Sprintf("%s(%s ago)", ts.UTC().Format(time.RFC3339), age)
}
