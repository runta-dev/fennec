package localssh

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"math/rand"
	"net"
	"strings"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// When a draining relay retires, a stream whose command already finished still
// delivers the local server's last bytes (the exit status) to the cloud client.
func TestPropertyDrainingRelayDeliversFinishedCommandStatus(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan struct{}, 1)
	delays := make(chan time.Duration, 1)
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err != nil {
					return
				}
				received <- struct{}{}
				time.Sleep(<-delays)
				fmt.Fprintf(conn, "status of %s", line)
			}()
		}
	}()
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		drain := NewRelayDrain()
		relayCtx, cancelRelay := context.WithCancel(context.Background())
		defer cancelRelay()
		parked := make(chan net.Conn, 2*parkedBridges)
		relayDone := make(chan error, 1)
		go func() {
			relayDone <- serveResidentRelayWithDrain(relayCtx, func(ctx context.Context) (net.Conn, error) {
				cloudEnd, macEnd := net.Pipe()
				select {
				case parked <- cloudEnd:
					return macEnd, nil
				case <-ctx.Done():
					cloudEnd.Close()
					macEnd.Close()
					return nil, ctx.Err()
				}
			}, listener.Addr().String(), drain)
		}()
		defer func() {
			cancelRelay()
			<-relayDone
			for len(parked) > 0 {
				(<-parked).Close()
			}
		}()
		cloud := <-parked
		defer cloud.Close()
		var ack [1]byte
		if _, err := cloud.Write([]byte{'H'}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.ReadFull(cloud, ack[:]); err != nil || ack[0] != 'A' {
			t.Fatalf("claim acknowledgement %q: %v", ack[0], err)
		}
		command := fmt.Sprintf("command-%d\n", r.Intn(1000))
		if _, err := io.WriteString(cloud, command); err != nil {
			t.Fatal(err)
		}
		<-received
		delays <- time.Duration(1+r.Intn(3)) * time.Millisecond
		drain.Drain(0)
		cancelRelay()
		cloud.SetReadDeadline(time.Now().Add(2 * time.Second))
		reply, _ := io.ReadAll(cloud)
		if want := "status of " + command; !strings.Contains(string(reply), want) {
			t.Fatalf("client received %q, want %q", reply, want)
		}
	})
}
