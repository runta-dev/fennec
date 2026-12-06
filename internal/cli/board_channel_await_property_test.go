package cli

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math/rand"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"fennec/internal/control"
	"fennec/internal/proptest"
	"fennec/internal/terminalstream"
)

// Every cloud board call made while the daemon connects is answered as soon
// as the channel comes within the wait, however many wait and whenever it
// comes; without a channel each one gives up with a retryable not_ready.
func TestPropertyBoardCallsAwaitCloudChannel(t *testing.T) {
	defer func(wait time.Duration) { cloudChannelWait = wait }(cloudChannelWait)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverInput, clientInput := io.Pipe()
	serverOutput, clientOutput := io.Pipe()
	defer clientInput.Close()
	defer serverOutput.Close()
	go terminalstream.ServeWithSockets(ctx, serverInput, clientOutput, nil, nil, nil, nil, func(context.Context, string) (net.Conn, error) {
		local, remote := net.Pipe()
		go func() {
			defer remote.Close()
			if _, err := http.ReadRequest(bufio.NewReader(remote)); err == nil {
				io.WriteString(remote, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nConnection: close\r\n\r\n{}")
			}
		}()
		return local, nil
	})
	transport, err := startTestTransport(ctx, clientInput, serverOutput)
	if err != nil {
		t.Fatal(err)
	}
	proptest.Run(t, 20, func(t *testing.T, r *rand.Rand) {
		s := &daemonServices{}
		callers := 1 + r.Intn(8)
		arrives := r.Intn(3) > 0
		delay := time.Duration(r.Intn(3000)) * time.Microsecond
		cloudChannelWait = 5 * time.Millisecond
		if arrives {
			cloudChannelWait = 2 * time.Second
		}
		errs := make([]error, callers)
		var group sync.WaitGroup
		for i := range callers {
			group.Go(func() {
				_, errs[i] = boardClient{s: s}.call(ctx, http.MethodGet, "/v1/projects/p/requests/index", nil)
			})
		}
		if arrives {
			time.Sleep(delay)
			s.mu.Lock()
			s.channel = &terminalChannel{ctx: ctx, transport: transport}
			s.channelSetLocked()
			s.mu.Unlock()
		}
		group.Wait()
		for i, err := range errs {
			var fault *control.Fault
			if arrives && err != nil || !arrives && !(errors.As(err, &fault) && fault.Code == "not_ready" && fault.Retryable) {
				t.Fatalf("caller %d of %d: %v; channel arrives=%v after %s", i, callers, err, arrives, delay)
			}
		}
	})
}
