package terminalstream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const serveLogMaxBytes = 4 << 20

// ServeCloseInfo summarizes why a cloud terminal-serve connection ended.
type ServeCloseInfo struct {
	StartedAt      time.Time
	EndedAt        time.Time
	Duration       time.Duration
	Closer         string
	Reason         string
	Err            error
	LastRecvAt     time.Time
	LastSendAt     time.Time
	RxFrames       uint64
	TxFrames       uint64
	ActiveSessions int
	RelaySessions  int
	Device         string
}

type serveObserverKey struct{}

// WithServeObserver attaches a callback invoked once when Serve* finishes.
func WithServeObserver(ctx context.Context, observer func(ServeCloseInfo)) context.Context {
	if observer == nil {
		return ctx
	}
	return context.WithValue(ctx, serveObserverKey{}, observer)
}

func serveObserver(ctx context.Context) func(ServeCloseInfo) {
	observer, _ := ctx.Value(serveObserverKey{}).(func(ServeCloseInfo))
	return observer
}

type serveDiagnostics struct {
	startedAt    time.Time
	lastRecvNano atomic.Int64
	lastSendNano atomic.Int64
	rxFrames     atomic.Uint64
	txFrames     atomic.Uint64

	mu       sync.Mutex
	recorded bool
	closer   string
	reason   string
	err      error
	device   string
}

func newServeDiagnostics(startedAt time.Time) *serveDiagnostics {
	return &serveDiagnostics{startedAt: startedAt}
}

func (d *serveDiagnostics) noteRecv(now time.Time) {
	d.lastRecvNano.Store(now.UnixNano())
}

func (d *serveDiagnostics) noteRxFrame() {
	d.rxFrames.Add(1)
}

func (d *serveDiagnostics) noteSend(now time.Time, count uint64) {
	d.lastSendNano.Store(now.UnixNano())
	d.txFrames.Add(count)
}

func (d *serveDiagnostics) noteDevice(device string) {
	if device == "" {
		return
	}
	d.mu.Lock()
	if d.device == "" {
		d.device = device
	}
	d.mu.Unlock()
}

func (d *serveDiagnostics) record(closer, reason string, err error) {
	d.mu.Lock()
	if !d.recorded {
		d.recorded = true
		d.closer = closer
		d.reason = reason
		d.err = err
	}
	d.mu.Unlock()
}

func (d *serveDiagnostics) snapshot(endedAt time.Time, activeSessions, relaySessions int) ServeCloseInfo {
	d.mu.Lock()
	closer, reason, err, device := d.closer, d.reason, d.err, d.device
	d.mu.Unlock()
	if closer == "" {
		closer = "unknown"
	}
	if reason == "" {
		reason = "unknown"
	}
	var lastRecv, lastSend time.Time
	if n := d.lastRecvNano.Load(); n > 0 {
		lastRecv = time.Unix(0, n)
	}
	if n := d.lastSendNano.Load(); n > 0 {
		lastSend = time.Unix(0, n)
	}
	return ServeCloseInfo{
		StartedAt:      d.startedAt,
		EndedAt:        endedAt,
		Duration:       endedAt.Sub(d.startedAt).Round(time.Millisecond),
		Closer:         closer,
		Reason:         reason,
		Err:            err,
		LastRecvAt:     lastRecv,
		LastSendAt:     lastSend,
		RxFrames:       d.rxFrames.Load(),
		TxFrames:       d.txFrames.Load(),
		ActiveSessions: activeSessions,
		RelaySessions:  relaySessions,
		Device:         device,
	}
}

func classifyServeIOErr(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	if errors.Is(err, syscall.ECONNRESET) {
		return "upstream_reset"
	}
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, io.ErrClosedPipe) {
		return "pipe_broken"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "io_timeout"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "deadline_exceeded"
	}
	if errors.Is(err, context.Canceled) {
		return "context_canceled"
	}
	return fallback
}

// FormatDiagnosticTime renders a timestamp and its age relative to now, or "never".
func FormatDiagnosticTime(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	age := now.Sub(t).Round(time.Millisecond)
	if age < 0 {
		age = 0
	}
	return fmt.Sprintf("%s(%s ago)", t.UTC().Format(time.RFC3339), age)
}

// AppendServeLog appends one UTC-timestamped line to path, rotating once it exceeds serveLogMaxBytes.
func AppendServeLog(path, line string) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return
	}
	if info, err := os.Stat(path); err == nil && info.Size() >= serveLogMaxBytes {
		_ = os.Rename(path, path+".1")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintf(file, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), line)
}
