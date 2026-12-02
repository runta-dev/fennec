package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fennec/internal/commandstream"
	"fennec/internal/control"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSessionUpdatePrewarmUsesResidentScopeWithoutRestart(t *testing.T) {
	if PublicInvocation([]string{"prepare-session-update"}) {
		t.Fatal("private preparation command dispatched as public CLI")
	}
	home, err := os.MkdirTemp("/tmp", "fen-prewarm-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	artifacts := t.TempDir()
	data := []byte("\x7fELFprewarm-fixture")
	for _, arch := range []string{"amd64", "arm64"} {
		if err := os.WriteFile(filepath.Join(artifacts, "fennec-terminal-linux-"+arch), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	directory := filepath.Join(home, ".config/fennec/ipc")
	ready, done := make(chan struct{}), make(chan error, 1)
	handlers := map[string]control.Handler{
		"state.get": func(context.Context, json.RawMessage) (any, error) {
			return map[string]any{"runtime": map[string]string{"runtime_id": "runtime"}, "services": map[string]bool{"broker_ready": true}}, nil
		},
		"account.profile": func(context.Context, json.RawMessage) (any, error) { return map[string]string{"user_id": "owner"}, nil },
		"transfer.open": func(_ context.Context, raw json.RawMessage) (any, error) {
			var scope transferScope
			if json.Unmarshal(raw, &scope) != nil || scope.Owner != "owner" || scope.RuntimeID != "runtime" {
				return nil, net.ErrClosed
			}
			path, _, err := commandstream.OfferLocal(ctx, directory, func(context.Context) (net.Conn, error) { return commandstream.Dial(ctx), nil })
			return transferOffer{Socket: path}, err
		},
	}
	go func() {
		done <- control.Serve(ctx, filepath.Join(directory, "control.sock"), handlers, func() { close(ready) })
	}()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	defer func() { cancel(); <-done }()
	for attempt := 0; attempt < 2; attempt++ {
		if err := prepareSessionUpdate(ctx, home, artifacts); err != nil {
			t.Fatal(err)
		}
		installed, err := os.ReadFile(filepath.Join(home, ".local/fennec/terminal", fmt.Sprintf("%x", sha256.Sum256(data)), "fennec-terminal"))
		if err != nil || string(installed) != string(data) {
			t.Fatalf("binary not staged: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(home, ".local/fennec/bin/fennec-terminal")); !os.IsNotExist(err) {
			t.Fatal("prewarming switched the running service")
		}
	}
}
