package terminalstream

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	cloudruntime "fennec/internal/runtime"
)

type discardCloser struct{}

func (discardCloser) Write(p []byte) (int, error) { return len(p), nil }
func (discardCloser) Close() error                { return nil }

func readyLine(t *testing.T) string {
	t.Helper()
	data, err := json.Marshal(Frame{Type: "ready", Version: ProtocolVersion})
	if err != nil {
		t.Fatal(err)
	}
	return string(data) + "\n"
}

func transportFailure(t *testing.T, stream string) error {
	t.Helper()
	transport := StartPipes(discardCloser{}, io.NopCloser(strings.NewReader(stream)))
	defer transport.Close()
	select {
	case <-transport.done:
	case <-time.After(5 * time.Second):
		t.Fatal("transport did not stop at end of stream")
	}
	transport.mu.Lock()
	defer transport.mu.Unlock()
	return transport.err
}

func TestTruncatedFrameIsDisconnectNotCorruption(t *testing.T) {
	err := transportFailure(t, readyLine(t)+`{"type":"data","id":"abc","data":"aGVsbG`)
	if err == nil || err.Error() != "remote terminal channel disconnected" {
		t.Fatalf("err = %v", err)
	}
}

func TestCompleteGarbageLineIsStillInvalidFrame(t *testing.T) {
	err := transportFailure(t, readyLine(t)+"not json\n")
	if err == nil || err.Error() != "invalid terminal frame" {
		t.Fatalf("err = %v", err)
	}
}

// Peers always newline-terminate frames (json.Encoder.Encode and sendPacket),
// so even a parseable last frame without its newline is dropped.
func TestUnterminatedValidFinalFrameIsDropped(t *testing.T) {
	tail := `{"type":"data","id":"abc","data":"aGk="}`
	err := transportFailure(t, readyLine(t)+tail)
	if err == nil || err.Error() != "remote terminal channel disconnected" {
		t.Fatalf("err = %v", err)
	}
}

func TestScanFrameLines(t *testing.T) {
	advance, token, err := scanFrameLines([]byte("a\r\nb"), false)
	if advance != 3 || string(token) != "a" || err != nil {
		t.Fatal(advance, string(token), err)
	}
	advance, token, err = scanFrameLines([]byte("\nb"), false)
	if advance != 1 || token == nil || len(token) != 0 || err != nil {
		t.Fatal(advance, token, err)
	}
	if advance, token, err = scanFrameLines([]byte("partial"), false); advance != 0 || token != nil || err != nil {
		t.Fatal(advance, token, err)
	}
	if advance, token, err = scanFrameLines([]byte("partial"), true); advance != 7 || token != nil || err != nil {
		t.Fatal(advance, token, err)
	}
}

func TestServeTreatsTruncatedFrameAsEndOfInput(t *testing.T) {
	start := func(context.Context, cloudruntime.LocalLaunch) (cloudruntime.LocalTerminal, *exec.Cmd, error) {
		t.Fatal("unexpected launch")
		return cloudruntime.LocalTerminal{}, nil, nil
	}
	var output bytes.Buffer
	if err := Serve(context.Background(), strings.NewReader("{\"type\":\"ping\"}\n{\"type\":\"pin"), &output, start); err != nil {
		t.Fatalf("truncated tail: %v", err)
	}
	output.Reset()
	err := Serve(context.Background(), strings.NewReader("garbage\n"), &output, start)
	if err == nil || err.Error() != "invalid terminal frame" {
		t.Fatalf("garbage line: %v", err)
	}
}
