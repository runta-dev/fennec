package terminalstream

import (
	"bufio"
	"context"
	"encoding/json"
	cloudruntime "fennec/internal/runtime"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// FEN-534: Fennec Desktop's cloud views send a "view" frame right after
// "connect" (FENNEC_VIEW_STATE, FEN-468). The local socket forwarded it with
// Session.Send, which refused the type, so the bridge closed the viewer's
// socket before the receipt and `fen attach` reported "terminal launch
// outcome unknown" for every new Session tab.
func TestLocalSocketForwardsViewFrameBeforeReceipt(t *testing.T) {
	frames := attachThroughLocalSocket(t, Frame{Type: "view", Hidden: true})
	for frame := range frames {
		switch frame.Type {
		case "receipt":
			return
		case "error":
			t.Fatalf("attach failed: %s", frame.Message)
		}
	}
	t.Fatal("socket closed before the receipt")
}

// A frame the bridge can't forward ends the attachment with an error frame,
// never a silent close that the viewer can only report as "outcome unknown".
func TestLocalSocketReportsUnforwardableFrame(t *testing.T) {
	frames := attachThroughLocalSocket(t, Frame{Type: "bogus"})
	for frame := range frames {
		if frame.Type == "error" {
			return
		}
	}
	t.Fatal("socket closed without an error frame")
}

// attachThroughLocalSocket attaches to the test server through OfferLocal as
// `fen attach` does, sends "connect" and then extra, and returns the frames
// the viewer receives until the socket closes.
func attachThroughLocalSocket(t *testing.T, extra Frame) <-chan Frame {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	command := exec.CommandContext(ctx, executable, "-test.run=^TestTransportServiceChild$")
	command.Env = append(os.Environ(), "FENNEC_TRANSPORT_TEST_SERVICE=1")
	transport, err := Start(command)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(transport.Close)
	if err := transport.Ready(ctx); err != nil {
		t.Fatal(err)
	}
	if !transport.Supports(CapabilityViewHold) {
		t.Fatal("test server should offer view hold")
	}
	directory, err := os.MkdirTemp("/tmp", "fen534")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(directory) })
	if err := os.Chmod(directory, 0700); err != nil {
		t.Fatal(err)
	}
	stream := strings.Repeat("e", 32)
	reference := cloudruntime.LocalTerminal{ID: strings.Repeat("a", 32), Agent: "agy", Address: "t1"}
	path, err := OfferLocal(ctx, transport, directory, Frame{Type: "attach", ID: stream, Terminal: &reference})
	if err != nil {
		t.Fatal(err)
	}
	connection, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	connection.SetDeadline(time.Now().Add(10 * time.Second))
	encoder := json.NewEncoder(connection)
	if err := encoder.Encode(Frame{Type: "connect", ID: stream, Rows: 40, Columns: 120}); err != nil {
		t.Fatal(err)
	}
	extra.ID = stream
	if err := encoder.Encode(extra); err != nil {
		t.Fatal(err)
	}
	frames := make(chan Frame, 64)
	go func() {
		defer close(frames)
		scanner := bufio.NewScanner(connection)
		scanner.Buffer(make([]byte, 4096), 262144)
		for scanner.Scan() {
			var frame Frame
			if json.Unmarshal(scanner.Bytes(), &frame) != nil {
				return
			}
			frames <- frame
		}
	}()
	return frames
}
