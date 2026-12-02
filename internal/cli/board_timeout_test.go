package cli

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fennec/internal/control"
)

func TestBoardDeadlineIncludesRecoveryAndUnavailableExit(t *testing.T) {
	home := t.TempDir()
	socket := filepath.Join(home, "ipc", "c.sock")
	handlers := map[string]control.Handler{
		"board.call": func(context.Context, json.RawMessage) (any, error) {
			return nil, &control.Fault{Code: "not_ready", Message: "Connecting", Retryable: true}
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- control.Serve(ctx, socket, handlers, func() { close(ready) }) }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("server did not start")
	}
	defer func() { cancel(); <-done }()
	client := control.Client{Socket: socket}
	deadline, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	var result any
	err := callBoardWithWait(deadline, client, "board.call", nil, &result)
	if ExitCode(err) != 5 || !strings.Contains(err.Error(), "FEN_SSH_TRANSPORT=https") || !strings.Contains(err.Error(), "fen status") {
		t.Fatalf("missing recovery: %v (exit %d)", err, ExitCode(err))
	}
}
