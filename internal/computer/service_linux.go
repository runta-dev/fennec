package computer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

type Record struct {
	URLs    []string `json:"urls,omitempty"`
	Profile string   `json:"profile,omitempty"`
	ID      string   `json:"id"`
	Project string   `json:"project"`
	State   string   `json:"state"`
	Message int      `json:"message"`
	Session *Session `json:"-"`
}

type Service struct {
	Home    string
	mu      sync.Mutex
	records map[string]*Record
}

func serviceSocket(home string) string {
	return filepath.Join(home, ".fen", "computer", "service.sock")
}

func DialService(ctx context.Context, home string) (net.Conn, error) {
	path := serviceSocket(home)
	dial := func() (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "unix", path) }
	if connection, err := dial(); err == nil {
		return connection, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	command := exec.Command(executable, "computer", "serve")
	command.Env = append(os.Environ(), "HOME="+home)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return nil, err
	}
	go command.Wait()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		if connection, err := dial(); err == nil {
			return connection, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, errors.New("browser service failed to start")
		case <-ticker.C:
		}
	}
}

func Serve(ctx context.Context, home string) error {
	path := serviceSocket(home)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(filepath.Dir(path), "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	service := &Service{Home: home, records: make(map[string]*Record)}
	store := board.Store{Home: home, Role: "cloud"}
	projects, err := store.MainProjects()
	if err != nil {
		return err
	}
	for _, project := range projects {
		channel, err := store.Main(project)
		if err != nil {
			return err
		}
		for _, message := range channel.Messages {
			if message.Computer != nil && message.Computer.State == "active" {
				if err := store.FinishComputer(project, message.Computer.ID, "failed"); err != nil {
					return err
				}
			}
		}
	}
	server := &http.Server{Handler: service, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()
	defer func() {
		for _, record := range service.records {
			record.Session.Close()
		}
	}()
	return server.Serve(listener)
}

func (service *Service) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Host != "computer.fennec" || request.Header.Get("Origin") != "" {
		http.Error(writer, "access denied", http.StatusForbidden)
		return
	}
	writer.Header().Set("Cache-Control", "no-store")
	if request.Method == "POST" && request.URL.Path == "/sessions" {
		service.start(writer, request)
		return
	}
	id := request.URL.Query().Get("id")
	service.mu.Lock()
	record := service.records[id]
	service.mu.Unlock()
	if record == nil {
		http.NotFound(writer, request)
		return
	}
	if request.Method == "GET" && request.URL.Path == "/vnc" {
		service.stream(writer, request, record)
		return
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	if request.Method == "POST" && request.URL.Path == "/done" {
		if err := (board.Store{Home: service.Home, Role: "cloud"}).FinishComputer(record.Project, record.ID, "done"); err != nil {
			record.Session.Close()
			record.State = "failed"
			http.Error(writer, "could not complete message", 500)
			return
		}
		record.Session.Close()
		record.State = "done"
	} else if request.Method != "GET" || request.URL.Path != "/status" {
		http.NotFound(writer, request)
		return
	}
	if record.State == "active" && !record.Session.Running() {
		record.State = "failed"
		(board.Store{Home: service.Home, Role: "cloud"}).FinishComputer(record.Project, record.ID, "failed")
	}
	writer.Header().Set("Content-Type", "application/json")
	if record.State == "active" {
		record.URLs = record.Session.URLs(request.Context())
	}
	json.NewEncoder(writer).Encode(record)
}

func (service *Service) start(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		URL     string `json:"url"`
		Project string `json:"project"`
		Title   string `json:"title"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 16<<10)).Decode(&input); err != nil {
		http.Error(writer, "invalid browser request", 400)
		return
	}
	if err := ValidateURL(input.URL); err != nil {
		http.Error(writer, err.Error(), 400)
		return
	}
	store := board.Store{Home: service.Home, Role: "cloud"}
	if _, err := store.Project(input.Project); err != nil {
		http.Error(writer, "project not found", 404)
		return
	}
	if input.Title == "" {
		http.Error(writer, "a message is required", 400)
		return
	}
	service.mu.Lock()
	defer service.mu.Unlock()
	session, err := Start(request.Context(), input.URL)
	if err != nil {
		http.Error(writer, "browser could not start; check cloud computer setup", 503)
		return
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		session.Close()
		http.Error(writer, "browser unavailable", 500)
		return
	}
	id := hex.EncodeToString(nonce)
	message, err := store.PostComputer(input.Project, input.Title, id)
	if err != nil {
		session.Close()
		http.Error(writer, "could not post browser message", 500)
		return
	}
	record := &Record{ID: id, Project: input.Project, State: "active", Message: message.ID, Session: session}
	record.Profile = filepath.Join(session.Root, "profile")
	service.records[id] = record
	go func() {
		<-session.done[len(session.done)-1]
		service.mu.Lock()
		defer service.mu.Unlock()
		if record.State == "active" {
			record.State = "failed"
			store.FinishComputer(record.Project, record.ID, "failed")
			session.Close()
		}
	}()
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(record)
}

func (service *Service) stream(writer http.ResponseWriter, request *http.Request, record *Record) {
	connection, err := record.Session.Dial(request.Context())
	if err != nil {
		http.Error(writer, "browser unavailable", 410)
		return
	}
	defer connection.Close()
	upgrader := websocket.Upgrader{ReadBufferSize: 16384, WriteBufferSize: 16384, Subprotocols: []string{"binary"}}
	socket, err := upgrader.Upgrade(writer, request, nil)
	if err != nil {
		return
	}
	defer socket.Close()
	socket.SetReadLimit(1 << 20)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer socket.Close()
		buffer := make([]byte, 16384)
		for {
			count, err := connection.Read(buffer)
			if count > 0 {
				if err := socket.WriteMessage(websocket.BinaryMessage, buffer[:count]); err != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		kind, data, err := socket.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage {
			break
		}
		if _, err := io.Copy(connection, bytes.NewReader(data)); err != nil {
			break
		}
	}
	connection.Close()
	<-ended
}
