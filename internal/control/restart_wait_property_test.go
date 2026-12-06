package control

import (
	"context"
	"encoding/json"
	"math/rand"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// Through any sequence of restart rejections and dropped connections from a
// daemon that announced its restart, a call waits for the replacement and runs
// exactly once; without an announced restart a dropped connection fails at once.
func TestPropertyControlCallWaitsThroughRestartWithoutDuplicates(t *testing.T) {
	poll := RestartPollDelay
	t.Cleanup(func() { RestartPollDelay = poll })
	RestartPollDelay = time.Millisecond
	t.Chdir(t.TempDir())
	proptest.Run(t, 15, func(t *testing.T, r *rand.Rand) {
		socket := "control-" + proptest.Word(r, 8) + ".sock"
		listener, err := net.Listen("unix", socket)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		announced := r.Intn(4) != 0
		var steps []string
		if announced {
			if err := MarkRestarting(socket); err != nil {
				t.Fatal(err)
			}
			defer ClearRestarting(socket)
			steps = append(steps, "restarting")
			for i := 0; i < r.Intn(4); i++ {
				steps = append(steps, proptest.Pick(r, "restarting", "drop"))
			}
			steps = append(steps, "drop", "ok")
		} else {
			steps = []string{"drop", "ok"}
		}
		var connections, executed atomic.Int64
		go func() {
			for {
				conn, err := listener.Accept()
				if err != nil {
					return
				}
				n := int(connections.Add(1)) - 1
				step := "ok"
				if n < len(steps) {
					step = steps[n]
				}
				var request Request
				if json.NewDecoder(conn).Decode(&request) != nil {
					conn.Close()
					continue
				}
				switch step {
				case "restarting":
					json.NewEncoder(conn).Encode(Response{Version: Version, ID: request.ID, Error: &Fault{Code: CodeDaemonRestarting, Message: "restarting", Retryable: true}})
				case "ok":
					executed.Add(1)
					json.NewEncoder(conn).Encode(Response{Version: Version, ID: request.ID, Result: json.RawMessage(`{"done":true}`)})
				}
				conn.Close()
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var result struct{ Done bool }
		err = Client{Socket: socket}.Call(ctx, "session.launch", map[string]string{"agent": proptest.Word(r, 6)}, &result)
		if !announced {
			if err == nil || connections.Load() != 1 || executed.Load() != 0 {
				t.Fatalf("unannounced drop: err=%v connections=%d executed=%d", err, connections.Load(), executed.Load())
			}
			return
		}
		if err != nil || !result.Done {
			t.Fatalf("steps %v: %v", steps, err)
		}
		if executed.Load() != 1 || connections.Load() != int64(len(steps)) {
			t.Fatalf("steps %v: executed %d times over %d connections", steps, executed.Load(), connections.Load())
		}
	})
}
