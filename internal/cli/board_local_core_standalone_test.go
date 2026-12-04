package cli

import (
	"bytes"
	"context"
	"fennec/internal/account"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// Standalone fen CLI installs do not ship hc beside fen. The daemon must skip
// the local thread scheduler instead of polling hc every 2s and spamming
// "hc: no such file" (FEN-566).
func TestStandaloneFenSkipsLocalSchedulerWithoutHC(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	missingHC := filepath.Join(t.TempDir(), "hc")
	core := &boardLocalCore{lifetime: ctx, program: missingHC, session: "fen566"}
	if got, ok := core.available(); ok || got != missingHC {
		t.Fatalf("available() = (%q, %v), want (%q, false)", got, ok, missingHC)
	}

	// A directory at the hc path is not a runnable binary either.
	dirHC := filepath.Join(t.TempDir(), "hc")
	if err := os.Mkdir(dirHC, 0o755); err != nil {
		t.Fatal(err)
	}
	dirCore := &boardLocalCore{lifetime: ctx, program: dirHC, session: "fen566"}
	if _, ok := dirCore.available(); ok {
		t.Fatal("available() must be false when hc is a directory")
	}

	home := t.TempDir()
	services := newDaemonServices(home, account.New(ctx, serviceCredentials{}, ""))
	services.boardCore = core

	errCh := make(chan error, 4)
	stop := startLocalThreadScheduler(ctx, services, core, filepath.Join(filepath.Dir(missingHC), "fen"), services.verifiedBoard(), func(err error) {
		errCh <- err
	})
	defer stop()

	select {
	case err := <-errCh:
		t.Fatalf("unexpected scheduler error without hc: %v", err)
	case <-time.After(150 * time.Millisecond):
	}

	var logs syncBuffer
	prevOut := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(prevOut)

	replCtx, replCancel := context.WithCancel(ctx)
	startBoardReplication(replCtx, services)
	time.Sleep(2200 * time.Millisecond)
	replCancel()

	output := logs.String()
	if strings.Contains(output, "no such file") {
		t.Fatalf("daemon logged missing hc error:\n%s", output)
	}
	if count := strings.Count(output, "skipping local scheduler"); count != 1 {
		t.Fatalf("expected skipping local scheduler to be logged once, got %d:\n%s", count, output)
	}
}

func TestLocalSchedulerStartsWhenHCPresent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dir := t.TempDir()
	called := filepath.Join(dir, "called")
	program := filepath.Join(dir, "hc")
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9]*\).*/\1/')
  echo "$line" >> "` + called + `"
  printf '{"jsonrpc":"2.0","id":%s,"result":{"terminals":[]}}\n' "$id"
done
`
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	core := &boardLocalCore{lifetime: ctx, program: program, session: "fen566"}
	if got, ok := core.available(); !ok || got != program {
		t.Fatalf("available() = (%q, %v), want (%q, true)", got, ok, program)
	}

	home := t.TempDir()
	services := newDaemonServices(home, account.New(ctx, serviceCredentials{}, ""))
	errCh := make(chan error, 4)
	stop := startLocalThreadScheduler(ctx, services, core, filepath.Join(dir, "fen"), services.verifiedBoard(), func(err error) {
		errCh <- err
	})
	defer stop()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-errCh:
			t.Fatalf("scheduler error with fake hc: %v", err)
		default:
		}
		if data, err := os.ReadFile(called); err == nil && strings.Contains(string(data), "terminal.list") {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("expected local scheduler to call terminal.list when hc is present")
}
