package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"fennec/internal/commandstream"
)

func TestShellCheckRetrySucceedsOnNetworkError(t *testing.T) {
	initial := &ssh.Client{}
	reconnected := &ssh.Client{}

	var execClients []*ssh.Client
	var swapped []*ssh.Client
	reconnectCalls := 0

	err := runShellCheckWithRetry(
		context.Background(),
		initial,
		func(_ context.Context, client *ssh.Client) error {
			execClients = append(execClients, client)
			if len(execClients) == 1 {
				return fmt.Errorf("%w: connection reset", &ssh.ExitMissingError{})
			}
			return nil
		},
		func(_ context.Context) (*ssh.Client, error) {
			reconnectCalls++
			return reconnected, nil
		},
		func(next *ssh.Client) {
			swapped = append(swapped, next)
		},
		[]time.Duration{time.Millisecond, time.Millisecond},
	)
	if err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if len(execClients) != 2 {
		t.Fatalf("expected 2 exec attempts, got %d", len(execClients))
	}
	if execClients[0] != initial || execClients[1] != reconnected {
		t.Fatalf("expected second attempt to run on reconnected client")
	}
	if reconnectCalls != 1 {
		t.Fatalf("expected 1 reconnect call, got %d", reconnectCalls)
	}
	if len(swapped) != 1 || swapped[0] != reconnected {
		t.Fatalf("expected onReconnect to receive reconnected client, got %v", swapped)
	}
}

func TestShellCheckRetrySucceedsAfterTransientReconnectError(t *testing.T) {
	initial := &ssh.Client{}
	reconnected := &ssh.Client{}

	execCalls := 0
	reconnectCalls := 0

	err := runShellCheckWithRetry(
		context.Background(),
		initial,
		func(_ context.Context, client *ssh.Client) error {
			execCalls++
			if execCalls == 1 {
				return syscall.ECONNRESET
			}
			if client != reconnected {
				t.Fatalf("expected reconnected client on retry")
			}
			return nil
		},
		func(_ context.Context) (*ssh.Client, error) {
			reconnectCalls++
			if reconnectCalls == 1 {
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: io.EOF}
			}
			return reconnected, nil
		},
		nil,
		[]time.Duration{time.Millisecond, time.Millisecond},
	)
	if err != nil {
		t.Fatalf("expected second retry to succeed, got %v", err)
	}
	if execCalls != 2 || reconnectCalls != 2 {
		t.Fatalf("got execCalls=%d reconnectCalls=%d, want 2 and 2", execCalls, reconnectCalls)
	}
}

func TestShellCheckRetryExhaustedFails(t *testing.T) {
	initial := &ssh.Client{}
	execCalls := 0
	reconnectCalls := 0
	finalErr := fmt.Errorf("read tcp: %w", syscall.ECONNRESET)

	err := runShellCheckWithRetry(
		context.Background(),
		initial,
		func(_ context.Context, _ *ssh.Client) error {
			execCalls++
			if execCalls == 3 {
				return finalErr
			}
			return io.EOF
		},
		func(_ context.Context) (*ssh.Client, error) {
			reconnectCalls++
			return &ssh.Client{}, nil
		},
		nil,
		[]time.Duration{time.Millisecond, time.Millisecond},
	)
	if !errors.Is(err, finalErr) {
		t.Fatalf("expected final error %v, got %v", finalErr, err)
	}
	if execCalls != 3 {
		t.Fatalf("expected 3 exec attempts (initial + 2 retries), got %d", execCalls)
	}
	if reconnectCalls != 2 {
		t.Fatalf("expected 2 reconnect calls, got %d", reconnectCalls)
	}
}

func TestShellCheckNonNetworkErrorDoesNotRetry(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "remote_command_exit_code", err: &commandstream.ExitError{Code: 127}},
		{name: "remote_command_text", err: errors.New("exit status 1: sh not found")},
		{name: "context_canceled", err: context.Canceled},
		{name: "unknown_error", err: errors.New("permission denied")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			execCalls := 0
			reconnectCalls := 0
			err := runShellCheckWithRetry(
				context.Background(),
				&ssh.Client{},
				func(_ context.Context, _ *ssh.Client) error {
					execCalls++
					return tc.err
				},
				func(_ context.Context) (*ssh.Client, error) {
					reconnectCalls++
					return &ssh.Client{}, nil
				},
				nil,
				[]time.Duration{time.Millisecond, time.Millisecond},
			)
			if !errors.Is(err, tc.err) {
				t.Fatalf("expected %v, got %v", tc.err, err)
			}
			if execCalls != 1 {
				t.Fatalf("expected 1 exec call without retry, got %d", execCalls)
			}
			if reconnectCalls != 0 {
				t.Fatalf("expected 0 reconnect calls, got %d", reconnectCalls)
			}
		})
	}
}

func TestShellCheckRetryRespectsParentContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	execCalls := 0
	reconnectCalls := 0

	err := runShellCheckWithRetry(
		ctx,
		&ssh.Client{},
		func(_ context.Context, _ *ssh.Client) error {
			execCalls++
			cancel()
			return context.DeadlineExceeded
		},
		func(_ context.Context) (*ssh.Client, error) {
			reconnectCalls++
			return &ssh.Client{}, nil
		},
		nil,
		[]time.Duration{time.Second},
	)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected initial error when parent context is already canceled, got %v", err)
	}
	if execCalls != 1 || reconnectCalls != 0 {
		t.Fatalf("got execCalls=%d reconnectCalls=%d, want 1 and 0", execCalls, reconnectCalls)
	}
}
