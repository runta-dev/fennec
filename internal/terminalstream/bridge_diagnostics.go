package terminalstream

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// Per-bridge diagnostics (FEN-1049). A device relay bridge is one resident
// socket stream; the Mac and the cloud terminal serve both know its stream ID,
// so both log the same bridge= value and their lines can be joined. Only
// timings, byte counts and error classes are logged, never payload bytes.

// BridgeID is the stream ID prefix both ends log as bridge=. 48 random bits
// are plenty to join a day of logs and keep the lines short.
func BridgeID(streamID string) string {
	if len(streamID) > 12 {
		return streamID[:12]
	}
	return streamID
}

// FormatDiagnosticMillis renders a timestamp with milliseconds and its age, or
// "never": bridge closes on two machines are aligned at sub-second precision.
func FormatDiagnosticMillis(t, now time.Time) string {
	if t.IsZero() {
		return "never"
	}
	age := now.Sub(t).Round(time.Millisecond)
	if age < 0 {
		age = 0
	}
	return fmt.Sprintf("%s(%s ago)", t.UTC().Format("2006-01-02T15:04:05.000Z"), age)
}

func diagnosticResult(err error) string {
	if err == nil {
		return "ok"
	}
	return classifyServeIOErr(err, "error")
}

// diagnosticErr keeps one short line of an error for a log field.
func diagnosticErr(err error) string {
	if err == nil {
		return "<nil>"
	}
	text := strings.Join(strings.Fields(err.Error()), " ")
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

// socketDiagnostics is the Mac (client) view of one resident socket stream.
// The first recorded end wins: once the cloud has sent exit, the local close
// that follows is not reported as the cause.
type socketDiagnostics struct {
	id       string
	openedAt time.Time

	mu            sync.Mutex
	closer        string
	reason        string
	err           error
	lastRecv      time.Time
	lastRecvFrame string
	lastSend      time.Time
	lastSendErr   error
	sent          bool
	rxBytes       int64
	txBytes       int64
}

func newSocketDiagnostics(id string) *socketDiagnostics {
	return &socketDiagnostics{id: id, openedAt: time.Now()}
}

func (d *socketDiagnostics) end(closer, reason string, err error) {
	d.mu.Lock()
	if d.closer == "" {
		d.closer, d.reason, d.err = closer, reason, err
	}
	d.mu.Unlock()
}

func (d *socketDiagnostics) noteRecv(frame string, bytes int) {
	d.mu.Lock()
	d.lastRecv = time.Now()
	d.lastRecvFrame = frame
	d.rxBytes += int64(bytes)
	d.mu.Unlock()
}

func (d *socketDiagnostics) noteSend(bytes int, err error) {
	d.mu.Lock()
	d.lastSend = time.Now()
	d.lastSendErr = err
	d.sent = true
	if err == nil {
		d.txBytes += int64(bytes)
	}
	d.mu.Unlock()
}

// transportEnded records why the stream's frame reader stopped. A cancelled
// stream (local close) records itself; anything else is the shared transport.
func (d *socketDiagnostics) transportEnded(life context.Context, err error) {
	if life.Err() != nil {
		return
	}
	reason := classifyServeIOErr(err, "transport_error")
	if err == io.EOF {
		reason = "transport_eof"
	}
	d.end("transport", reason, err)
}

func (d *socketDiagnostics) String() string {
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	closer, reason := d.closer, d.reason
	if closer == "" {
		closer, reason = "unknown", "unknown"
	}
	lastFrame := d.lastRecvFrame
	if lastFrame == "" {
		lastFrame = "none"
	}
	sendResult := "none"
	if d.sent {
		sendResult = diagnosticResult(d.lastSendErr)
	}
	return fmt.Sprintf("bridge=%s opened=%s age=%s closer=%s reason=%s last_recv=%s last_recv_frame=%s last_send=%s last_send_result=%s rx_bytes=%d tx_bytes=%d err=%s",
		BridgeID(d.id), d.openedAt.UTC().Format("2006-01-02T15:04:05.000Z"), now.Sub(d.openedAt).Round(time.Millisecond),
		closer, reason,
		FormatDiagnosticMillis(d.lastRecv, now), lastFrame,
		FormatDiagnosticMillis(d.lastSend, now), sendResult,
		d.rxBytes, d.txBytes, diagnosticErr(d.err))
}

// BridgeCloseInfo is the cloud terminal serve's view of one device relay
// bridge when it ends. Closer is who ended it: "mac" (close frame), "relay_service"
// (the cloud relay-serve closed its loopback socket), "server_write" (this
// serve could not send to the Mac), "server" (flow control), or "serve" (the
// whole serve process ended; the terminal-serve ended line covers that).
type BridgeCloseInfo struct {
	ID          string
	Device      string
	OpenedAt    time.Time
	EndedAt     time.Time
	Closer      string
	Reason      string
	Err         error
	RelayPort   int
	Marker      byte
	DownBytes   int64
	UpBytes     int64
	LastRead    time.Time // last read from relay-serve
	ReadErr     error
	LastEmit    time.Time // last data frame sent to the Mac
	EmitErr     error
	Emitted     bool
	LastWrite   time.Time // last Mac input written to relay-serve
	WriteErr    error
	Written     bool
	LastMacRecv time.Time // last frame of any kind from the Mac for this stream
}

// Routine reports whether a close is expected churn not worth a log line:
// a parked bridge retired by relay-serve ('R'), a claimed stream that ended
// cleanly, or the whole serve ending (logged once as terminal-serve ended).
func (i BridgeCloseInfo) Routine() bool {
	if i.Closer == "serve" {
		return true
	}
	if i.Marker == 'R' && i.DownBytes == 1 && (i.Reason == "eof" || i.Reason == "close_frame") {
		return true
	}
	claimed := i.Marker == 'H' || i.Marker == 'F'
	return claimed && (i.Reason == "eof" || i.Reason == "close_frame")
}

func (i BridgeCloseInfo) String() string {
	marker := "none"
	if i.DownBytes > 0 {
		switch i.Marker {
		case 'H', 'F', 'R':
			marker = string(rune(i.Marker))
		default:
			marker = "other"
		}
	}
	result := func(done bool, err error) string {
		if !done {
			return "none"
		}
		return diagnosticResult(err)
	}
	readResult := "none"
	if !i.LastRead.IsZero() || i.ReadErr != nil {
		readResult = diagnosticResult(i.ReadErr)
		if i.ReadErr == io.EOF {
			readResult = "eof"
		}
	}
	return fmt.Sprintf("bridge=%s opened=%s age=%s closer=%s reason=%s marker=%s relay_port=%d last_mac_frame=%s last_relay_read=%s relay_read_result=%s last_mac_send=%s mac_send_result=%s last_relay_write=%s relay_write_result=%s down_bytes=%d up_bytes=%d err=%s",
		BridgeID(i.ID), i.OpenedAt.UTC().Format("2006-01-02T15:04:05.000Z"), i.EndedAt.Sub(i.OpenedAt).Round(time.Millisecond),
		i.Closer, i.Reason, marker, i.RelayPort,
		FormatDiagnosticMillis(i.LastMacRecv, i.EndedAt),
		FormatDiagnosticMillis(i.LastRead, i.EndedAt), readResult,
		FormatDiagnosticMillis(i.LastEmit, i.EndedAt), result(i.Emitted, i.EmitErr),
		FormatDiagnosticMillis(i.LastWrite, i.EndedAt), result(i.Written, i.WriteErr),
		i.DownBytes, i.UpBytes, diagnosticErr(i.Err))
}

type bridgeObserverKey struct{}

// WithBridgeObserver attaches a callback invoked when a device relay bridge
// stream ends on the serving side.
func WithBridgeObserver(ctx context.Context, observer func(BridgeCloseInfo)) context.Context {
	if observer == nil {
		return ctx
	}
	return context.WithValue(ctx, bridgeObserverKey{}, observer)
}

func bridgeObserver(ctx context.Context) func(BridgeCloseInfo) {
	observer, _ := ctx.Value(bridgeObserverKey{}).(func(BridgeCloseInfo))
	return observer
}

// serverBridge tracks one device relay stream on the serving side.
type serverBridge struct {
	mu   sync.Mutex
	info BridgeCloseInfo
}

func newServerBridge(id, device string) *serverBridge {
	return &serverBridge{info: BridgeCloseInfo{ID: id, Device: device, OpenedAt: time.Now()}}
}

func (b *serverBridge) end(closer, reason string, err error) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.info.Closer == "" {
		b.info.Closer, b.info.Reason, b.info.Err = closer, reason, err
	}
	b.mu.Unlock()
}

func (b *serverBridge) setConn(conn net.Conn) {
	if tcp, ok := conn.LocalAddr().(*net.TCPAddr); ok {
		b.mu.Lock()
		b.info.RelayPort = tcp.Port
		b.mu.Unlock()
	}
}

func (b *serverBridge) noteMacFrame() {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.info.LastMacRecv = time.Now()
	b.mu.Unlock()
}

func (b *serverBridge) noteRead(data []byte, err error) {
	b.mu.Lock()
	if len(data) > 0 {
		if b.info.DownBytes == 0 {
			b.info.Marker = data[0]
		}
		b.info.DownBytes += int64(len(data))
		b.info.LastRead = time.Now()
	}
	if err != nil {
		b.info.ReadErr = err
	}
	b.mu.Unlock()
}

func (b *serverBridge) noteEmit(err error) {
	b.mu.Lock()
	b.info.LastEmit = time.Now()
	b.info.EmitErr = err
	b.info.Emitted = true
	b.mu.Unlock()
}

func (b *serverBridge) noteWrite(bytes int, err error) {
	if b == nil {
		return
	}
	b.mu.Lock()
	b.info.LastWrite = time.Now()
	b.info.WriteErr = err
	b.info.Written = true
	if err == nil {
		b.info.UpBytes += int64(bytes)
	}
	b.mu.Unlock()
}

func (b *serverBridge) snapshot() BridgeCloseInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	info := b.info
	info.EndedAt = time.Now()
	if info.Closer == "" {
		info.Closer, info.Reason = "unknown", "unknown"
	}
	return info
}
