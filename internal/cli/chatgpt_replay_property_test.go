package cli

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Whatever ChatGPT sends while its first cloud stream fails before it is
// confirmed reaches the app-server once and in order on the replacement.
func TestPropertyChatGPTBridgeReplaysBytesOfAnUnconfirmedStream(t *testing.T) {
	proptest.Run(t, 1, func(t *testing.T, r *rand.Rand) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		server := &fakeAppServer{}
		release := make(chan struct{})
		var dials atomic.Int32
		replayDial := func(ctx context.Context, address string) (net.Conn, error) {
			if dials.Add(1) == 1 {
				select {
				case <-release:
				case <-ctx.Done():
				}
				return nil, errors.New("app-server socket not ready")
			}
			return server.dial(ctx, address)
		}
		services := &daemonServices{channel: startFakeCloudWith(t, ctx, replayDial)}
		address := bridgeWithRememberedHandshake(t, ctx, services)

		conn, reader, _ := connectChatGPT(t, address)
		var sent strings.Builder
		sent.WriteString("initialize")
		for range 1 + r.Intn(4) {
			chunk := " " + strings.ToLower(proptest.Word(r, 12))
			sent.WriteString(chunk)
			if _, err := io.WriteString(conn, chunk); err != nil {
				t.Fatal(err)
			}
		}
		// Let the chunks reach the first stream before its dial fails.
		time.Sleep(100 * time.Millisecond)
		close(release)
		expectEcho(t, reader, sent.String())
		server.mu.Lock()
		defer server.mu.Unlock()
		if len(server.requests) != 1 || !strings.HasPrefix(server.requests[0], "GET /rpc HTTP/1.1\r\n") {
			t.Fatalf("app-server upgrades: %q", server.requests)
		}
	})
}
