package terminalstream

import (
	"context"
	"encoding/json"
	cloudruntime "fennec/internal/runtime"
	"io"
	"os"
	"os/exec"
	"testing"
	"time"
)

// A program that prints a little every 50 ms, like a spinner.
func TestViewHoldTickerChild(t *testing.T) {
	if os.Getenv("FENNEC_VIEW_HOLD_TICKER") == "" {
		return
	}
	for {
		os.Stdout.Write([]byte{'.'})
		time.Sleep(50 * time.Millisecond)
	}
}

// FEN-468: a hidden viewer gets its session's output in one merge per
// hiddenMergeInterval, and the latest output at once when shown again.
func TestHiddenViewerOutputIsHeldUntilShown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	input, send := io.Pipe()
	receive, output := io.Pipe()
	defer send.Close()
	defer receive.Close()
	executable, _ := os.Executable()
	command := exec.Command(executable, "-test.run=^TestViewHoldTickerChild$")
	command.Env = append(os.Environ(), "FENNEC_VIEW_HOLD_TICKER=1")
	defer func() {
		if command.Process != nil {
			command.Process.Kill()
		}
	}()
	go serveWithIdleTimeout(ctx, input, output, nil, nil, nil, nil, time.Minute, func(_ context.Context, reference cloudruntime.LocalTerminal) (cloudruntime.LocalTerminal, *exec.Cmd, error) {
		return reference, command, nil
	})
	decoder, encoder := json.NewDecoder(receive), json.NewEncoder(send)
	frames := make(chan Frame, 1024)
	var ready Frame
	if err := decoder.Decode(&ready); err != nil || ready.Type != "ready" {
		t.Fatal(ready, err)
	}
	hold := false
	for _, c := range ready.Capabilities {
		hold = hold || c == CapabilityViewHold
	}
	if !hold {
		t.Fatal("the server doesn't offer view_hold_v1")
	}
	go func() {
		for {
			var f Frame
			if decoder.Decode(&f) != nil {
				close(frames)
				return
			}
			frames <- f
		}
	}()
	id := "held-view"
	encoder.Encode(Frame{Type: "attach", ID: id, Terminal: &cloudruntime.LocalTerminal{ID: id, Address: "t1"}})
	data := func(within time.Duration) int {
		n := 0
		deadline := time.After(within)
		for {
			select {
			case f, ok := <-frames:
				if !ok {
					t.Fatal("stream ended")
				}
				if f.Type == "data" {
					n++
					encoder.Encode(Frame{Type: "credit", ID: id, Bytes: len(f.Data)})
				}
			case <-deadline:
				return n
			}
		}
	}
	if n := data(time.Second); n < 5 {
		t.Fatalf("a shown viewer got %d frames in 1 s", n)
	}
	encoder.Encode(Frame{Type: "view", ID: id, Hidden: true})
	data(200 * time.Millisecond) // what was already on its way
	if n := data(2 * time.Second); n > 1 {
		t.Fatalf("a hidden viewer got %d frames in 2 s", n)
	}
	encoder.Encode(Frame{Type: "view", ID: id, Hidden: false})
	if n := data(300 * time.Millisecond); n < 1 {
		t.Fatal("shown again, the viewer didn't get the latest output at once")
	}
}
