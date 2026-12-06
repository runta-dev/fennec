package terminalstream

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
)

func TestBridgeCloseInfoRoutine(t *testing.T) {
	cases := []struct {
		name string
		info BridgeCloseInfo
		want bool
	}{
		{"retired by relay-serve", BridgeCloseInfo{Closer: "relay_service", Reason: "eof", Marker: 'R', DownBytes: 1}, true},
		{"claimed stream ended", BridgeCloseInfo{Closer: "mac", Reason: "close_frame", Marker: 'H', DownBytes: 300}, true},
		{"serve ended", BridgeCloseInfo{Closer: "serve", Reason: "serve_ended"}, true},
		{"parked bridge closed by relay-serve", BridgeCloseInfo{Closer: "relay_service", Reason: "eof"}, false},
		{"parked bridge closed by Mac", BridgeCloseInfo{Closer: "mac", Reason: "close_frame"}, false},
		{"claimed stream reset", BridgeCloseInfo{Closer: "relay_service", Reason: "upstream_reset", Marker: 'H', DownBytes: 3}, false},
		{"write to Mac failed", BridgeCloseInfo{Closer: "server_write", Reason: "pipe_broken"}, false},
	}
	for _, c := range cases {
		if got := c.info.Routine(); got != c.want {
			t.Errorf("%s: Routine() = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestBridgeCloseInfoString(t *testing.T) {
	opened := time.Date(2026, 12, 5, 12, 9, 0, 0, time.UTC)
	info := BridgeCloseInfo{ID: "0123456789abcdef0123456789abcdef", OpenedAt: opened, EndedAt: opened.Add(48 * time.Second),
		Closer: "relay_service", Reason: "eof", RelayPort: 41234, LastRead: opened.Add(48 * time.Second), ReadErr: io.EOF}
	line := info.String()
	for _, want := range []string{"bridge=0123456789ab ", "opened=2026-12-05T12:09:00.000Z", "age=48s", "closer=relay_service", "reason=eof", "marker=none", "relay_port=41234", "relay_read_result=eof", "mac_send_result=none"} {
		if !strings.Contains(line, want) {
			t.Errorf("line %q lacks %q", line, want)
		}
	}
}

func TestSocketDiagnosticsFirstEndWins(t *testing.T) {
	d := newSocketDiagnostics("0123456789abcdef")
	d.noteRecv("exit", 0)
	d.end("cloud", "exit", nil)
	d.end("mac", "local_close", nil)
	d.transportEnded(context.Background(), io.EOF)
	line := d.String()
	if !strings.Contains(line, "closer=cloud reason=exit") || !strings.Contains(line, "last_recv_frame=exit") || !strings.Contains(line, "last_send_result=none") {
		t.Fatalf("line = %q", line)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	local := newSocketDiagnostics("x")
	local.transportEnded(cancelled, context.Canceled)
	if !strings.Contains(local.String(), "closer=unknown") {
		t.Fatalf("a cancelled stream's reader must not blame the transport: %q", local.String())
	}
}
