package sshtransport

import (
	"context"
	"math/rand"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"

	"golang.org/x/crypto/ssh"
)

// When the proxied SSH banner stalls or the proxy closes the tunnel, auto mode
// always falls back to the WebSocket transport once, while an explicit ssh
// mode never does.
func TestPropertyProxiedHandshakeFailureFallsBackOnlyInAutoMode(t *testing.T) {
	proptest.Run(t, 6, func(t *testing.T, r *rand.Rand) {
		clearProxyEnv(t)
		wsURL, wsAddr, hostKey, accepts := startFakeWebSocketSSHServer(t)
		target := proptest.Pick(r, "ssh.runta.com:22", "gw-"+proptest.Word(r, 6)+".example.com:2222")
		options := fakeProxyOptions{backendAddr: wsAddr}
		stall := r.Intn(2) == 0
		if stall {
			options.stallTarget = target
		} else {
			options.closeTarget = target
		}
		proxy := startFakeConnectProxy(t, options)
		t.Setenv("FENNEC_SSH_PROXY", "http://"+proxy.addr)
		mode := proptest.Pick(r, "auto", "auto", "ssh")
		var tunnels atomic.Int32
		tunnel := func(ctx context.Context, endpoint string) (net.Conn, error) {
			tunnels.Add(1)
			return dialWebSocket(ctx, endpoint)
		}
		config := &ssh.ClientConfig{User: "runtime-" + proptest.Word(r, 4), HostKeyCallback: ssh.FixedHostKey(hostKey), Timeout: time.Duration(40+r.Intn(40)) * time.Millisecond}
		client, err := dialResolved(context.Background(), target, mode, config, true, func(string) string { return wsURL }, dialTCP, tunnel)
		if mode == "ssh" {
			if err == nil {
				client.Close()
				t.Fatalf("ssh mode connected through a failing proxy (stall=%v)", stall)
			}
			if tunnels.Load() != 0 {
				t.Fatal("ssh mode fell back to WebSocket")
			}
			return
		}
		if err != nil {
			t.Fatalf("auto mode to %s (stall=%v) did not fall back: %v", target, stall, err)
		}
		defer client.Close()
		if tunnels.Load() != 1 || accepts.Load() != 1 {
			t.Fatalf("auto mode used %d tunnels and %d WebSocket accepts", tunnels.Load(), accepts.Load())
		}
	})
}
