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
		sides := make([]string, failures)
		for i := range kinds {
			kinds[i] = proptest.Pick(r, "closed", "refused", "unavailable", "deadline")
			sides[i] = proptest.Pick(r, "data", "health", "both")
		}
		h := newMacServer(t, 0)
		options := h.options()
		dial := options.Dial
		var retryIndex, dataAttempts atomic.Int32
		options.Report = func(phase string, _ error) {
			if strings.HasPrefix(phase, "dial retry ") {
				retryIndex.Add(1)
			}
		}
		options.Dial = func(ctx context.Context) (net.Conn, error) {
			role := relayDialRoleFromContext(ctx)
			if role == relayDialData {
				dataAttempts.Add(1)
			}
			idx := int(retryIndex.Load())
			if idx >= failures {
				return dial(ctx)
			}
			side := sides[idx]
			if side != "both" && ((side == "data" && role != relayDialData) || (side == "health" && role != relayDialHealth)) {
				return dial(ctx)
			}
			switch kinds[idx] {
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
				t.Fatalf("failures %v sides %v: out=%q stderr=%q err=%v", kinds, sides, out, stderr, err)
			}
			return
		}
		if err == nil || !strings.Contains(stderr, "command was not started") || int(dataAttempts.Load()) != relayDialAttempts {
			t.Fatalf("failures %v sides %v: err=%v stderr=%q attempts=%d", kinds, sides, err, stderr, dataAttempts.Load())
		}
		select {
		case <-h.opened:
			t.Fatal("command was sent after the handshakes failed")
		default:
		}
	})
}
