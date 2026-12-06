package localssh

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// A command reaches the Mac exactly when fewer than relayDialAttempts
// handshakes in a row fail transiently; otherwise it is reported as not
// started and never sent.
func TestPropertyMacRelayRetriesTransientHandshakeFailures(t *testing.T) {
	previousAttempts, previousBackoff, previousTimeout := relayDialAttempts, relayDialBackoff, relayDialTimeout
	relayDialAttempts, relayDialBackoff, relayDialTimeout = 3, time.Millisecond, 2*time.Second
	defer func() {
		relayDialAttempts, relayDialBackoff, relayDialTimeout = previousAttempts, previousBackoff, previousTimeout
	}()
	proptest.Run(t, 8, func(t *testing.T, r *rand.Rand) {
		failures := r.Intn(relayDialAttempts + 2)
		kinds := make([]string, failures)
		for i := range kinds {
			kinds[i] = proptest.Pick(r, "closed", "refused", "unavailable", "deadline")
		}
		h := newMacServer(t, 0)
		options := h.options()
		dial := options.Dial
		var attempts atomic.Int32
		options.Dial = func(ctx context.Context) (net.Conn, error) {
			n := int(attempts.Add(1))
			if n > failures {
				return dial(ctx)
			}
			switch kinds[n-1] {
			case "closed":
				conn, peer := socketPair(t)
				peer.Close()
				t.Cleanup(func() { conn.Close() })
				return conn, nil
			case "refused":
				return nil, fmt.Errorf("dial bridge: %w", syscall.ECONNREFUSED)
			case "unavailable":
				return nil, fmt.Errorf("device relay unavailable")
			default:
				return nil, fmt.Errorf("open bridge: %w", context.DeadlineExceeded)
			}
		}
		client := h.client(t, options)
		out, stderr, err := run(t, client, "probe", "")
		if failures < relayDialAttempts {
			if err != nil || out != "ran probe\n" {
				t.Fatalf("failures %v: out=%q stderr=%q err=%v", kinds, out, stderr, err)
			}
			return
		}
		if err == nil || !strings.Contains(stderr, "command was not started") || int(attempts.Load()) != relayDialAttempts {
			t.Fatalf("failures %v: err=%v stderr=%q attempts=%d", kinds, err, stderr, attempts.Load())
		}
		select {
		case <-h.opened:
			t.Fatal("command was sent after the handshakes failed")
		default:
		}
	})
}
