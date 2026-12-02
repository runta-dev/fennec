package computer

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestInputFlowsWhileFramebufferConsumerIsBlocked(t *testing.T) {
	root := t.TempDir()
	listener, err := net.Listen("unix", filepath.Join(root, "vnc.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	peerReady := make(chan net.Conn, 1)
	go func() {
		peer, err := listener.Accept()
		if err == nil {
			peerReady <- peer
		}
	}()
	service := &Service{}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		service.stream(writer, request, &Record{Session: &Session{Root: root}})
	}))
	defer server.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	peer := <-peerReady
	defer peer.Close()
	peer.(*net.UnixConn).SetWriteBuffer(1024)
	client.UnderlyingConn().(*net.TCPConn).SetReadBuffer(1024)
	started := make(chan struct{})
	finished := make(chan error, 1)
	go func() {
		close(started)
		_, err := io.CopyN(peer, repeatingBytes{}, 64<<20)
		finished <- err
	}()
	<-started
	time.Sleep(100 * time.Millisecond)
	select {
	case err := <-finished:
		t.Fatalf("framebuffer did not backpressure: %v", err)
	default:
	}
	input := []byte{4, 1, 0, 0, 0, 0, 0, 97}
	if err := client.WriteMessage(websocket.BinaryMessage, input); err != nil {
		t.Fatal(err)
	}
	peer.SetReadDeadline(time.Now().Add(2 * time.Second))
	actual := make([]byte, len(input))
	if _, err := io.ReadFull(peer, actual); err != nil {
		t.Fatalf("input waited for framebuffer: %v", err)
	}
	if !bytes.Equal(actual, input) {
		t.Fatalf("input changed: %v", actual)
	}
	select {
	case err := <-finished:
		t.Fatalf("framebuffer unexpectedly drained: %v", err)
	default:
	}
}

type repeatingBytes struct{}

func (repeatingBytes) Read(data []byte) (int, error) { clear(data); return len(data), nil }
