package localssh

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

type blockingReader struct {
	unblock chan struct{}
}

func (r *blockingReader) Read([]byte) (int, error) {
	<-r.unblock
	return 0, io.EOF
}

func TestRunWithSessionStdinDoesNotHangOnOpenStdin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "printf ok")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.WaitDelay = 100 * time.Millisecond

	stdin := &blockingReader{unblock: make(chan struct{})}
	defer close(stdin.unblock)

	done := make(chan error, 1)
	go func() {
		done <- runWithSessionStdin(cmd, stdin)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runWithSessionStdin returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runWithSessionStdin blocked waiting on open stdin after command exited")
	}
	if out.String() != "ok" {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
}

func TestRunWithSessionStdinForwardsInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "cat")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.WaitDelay = time.Second

	if err := runWithSessionStdin(cmd, strings.NewReader("hello-stdin\n")); err != nil {
		t.Fatalf("runWithSessionStdin returned error: %v", err)
	}
	if out.String() != "hello-stdin\n" {
		t.Fatalf("unexpected stdout: %q", out.String())
	}
}

func TestRunWithSessionStdinDoesNotHangOnNonZeroExitWithOpenStdin(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Simulates git-receive-pack failing immediately with exit 128 while the
	// SSH client keeps stdin open waiting for remote exit-status/EOF (FEN-1193).
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "echo 'fatal: not a git repo' >&2; exit 128")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.WaitDelay = 100 * time.Millisecond

	stdin := &blockingReader{unblock: make(chan struct{})}
	defer close(stdin.unblock)

	done := make(chan error, 1)
	go func() {
		done <- runWithSessionStdin(cmd, stdin)
	}()

	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 128 {
			t.Fatalf("expected ExitError 128, got: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runWithSessionStdin blocked waiting on open stdin after non-zero exit")
	}
	if !strings.Contains(stderr.String(), "fatal: not a git repo") {
		t.Fatalf("unexpected stderr: %q", stderr.String())
	}
}
