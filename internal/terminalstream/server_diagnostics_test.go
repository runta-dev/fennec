package terminalstream

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServeDiagnosticsStdinEOF(t *testing.T) {
	input, send := io.Pipe()
	receive, output := io.Pipe()
	defer receive.Close()

	got := make(chan ServeCloseInfo, 1)
	ctx := WithServeObserver(context.Background(), func(info ServeCloseInfo) {
		got <- info
	})

	done := make(chan error, 1)
	go func() {
		done <- serveWithIdleTimeout(ctx, input, output, nil, nil, nil, nil, time.Minute)
	}()

	dec := json.NewDecoder(receive)
	var ready Frame
	if err := dec.Decode(&ready); err != nil || ready.Type != "ready" {
		t.Fatalf("expected ready frame, got %+v, err=%v", ready, err)
	}
	if err := json.NewEncoder(send).Encode(Frame{Type: "ping", ID: "p1"}); err != nil {
		t.Fatal(err)
	}
	var pong Frame
	if err := dec.Decode(&pong); err != nil || pong.Type != "pong" || pong.ID != "p1" {
		t.Fatalf("expected pong, got %+v, err=%v", pong, err)
	}
	send.Close()

	if err := <-done; err != nil {
		t.Fatalf("unexpected serve error: %v", err)
	}
	info := <-got
	if info.Closer != "client_or_gateway" || info.Reason != "stdin_eof" {
		t.Fatalf("got closer=%q reason=%q, want client_or_gateway/stdin_eof", info.Closer, info.Reason)
	}
	if info.RxFrames != 1 || info.TxFrames < 2 {
		t.Fatalf("unexpected frame counts: rx=%d tx=%d", info.RxFrames, info.TxFrames)
	}
	if info.LastRecvAt.IsZero() || info.LastSendAt.IsZero() {
		t.Fatalf("expected non-zero last recv/send timestamps: %+v", info)
	}
}

func TestServeDiagnosticsIdleTimeout(t *testing.T) {
	input, send := io.Pipe()
	receive, output := io.Pipe()
	defer send.Close()
	defer receive.Close()

	got := make(chan ServeCloseInfo, 1)
	ctx := WithServeObserver(context.Background(), func(info ServeCloseInfo) {
		got <- info
	})

	done := make(chan error, 1)
	go func() {
		done <- serveWithIdleTimeout(ctx, input, output, nil, nil, nil, nil, 150*time.Millisecond)
	}()

	var ready Frame
	if err := json.NewDecoder(receive).Decode(&ready); err != nil || ready.Type != "ready" {
		t.Fatalf("expected ready frame, got %+v, err=%v", ready, err)
	}

	<-done
	info := <-got
	if info.Closer != "server" || info.Reason != "idle_timeout" {
		t.Fatalf("got closer=%q reason=%q, want server/idle_timeout", info.Closer, info.Reason)
	}
}

func TestServeDiagnosticsContextCanceled(t *testing.T) {
	input, send := io.Pipe()
	receive, output := io.Pipe()
	defer send.Close()
	defer receive.Close()

	got := make(chan ServeCloseInfo, 1)
	baseCtx, cancel := context.WithCancel(context.Background())
	ctx := WithServeObserver(baseCtx, func(info ServeCloseInfo) {
		got <- info
	})

	done := make(chan error, 1)
	go func() {
		done <- serveWithIdleTimeout(ctx, input, output, nil, nil, nil, nil, time.Minute)
	}()

	var ready Frame
	if err := json.NewDecoder(receive).Decode(&ready); err != nil || ready.Type != "ready" {
		t.Fatalf("expected ready frame, got %+v, err=%v", ready, err)
	}
	cancel()

	<-done
	info := <-got
	if info.Closer != "signal" || info.Reason != "context_canceled" {
		t.Fatalf("got closer=%q reason=%q, want signal/context_canceled", info.Closer, info.Reason)
	}
}

func TestAppendServeLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics", "terminal-serve.log")
	AppendServeLog(path, "terminal-serve started: pid=1")
	AppendServeLog(path, "terminal-serve ended: pid=1 closer=server reason=idle_timeout")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "terminal-serve started: pid=1") || !strings.Contains(text, "reason=idle_timeout") {
		t.Fatalf("unexpected log content:\n%s", text)
	}
}
