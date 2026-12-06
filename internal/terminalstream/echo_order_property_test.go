package terminalstream

import (
	"context"
	"math/rand"
	"net"
	"testing"
	"time"

	"fennec/internal/proptest"
)

type propertyEchoConn struct {
	net.Conn
	echo  *echoAcker
	reply bool
}

func (c *propertyEchoConn) Write(p []byte) (int, error) {
	if c.reply {
		c.echo.observe()
	}
	return len(p), nil
}

// Output the agent echoes while its input is still being written counts as
// the reaction to that input, so every echoed key is acknowledged as drawn.
func TestPropertyEchoDuringInputWriteIsAcknowledged(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		echo := newEchoAcker()
		conn := &propertyEchoConn{echo: echo}
		session := &serverSession{ctx: ctx, cancel: cancel, input: make(chan Frame, 1), conn: conn, echo: echo}
		credits := make(chan struct{}, 1)
		done := make(chan struct{})
		go func() {
			defer close(done)
			session.pumpInput("echo-order", func(frame Frame) error {
				if frame.Type == "input_credit" {
					credits <- struct{}{}
				}
				return nil
			})
		}()
		defer func() { cancel(); <-done }()
		for seq := uint64(1); seq <= uint64(1+r.Intn(8)); seq++ {
			conn.reply = r.Intn(3) != 0
			session.input <- Frame{Type: "input", Data: []byte(proptest.Word(r, 4)), Seq: seq}
			<-credits
			frame, ok := echo.due(time.Now().Add(echoTimeout))
			want := 1
			if conn.reply {
				want = 0
			}
			if !ok || frame.Seq != seq || frame.Code != want {
				t.Fatalf("key %d echoed %v: ack %+v %v, want code %d", seq, conn.reply, frame, ok, want)
			}
		}
	})
}
