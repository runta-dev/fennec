package sshcarrier

import (
	"bytes"
	"io"
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fennec/internal/proptest"

	"golang.org/x/crypto/ssh"
)

// Every chunk of stdin the remote side accepts counts as runtime activity,
// so an upload that prints nothing never looks stalled, and the bridged bytes
// arrive intact.
func TestPropertyCarrierUploadCountsAsActivity(t *testing.T) {
	proptest.Run(t, 40, func(t *testing.T, r *rand.Rand) {
		upload := make([]byte, 1+r.Intn(64<<10))
		r.Read(upload)
		output := make([]byte, proptest.Pick(r, 0, 0, r.Intn(512)))
		r.Read(output)
		localRequests, remoteRequests := make(chan *ssh.Request), make(chan *ssh.Request)
		local := &uploadActivityChannel{in: &uploadActivityChunks{data: upload, r: r}, onClose: func() { close(localRequests) }}
		remote := &uploadActivityChannel{in: bytes.NewReader(output), onCloseWrite: func() { close(remoteRequests) }}
		var activity atomic.Int64
		done := make(chan struct{})
		go func() { bridge(local, localRequests, remote, remoteRequests, &activity); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("bridge did not finish")
		}
		remote.mu.Lock()
		defer remote.mu.Unlock()
		if !bytes.Equal(remote.received.Bytes(), upload) {
			t.Fatalf("remote received %d of %d bytes", remote.received.Len(), len(upload))
		}
		if activity.Load() < remote.lastWrite.UnixNano() {
			t.Fatalf("%d-byte upload with %d bytes of output: activity %d predates the last accepted write %d", len(upload), len(output), activity.Load(), remote.lastWrite.UnixNano())
		}
	})
}

type uploadActivityChunks struct {
	data []byte
	r    *rand.Rand
}

func (c *uploadActivityChunks) Read(p []byte) (int, error) {
	if len(c.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.data[:min(len(c.data), 1+c.r.Intn(8<<10))])
	c.data = c.data[n:]
	return n, nil
}

type uploadActivityChannel struct {
	in           io.Reader
	onClose      func()
	onCloseWrite func()
	mu           sync.Mutex
	received     bytes.Buffer
	lastWrite    time.Time
	closed       sync.Once
	closedWrite  sync.Once
}

func (c *uploadActivityChannel) Read(p []byte) (int, error) { return c.in.Read(p) }
func (c *uploadActivityChannel) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.received.Write(p)
	c.lastWrite = time.Now()
	return len(p), nil
}
func (c *uploadActivityChannel) Close() error {
	if c.onClose != nil {
		c.closed.Do(c.onClose)
	}
	return nil
}
func (c *uploadActivityChannel) CloseWrite() error {
	if c.onCloseWrite != nil {
		c.closedWrite.Do(c.onCloseWrite)
	}
	return nil
}
func (c *uploadActivityChannel) SendRequest(string, bool, []byte) (bool, error) { return true, nil }
func (c *uploadActivityChannel) Stderr() io.ReadWriter                          { return uploadActivityStderr{} }

type uploadActivityStderr struct{}

func (uploadActivityStderr) Read([]byte) (int, error)    { return 0, io.EOF }
func (uploadActivityStderr) Write(p []byte) (int, error) { return len(p), nil }
