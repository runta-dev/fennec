package launcher

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fennec/internal/cloudtarget"
	"fennec/internal/connectivity"
	"fmt"
	mathrand "math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	sharedReconnectBackoffBase = 5 * time.Second
	// FEN-1132: 30 s, not 5 min, so a network that comes back without a
	// route change (weak Wi-Fi that recovers) reconnects within half a minute.
	sharedReconnectBackoffMax = 30 * time.Second
	sharedReconnectJitter     = equalJitter
	// sharedRecoverInterval is the shortest gap between two reconnects that
	// skip the backoff because the network proved reachable or the person
	// retried (FEN-1132).
	sharedRecoverInterval = 10 * time.Second
)

func equalJitter(d time.Duration) time.Duration {
	if d <= 1 {
		return d
	}
	half := d / 2
	return half + time.Duration(mathrand.Int64N(int64(d-half)+1))
}

func sharedBackoffDelay(failures int) time.Duration {
	if failures <= 0 {
		return sharedReconnectBackoffBase
	}
	d := sharedReconnectBackoffBase
	for i := 1; i < failures && d < sharedReconnectBackoffMax; i++ {
		d *= 2
		if d > sharedReconnectBackoffMax {
			d = sharedReconnectBackoffMax
		}
	}
	if sharedReconnectJitter != nil {
		d = sharedReconnectJitter(d)
	}
	return d
}

func isOpenSSHAuthError(output string) bool {
	lower := strings.ToLower(output)
	for _, marker := range []string{
		"permission denied",
		"host key verification failed",
		"remote host identification has changed",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

type SharedConnection struct {
	Online     func() bool
	WaitOnline func(context.Context) error
	Changes    func() <-chan struct{}
	// Reachable is closed when a request elsewhere proved the network works;
	// ReportReachable announces this connection's own recovery (FEN-1132).
	Reachable       func() <-chan struct{}
	ReportReachable func()
	OnAuthError     func()
	startedUnixMS   atomic.Int64
	ctx             context.Context
	mu              sync.Mutex
	pending         chan struct{}
	ready           bool
	err             error
	control         string
	initialize      func(context.Context) error
	check           func(context.Context) error
	stop            func()
	// Exponential backoff state for failed reconnects (FEN-1026).
	backoffFailures    int
	nextRetryAt        time.Time
	backoffNetEvent    <-chan struct{}
	lastImmediateRetry time.Time
	lastRecover        time.Time
	wake               chan struct{}
}

// ControlPath is immutable; callers still obtain the resident transport before
// use. Reading this path must not fork a local ssh check on each hot operation.
func (manager *SharedConnection) ControlPath() string  { return manager.control }
func (manager *SharedConnection) StartedUnixMS() int64 { return manager.startedUnixMS.Load() }

// Close releases a fallback master after its owner has cancelled the lifecycle.
func (manager *SharedConnection) Close() {
	manager.mu.Lock()
	pending := manager.pending
	manager.mu.Unlock()
	if pending != nil {
		<-pending
	}
	manager.stop()
}

func NewSharedConnection(ctx context.Context, directory, runtimeID string, authorize func(context.Context) error) (*SharedConnection, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	control, err := SessionControlPath(directory, runtimeID, hex.EncodeToString(random[:]))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(control), 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(filepath.Dir(control))
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, fmt.Errorf("SSH control directory must be private")
	}
	target, err := cloudtarget.ForDir(directory)
	if err != nil {
		return nil, err
	}
	manager := &SharedConnection{ctx: ctx, control: control, wake: make(chan struct{}, 1)}
	home := target.Home()
	controlOperation := func(ctx context.Context, operation string) error {
		return exec.CommandContext(ctx, "/usr/bin/ssh", "-S", control, "-O", operation, target.Destination(runtimeID)).Run()
	}
	manager.check = func(ctx context.Context) error {
		checkCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		return controlOperation(checkCtx, "check")
	}
	manager.stop = func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		controlOperation(stopCtx, "stop")
	}
	connect := func(ctx context.Context) error {
		args := []string{"-N", "-f", "-M", "-S", control, "-o", "ControlPersist=yes", "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes", "-o", "ConnectTimeout=20", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=8"}
		args = append(args, SSHTransportOptionsForTarget(home, target)...)
		args = append(args, target.OpenSSHArgs(runtimeID)...)
		var stderr bytes.Buffer
		cmd := exec.CommandContext(ctx, "/usr/bin/ssh", args...)
		cmd.Stderr = &stderr
		err := cmd.Run()
		if ctx.Err() != nil {
			manager.stop()
			return ctx.Err()
		}
		if err != nil {
			if msg := strings.TrimSpace(stderr.String()); msg != "" {
				return fmt.Errorf("%w: %s", err, msg)
			}
		}
		return err
	}
	manager.initialize = func(ctx context.Context) error {
		manager.startedUnixMS.Store(time.Now().UnixMilli())
		identity, err := connectionIdentity(directory)
		if err != nil {
			if err := authorize(ctx); err != nil {
				return err
			}
			return connect(ctx)
		}
		err = prepareConnection(ctx, authorize, connect, func() bool { current, err := connectionIdentity(directory); return err == nil && current == identity }, manager.stop)
		if err != nil && ctx.Err() == nil && manager.OnAuthError != nil && isOpenSSHAuthError(err.Error()) {
			manager.OnAuthError()
			if authErr := authorize(ctx); authErr != nil {
				return authErr
			}
			return connect(ctx)
		}
		return err
	}
	return manager, nil
}

func (manager *SharedConnection) Start() <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			manager.mu.Lock()
			pending := manager.pending
			manager.mu.Unlock()
			if pending != nil {
				<-pending
			}
			manager.stop()
		}()
		wasOffline := false
		for {
			if manager.WaitOnline != nil {
				if manager.Online != nil && !manager.Online() {
					wasOffline = true
				}
				if manager.WaitOnline(manager.ctx) != nil {
					return
				}
				if wasOffline {
					wasOffline = false
					manager.allowImmediateRetry(true)
				}
			}
			var netChanged, reachable <-chan struct{}
			if manager.Changes != nil {
				netChanged = manager.Changes()
			}
			if manager.Reachable != nil {
				reachable = manager.Reachable()
			}
			_, err := manager.Get(manager.ctx)
			timer := time.NewTimer(manager.waitInterval(err == nil))
			select {
			case <-manager.ctx.Done():
				timer.Stop()
				return
			case <-reachable:
				timer.Stop()
				manager.Recover()
			case <-manager.wake:
				timer.Stop()
			case <-netChanged:
				timer.Stop()
				if manager.Online != nil && !manager.Online() {
					wasOffline = true
					manager.mu.Lock()
					wasReady := manager.ready
					manager.ready = false
					manager.mu.Unlock()
					if wasReady {
						manager.stop()
					}
				} else {
					manager.allowImmediateRetry(wasOffline)
					wasOffline = false
				}
			case <-timer.C:
			}
		}
	}()
	return done
}

func (manager *SharedConnection) Get(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if manager.Online != nil && !manager.Online() {
		manager.mu.Lock()
		manager.ready = false
		manager.mu.Unlock()
		return "", connectivity.ErrOffline
	}
	manager.mu.Lock()
	if manager.ctx.Err() != nil {
		manager.mu.Unlock()
		return "", manager.ctx.Err()
	}
	if manager.ready && manager.check(ctx) == nil {
		manager.mu.Unlock()
		return manager.control, nil
	}
	if err := ctx.Err(); err != nil {
		manager.mu.Unlock()
		return "", err
	}
	if manager.pending == nil {
		now := time.Now()
		manager.consumeBackoffNetEventLocked(now)
		if !manager.nextRetryAt.IsZero() && now.Before(manager.nextRetryAt) {
			err := manager.err
			manager.mu.Unlock()
			return "", err
		}
		manager.ready = false
		manager.pending = make(chan struct{})
		pending := manager.pending
		go func() {
			operation, cancel := context.WithTimeout(manager.ctx, 35*time.Second)
			err := manager.initialize(operation)
			cancel()
			manager.mu.Lock()
			// A reconnect after a failure proves the network is back; the
			// first connect after launch does not need announcing.
			recovered := err == nil && manager.err != nil
			manager.err = err
			manager.ready = err == nil
			if err == nil {
				manager.backoffFailures = 0
				manager.nextRetryAt = time.Time{}
				manager.backoffNetEvent = nil
			} else if manager.ctx.Err() == nil && (manager.Online == nil || manager.Online()) {
				manager.backoffFailures++
				manager.nextRetryAt = time.Now().Add(sharedBackoffDelay(manager.backoffFailures))
				if manager.Changes != nil {
					manager.backoffNetEvent = manager.Changes()
				}
			}
			manager.pending = nil
			close(pending)
			manager.mu.Unlock()
			if recovered && manager.ReportReachable != nil {
				manager.ReportReachable()
			}
		}()
	}
	pending := manager.pending
	manager.mu.Unlock()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-pending:
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.err != nil {
		return "", manager.err
	}
	return manager.control, nil
}

func (manager *SharedConnection) allowImmediateRetry(fromOffline bool) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	now := time.Now()
	if !fromOffline && !manager.lastImmediateRetry.IsZero() && now.Sub(manager.lastImmediateRetry) < sharedReconnectBackoffBase {
		return
	}
	manager.nextRetryAt = time.Time{}
	manager.backoffNetEvent = nil
	manager.lastImmediateRetry = now
}

// Recover skips the rest of a reconnect backoff: the network just proved
// reachable, or the person asked to retry (FEN-1132). It ends the current
// wait and wakes the reconnect loop for one attempt now. The failure count
// stays until a connection succeeds, so a failed attempt keeps backing off
// (up to the 30 s cap). It does nothing while connected or already
// connecting, and at most once per sharedRecoverInterval.
func (manager *SharedConnection) Recover() bool {
	manager.mu.Lock()
	now := time.Now()
	waiting := manager.pending == nil && !manager.ready && !manager.nextRetryAt.IsZero() && now.Before(manager.nextRetryAt)
	if !waiting || (!manager.lastRecover.IsZero() && now.Sub(manager.lastRecover) < sharedRecoverInterval) {
		manager.mu.Unlock()
		return false
	}
	manager.lastRecover = now
	manager.nextRetryAt = time.Time{}
	manager.backoffNetEvent = nil
	manager.mu.Unlock()
	if manager.wake != nil {
		select {
		case manager.wake <- struct{}{}:
		default:
		}
	}
	return true
}

func (manager *SharedConnection) consumeBackoffNetEventLocked(now time.Time) {
	if manager.backoffNetEvent == nil {
		return
	}
	select {
	case <-manager.backoffNetEvent:
		manager.backoffNetEvent = nil
		if manager.lastImmediateRetry.IsZero() || now.Sub(manager.lastImmediateRetry) >= sharedReconnectBackoffBase {
			manager.nextRetryAt = time.Time{}
			manager.lastImmediateRetry = now
		}
	default:
	}
}

func (manager *SharedConnection) waitInterval(connected bool) time.Duration {
	if connected {
		return 5 * time.Second
	}
	manager.mu.Lock()
	next := manager.nextRetryAt
	manager.mu.Unlock()
	if !next.IsZero() {
		if d := time.Until(next); d > 0 {
			return d
		}
	}
	return sharedReconnectBackoffBase
}
