package localssh

import (
	"bytes"
	"io"
	"math/rand"
	"sync"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"fennec/internal/proptest"
)

type requestReplyRemote struct {
	output  *bytes.Reader
	entered chan string
	release chan struct{}
}

func (c *requestReplyRemote) Read(p []byte) (int, error)  { return c.output.Read(p) }
func (c *requestReplyRemote) Write(p []byte) (int, error) { return len(p), nil }
func (c *requestReplyRemote) Close() error                { return nil }
func (c *requestReplyRemote) CloseWrite() error           { return nil }
func (c *requestReplyRemote) SendRequest(name string, _ bool, _ []byte) (bool, error) {
	c.entered <- name
	<-c.release
	return true, nil
}
func (c *requestReplyRemote) Stderr() io.ReadWriter { return discardStderr{} }

type requestReplyLocal struct {
	mu       sync.Mutex
	received bytes.Buffer
}

func (c *requestReplyLocal) Read([]byte) (int, error) { return 0, io.EOF }
func (c *requestReplyLocal) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.received.Write(p)
}
func (c *requestReplyLocal) Close() error                                   { return nil }
func (c *requestReplyLocal) CloseWrite() error                              { return nil }
func (c *requestReplyLocal) SendRequest(string, bool, []byte) (bool, error) { return true, nil }
func (c *requestReplyLocal) Stderr() io.ReadWriter                          { return discardStderr{} }

// A relayed channel is not finished, and so not closed toward the client,
// while one of the client's requests is still being forwarded to the Mac, even
// when the command already exited.
func TestPropertyRelayedChannelOutlivesInFlightClientRequest(t *testing.T) {
	proptest.Run(t, 30, func(t *testing.T, r *rand.Rand) {
		output := bytes.Repeat([]byte{'x'}, r.Intn(4096))
		remote := &requestReplyRemote{output: bytes.NewReader(output), entered: make(chan string), release: make(chan struct{})}
		local := &requestReplyLocal{}
		localRequests := make(chan *gossh.Request)
		remoteRequests := make(chan *gossh.Request, 1)
		done := make(chan struct{})
		go func() { relayStreams(local, localRequests, remote, remoteRequests); close(done) }()
		name := proptest.Pick(r, "exec", "env", "pty-req", "window-change")
		localRequests <- &gossh.Request{Type: name}
		if got := <-remote.entered; got != name {
			t.Fatalf("forwarded %q, want %q", got, name)
		}
		close(localRequests)
		remoteRequests <- &gossh.Request{Type: "exit-status", Payload: gossh.Marshal(struct{ Status uint32 }{uint32(r.Intn(3))})}
		close(remoteRequests)
		select {
		case <-done:
			t.Fatalf("%s request still in flight when the relayed channel finished", name)
		case <-time.After(time.Duration(2+r.Intn(3)) * time.Millisecond):
		}
		close(remote.release)
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("relayed channel never finished")
		}
		local.mu.Lock()
		defer local.mu.Unlock()
		if !bytes.Equal(local.received.Bytes(), output) {
			t.Fatalf("client received %d of %d output bytes", local.received.Len(), len(output))
		}
	})
}
