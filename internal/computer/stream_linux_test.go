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
	service, record := streamRecord(t, root)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		service.stream(writer, request, record)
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
	finishScreen(service, record)
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("completed stream drained a stale framebuffer")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("completion did not release a blocked framebuffer writer")
	}
}

type repeatingBytes struct{}

func (repeatingBytes) Read(data []byte) (int, error) { clear(data); return len(data), nil }

func finishScreen(s *Service, r *Record) {
	s.mu.Lock()
	r.State = "done"
	s.mu.Unlock()
	s.notifyScreenEnded()
}
func streamRecord(t *testing.T, root string) (*Service, *Record) {
	t.Helper()
	id := strings.Repeat("a", 32)
	record := &Record{ID: id, SessionID: "calm-fox", State: "active", Session: &Session{Root: root}}
	return &Service{Home: t.TempDir(), records: map[string]*Record{id: record}}, record
}

func TestStreamCompletionClosesBothConnections(t *testing.T) {
	for _, completion := range []string{"worker", "idle"} {
		t.Run(completion, func(t *testing.T) {
			root := t.TempDir()
			listener, err := net.Listen("unix", filepath.Join(root, "vnc.sock"))
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			service, record := streamRecord(t, root)
			otherID := strings.Repeat("b", 32)
			other := &Record{ID: otherID, SessionID: "other-session", State: "active", Session: record.Session}
			if completion == "idle" {
				service.idleTimeout = 200 * time.Millisecond
			}
			peers := make(chan net.Conn, 4)
			go func() {
				for {
					peer, err := listener.Accept()
					if err != nil {
						return
					}
					peers <- peer
				}
			}()
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				selected := record
				if request.URL.Query().Get("id") == otherID {
					selected = other
				}
				service.stream(writer, request, selected)
			}))
			defer server.Close()
			address := "ws" + strings.TrimPrefix(server.URL, "http")
			client, _, err := websocket.DefaultDialer.Dial(address, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			peer := <-peers
			defer peer.Close()
			otherClient, _, err := websocket.DefaultDialer.Dial(address+"?id="+otherID, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer otherClient.Close()
			otherPeer := <-peers
			defer otherPeer.Close()
			if completion == "worker" {
				finishScreen(service, record)
			}
			client.SetReadDeadline(time.Now().Add(2 * time.Second))
			if _, _, err := client.ReadMessage(); err == nil || isTimeout(err) {
				t.Fatalf("viewer connection was not closed: %v", err)
			}
			peer.SetReadDeadline(time.Now().Add(time.Second))
			if _, err := peer.Read(make([]byte, 1)); err == nil || isTimeout(err) {
				t.Fatalf("VNC connection was not closed: %v", err)
			}
			if completion != "idle" {
				otherPeer.SetWriteDeadline(time.Now().Add(time.Second))
				if _, err := otherPeer.Write([]byte("still streaming")); err != nil {
					t.Fatalf("unrelated VNC closed: %v", err)
				}
				otherClient.SetReadDeadline(time.Now().Add(time.Second))
				if _, data, err := otherClient.ReadMessage(); err != nil || string(data) != "still streaming" {
					t.Fatalf("unrelated viewer interrupted: %q %v", data, err)
				}
			}
			for _, suffix := range []string{"", "?resume=1"} {
				reopened, response, err := websocket.DefaultDialer.Dial(address+suffix, nil)
				if completion == "idle" && suffix != "" {
					if err != nil {
						t.Fatalf("explicit resume failed: %v", err)
					}
					reopened.Close()
					(<-peers).Close()
				} else if err == nil {
					reopened.Close()
					t.Fatal("stopped stream reopened")
				} else if response == nil || response.StatusCode != http.StatusGone {
					t.Fatalf("expected gone: %v %v", response, err)
				}
			}
		})
	}
}

func isTimeout(err error) bool {
	value, ok := err.(net.Error)
	return ok && value.Timeout()
}
