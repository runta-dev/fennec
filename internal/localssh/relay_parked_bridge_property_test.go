package localssh

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net"
	"testing"
	"time"

	gliderssh "github.com/gliderlabs/ssh"

	"fennec/internal/proptest"
)

// The device relay keeps parking idle bridges while the cloud closes idle ones
// and more connections than parkedBridges stay open; it stops only once the
// cloud relay is gone.
func TestPropertyRelayKeepsParkingBridgesThroughClosesAndOpenConnections(t *testing.T) {
	old := bridgeRetryDelay
	bridgeRetryDelay = time.Millisecond
	defer func() { bridgeRetryDelay = old }()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	client := linkLeaseClient(t, func(server *gliderssh.Server) {
		server.LocalPortForwardingCallback = func(gliderssh.Context, string, uint32) bool { return true }
		server.ChannelHandlers = map[string]gliderssh.ChannelHandler{"direct-tcpip": gliderssh.DirectTCPIPHandler, "session": gliderssh.DefaultSessionHandler}
	})
	proptest.Run(t, 6, func(t *testing.T, r *rand.Rand) {
		bridges, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer bridges.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- serveRelay(ctx, client, bridges.Addr().(*net.TCPAddr).Port, echo.Addr().String(), false)
		}()
		accept := func() net.Conn {
			bridges.(*net.TCPListener).SetDeadline(time.Now().Add(time.Second))
			c, err := bridges.Accept()
			if err != nil {
				t.Fatalf("no bridge parked: %v", err)
			}
			return c
		}
		var steps []string
		for range parkedBridges + 1 + r.Intn(parkedBridges) {
			steps = append(steps, "forward")
		}
		for range 1 + r.Intn(2*parkedBridges) {
			steps = append(steps, "close")
		}
		r.Shuffle(len(steps), func(i, j int) { steps[i], steps[j] = steps[j], steps[i] })
		steps = append(steps, "forward")
		for i, step := range steps {
			c := accept()
			if step == "close" {
				c.Close()
				continue
			}
			defer c.Close()
			payload := fmt.Sprintf("ping-%d", i)
			c.Write([]byte{'F'})
			c.Write([]byte(payload))
			c.SetReadDeadline(time.Now().Add(time.Second))
			got := make([]byte, len(payload))
			if _, err := io.ReadFull(c, got); err != nil || string(got) != payload {
				t.Fatalf("steps %v: forward %d got %q: %v", steps, i, got, err)
			}
		}
		select {
		case err := <-done:
			t.Fatalf("steps %v: relay stopped: %v", steps, err)
		default:
		}
		bridges.Close()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("relay stopped without an error")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("relay kept running after the cloud relay was gone")
		}
	})
	assertLinkPeerAlive(t, client)
}
