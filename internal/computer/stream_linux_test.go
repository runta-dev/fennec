package computer

import (
	"bytes"
	"fennec/internal/board"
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
	service, record, store := streamRecord(t, root)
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
	if err := store.FinishComputer(record.Project, record.ID, "done"); err != nil {
		t.Fatal(err)
	}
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

func streamRecord(t *testing.T, root string) (*Service, *Record, board.Store) {
	t.Helper()
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Screen test"})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	message, err := store.PostComputer(project.ID, "Continue", id)
	if err != nil {
		t.Fatal(err)
	}
	record := &Record{ID: id, Project: project.ID, Message: message.ID, State: "active", Session: &Session{Root: root}}
	return &Service{Home: store.Home, records: map[string]*Record{id: record}}, record, store
}

func TestStreamCompletionClosesBothConnections(t *testing.T) {
	for _, completion := range []string{"worker", "form", "retired", "idle"} {
		t.Run(completion, func(t *testing.T) {
			root := t.TempDir()
			listener, err := net.Listen("unix", filepath.Join(root, "vnc.sock"))
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			service, record, store := streamRecord(t, root)
			otherProject, err := store.CreateProject(board.Project{Name: "Other project"})
			if err != nil {
				t.Fatal(err)
			}
			otherID := strings.Repeat("b", 32)
			if _, err := store.PostComputer(otherProject.ID, "Other screen", otherID); err != nil {
				t.Fatal(err)
			}
			other := &Record{ID: otherID, Project: otherProject.ID, State: "active", Session: record.Session}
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
			if completion == "form" || completion == "retired" {
				request, err := store.CreateRequest(record.Project, "tester", "Continue", "Continue")
				if err != nil {
					t.Fatal(err)
				}
				form, err := store.PostForm(record.Project, "Continue", board.MessageForm{Kind: "task", Number: request.Number, Entry: &board.ActionEntry{ComputerMessage: record.Message}})
				if err != nil {
					t.Fatal(err)
				}
				if completion == "retired" {
					_, err = store.PostForm(record.Project, "Replacement", board.MessageForm{Kind: "task", Number: request.Number, Entry: &board.ActionEntry{URL: "https://example.com"}})
				} else {
					_, err = store.SubmitForm(record.Project, form.ID, board.FormSubmission{Action: "done", Author: "tester"})
				}
				if err != nil {
					t.Fatal(err)
				}
			} else if completion == "worker" {
				if err := store.FinishComputer(record.Project, record.ID, "done"); err != nil {
					t.Fatal(err)
				}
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

func TestNewScreenInSameChannelClosesEarlierStream(t *testing.T) {
	root := t.TempDir()
	listener, err := net.Listen("unix", filepath.Join(root, "vnc.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	service, record, store := streamRecord(t, root)
	peers := make(chan net.Conn, 2)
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
		service.stream(writer, request, record)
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

	if _, err := store.PostComputer(record.Project, "Replacement screen", strings.Repeat("b", 32)); err != nil {
		t.Fatal(err)
	}
	client.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := client.ReadMessage(); err == nil || isTimeout(err) {
		t.Fatalf("superseded viewer connection was not closed: %v", err)
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil || isTimeout(err) {
		t.Fatalf("superseded VNC connection was not closed: %v", err)
	}
	reopened, response, err := websocket.DefaultDialer.Dial(address, nil)
	if err == nil {
		reopened.Close()
		t.Fatal("superseded stream reopened")
	}
	if response == nil || response.StatusCode != http.StatusGone {
		t.Fatalf("expected gone: %v %v", response, err)
	}
}

func TestActiveInteractiveScreenNotRetiredBySameRequestStart(t *testing.T) {
	store := board.Store{Home: t.TempDir(), Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Interactive guard"})
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("c", 32)
	msg, err := store.PostComputerForThread(project.ID, "Sign in to Google", id, 1156)
	if err != nil {
		t.Fatal(err)
	}
	record := &Record{
		ID:        id,
		Project:   project.ID,
		State:     "active",
		Message:   msg.ID,
		Number:    1156,
		streams:   1,
		lastInput: time.Now(),
	}
	service := &Service{
		Home:              store.Home,
		records:           map[string]*Record{id: record},
		activeInputWindow: time.Minute,
	}
	body := `{"url":"https://accounts.google.com","project":"` + project.ID + `","title":"Sign in again","number":1156}`
	req := httptest.NewRequest(http.MethodPost, "http://computer.fennec/sessions", strings.NewReader(body))
	resp := httptest.NewRecorder()
	service.ServeHTTP(resp, req)
	if resp.Code != http.StatusOK {
		t.Fatalf("expected 200 reusing active interactive screen, got %d: %s", resp.Code, resp.Body.String())
	}
	if !strings.Contains(resp.Body.String(), `"id":"`+id+`"`) {
		t.Fatalf("expected existing screen id %s, got %s", id, resp.Body.String())
	}
	state, err := store.ComputerState(project.ID, id)
	if err != nil || state != "active" {
		t.Fatalf("expected board state to remain active, got %q err=%v", state, err)
	}
}

func isTimeout(err error) bool {
	value, ok := err.(net.Error)
	return ok && value.Timeout()
}
