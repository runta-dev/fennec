package computer

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fennec/internal/filewatch"
	"fennec/internal/terminalstream"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
)

type Record struct {
	URLs      []string `json:"urls,omitempty"`
	Profile   string   `json:"profile,omitempty"`
	TargetID  string   `json:"target_id,omitempty"`
	ID        string   `json:"id"`
	Project   string   `json:"project"`
	State     string   `json:"state"`
	Message   int      `json:"message"`
	Number    int      `json:"number,omitempty"`
	Session   *Session `json:"-"`
	streams   int
	lastInput time.Time
}

type Service struct {
	Home              string
	mu                sync.Mutex
	shared            *Session
	records           map[string]*Record
	trace             *streamTrace
	egress            *egressPriority
	ctx               context.Context
	idleTimeout       time.Duration
	activeInputWindow time.Duration
	activeStreams     int
	upgrading         bool
	relaunching       bool
	upgrade           *upgradePlan
	screenEnded       chan struct{}
	onUpgrade         func()
	runningBuild      terminalstream.BuildInfo
	binaryLink        string
	startSession      func(context.Context, string) (*Session, error)
	recoveryDelays    []time.Duration
}

func serviceSocket(home string) string {
	return filepath.Join(home, ".fen", "computer", "service.sock")
}

func DialService(ctx context.Context, home string) (net.Conn, error) {
	EnsureFreshService(ctx, home)
	path := serviceSocket(home)
	dial := func() (net.Conn, error) { return (&net.Dialer{}).DialContext(ctx, "unix", path) }
	if connection, err := dial(); err == nil {
		return connection, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	executable, err := preferredServiceBinary(home)
	if err != nil {
		return nil, err
	}
	if err := startDetachedService(home, executable); err != nil {
		return nil, err
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(15 * time.Second)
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
	defer func() {
		if lock != nil {
			lock.Close()
		}
	}()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	os.Remove(path)
	listener, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer func() {
		if listener != nil {
			listener.Close()
		}
	}()
	if err := os.Chmod(path, 0600); err != nil {
		return err
	}
	serveCtx, serveCancel := context.WithCancel(ctx)
	defer serveCancel()
	service := &Service{
		Home:         home,
		records:      make(map[string]*Record),
		trace:        openStreamTrace(),
		egress:       newEgressPriority(),
		ctx:          serveCtx,
		screenEnded:  make(chan struct{}, 1),
		runningBuild: terminalstream.ExecutableBuild(),
	}
	service.egress.reset()
	var egressCloseOnce sync.Once
	closeEgress := func() { egressCloseOnce.Do(service.egress.close) }
	defer closeEgress()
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
	service.onUpgrade = func() {
		go func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdownCtx)
			_ = server.Close()
		}()
	}
	detached := false
	closeShared := func() {
		service.mu.Lock()
		shared := service.shared
		service.shared = nil
		service.mu.Unlock()
		if shared != nil {
			shared.Close()
		}
		removeSessionState(home)
	}
	defer func() {
		if !detached {
			closeShared()
		}
	}()
	service.adoptOrRecoverShared(serveCtx)
	go service.watchUpgrade(serveCtx, 30*time.Second, 2*time.Second)

	serveErr := server.Serve(listener)
	serveCancel()

	service.mu.Lock()
	plan := service.upgrade
	service.mu.Unlock()
	if plan != nil {
		// Preserve the shared browser across binary upgrades so open tabs
		// and CDP monitor connections stay alive (FEN-1004).
		detached = true
	} else {
		closeShared()
	}
	closeEgress()
	listener.Close()
	listener = nil
	os.Remove(path)
	lock.Close()
	lock = nil

	if plan != nil {
		logUpgrade(home, plan.Reason, plan.From, plan.To)
		if startErr := startDetachedService(home, plan.Binary); startErr != nil {
			logServiceLine(home, fmt.Sprintf("failed to start upgraded binary %s: %v", plan.Binary, startErr))
			return startErr
		}
		return nil
	}
	if errors.Is(serveErr, http.ErrServerClosed) && ctx.Err() != nil {
		return nil
	}
	return serveErr
}

func (service *Service) adoptOrRecoverShared(ctx context.Context) {
	session, hadState, err := adoptSession(ctx, service.Home)
	if err != nil {
		logServiceLine(service.Home, fmt.Sprintf("ignoring corrupt session state: %v", err))
		return
	}
	if session != nil {
		service.mu.Lock()
		service.shared = session
		service.mu.Unlock()
		logServiceLine(service.Home, fmt.Sprintf("adopted existing shared browser (pid=%d, display=%s)", session.BrowserPID(), session.Display))
		go service.watchShared(session)
		return
	}
	if hadState {
		logServiceLine(service.Home, "previous shared browser is no longer running; scheduling automatic relaunch")
		service.scheduleBrowserRecovery()
	}
}

func (service *Service) watchShared(watched *Session) {
	ctx := service.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if watched.adopted {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		cdpFailures := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !watched.Running() {
				break
			}
			if watched.cdpAlive(ctx) {
				cdpFailures = 0
			} else {
				// FEN-1198: while the user is actively interacting in a live
				// browser, never kill a still-running Chromium on transient
				// CDP probe slowness.
				if service.hasActiveUserInput(watched) {
					cdpFailures = 0
					continue
				}
				cdpFailures++
				if cdpFailures >= 6 {
					break
				}
			}
		}
	} else if len(watched.done) > 0 {
		select {
		case <-ctx.Done():
			return
		case <-watched.done[len(watched.done)-1]:
		}
	} else {
		return
	}

	service.mu.Lock()
	if service.upgrading || ctx.Err() != nil {
		service.mu.Unlock()
		return
	}
	if service.shared == watched {
		service.shared = nil
	}
	store := board.Store{Home: service.Home, Role: "cloud"}
	ended := false
	for _, record := range service.records {
		if record.Session == watched && record.State == "active" {
			record.State = "failed"
			store.FinishComputer(record.Project, record.ID, "failed")
			ended = true
		}
	}
	service.mu.Unlock()

	watched.Close()
	removeSessionState(service.Home)
	logServiceLine(service.Home, fmt.Sprintf("shared browser exited unexpectedly (pid=%d); scheduling automatic relaunch", watched.BrowserPID()))
	if ended {
		service.notifyScreenEnded()
	}
	service.scheduleBrowserRecovery()
}

func (service *Service) scheduleBrowserRecovery() {
	ctx := service.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	service.mu.Lock()
	if service.upgrading || service.relaunching || ctx.Err() != nil {
		service.mu.Unlock()
		return
	}
	service.relaunching = true
	delays := service.recoveryDelays
	if len(delays) == 0 {
		delays = []time.Duration{2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}
	}
	service.mu.Unlock()

	go func() {
		defer func() {
			service.mu.Lock()
			service.relaunching = false
			service.mu.Unlock()
		}()
		for attempt := 0; ; attempt++ {
			delay := delays[min(attempt, len(delays)-1)]
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			service.mu.Lock()
			if service.upgrading || ctx.Err() != nil {
				service.mu.Unlock()
				return
			}
			if service.shared != nil && service.shared.Running() {
				service.mu.Unlock()
				return
			}
			startCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			session, _, err := service.ensureSharedLocked(startCtx, "about:blank")
			cancel()
			service.mu.Unlock()
			if err != nil {
				logServiceLine(service.Home, fmt.Sprintf("automatic browser relaunch failed (attempt %d): %v", attempt+1, err))
				continue
			}
			logServiceLine(service.Home, fmt.Sprintf("shared browser relaunched automatically (pid=%d, display=%s)", session.BrowserPID(), session.Display))
			return
		}
	}()
}

func (service *Service) ensureSharedLocked(ctx context.Context, initialURL string) (*Session, bool, error) {
	if service.shared != nil && service.shared.Running() {
		return service.shared, false, nil
	}
	if service.shared != nil {
		service.shared.Close()
		service.shared = nil
		removeSessionState(service.Home)
	}
	startFn := service.startSession
	if startFn == nil {
		startFn = Start
	}
	session, err := startFn(ctx, initialURL)
	if err != nil {
		return nil, false, err
	}
	service.shared = session
	if err := saveSessionState(service.Home, session); err != nil {
		logServiceLine(service.Home, fmt.Sprintf("failed to persist shared browser state: %v", err))
	}
	go service.watchShared(session)
	go service.pruneRestoredBlankTabs(session)
	return session, true, nil
}

// pruneRestoredBlankTabs removes the duplicate about:blank tabs a fresh launch
// leaves behind once session restore has reopened the previous tabs. Restore
// finishes asynchronously, so it checks a few times while the browser settles.
func (service *Service) pruneRestoredBlankTabs(session *Session) {
	ctx := service.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	for _, delay := range []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second} {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		pruneCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		session.PruneBlankTabs(pruneCtx, service.activeTargets())
		cancel()
	}
}

// activeTargets returns the tab IDs of open browser messages, which pruning
// must never close.
func (service *Service) activeTargets() map[string]bool {
	service.mu.Lock()
	defer service.mu.Unlock()
	return service.activeTargetsLocked()
}

func (service *Service) activeTargetsLocked() map[string]bool {
	keep := map[string]bool{}
	for _, record := range service.records {
		if record.TargetID != "" && record.State == "active" {
			keep[record.TargetID] = true
		}
	}
	return keep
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
	if request.Method == "GET" && request.URL.Path == "/cdp" {
		service.cdp(writer, request)
		return
	}
	if request.Method == "GET" && request.URL.Path == "/version" {
		service.handleVersion(writer, request)
		return
	}
	if request.Method == "POST" && request.URL.Path == "/upgrade" {
		service.handleUpgrade(writer, request)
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
	if request.Method == "GET" && request.URL.Path == "/view-status" {
		state := service.viewState(record, false)
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(map[string]string{"state": state})
		return
	}
	if request.Method == "GET" && request.URL.Path == "/vnc" {
		service.stream(writer, request, record)
		return
	}
	if request.Method == "POST" && request.URL.Path == "/done" {
		if err := (board.Store{Home: service.Home, Role: "cloud"}).FinishComputer(record.Project, record.ID, "done"); err != nil {
			http.Error(writer, "could not complete message", 500)
			return
		}
		service.mu.Lock()
		record.State = "done"
		service.mu.Unlock()
		service.notifyScreenEnded()
		_ = record.Session.CloseTab(request.Context(), record.TargetID)
	} else if request.Method != "GET" || request.URL.Path != "/status" {
		http.NotFound(writer, request)
		return
	}
	service.viewState(record, false)
	service.mu.Lock()
	defer service.mu.Unlock()
	if record.State == "active" && !record.Session.Running() {
		record.State = "failed"
		(board.Store{Home: service.Home, Role: "cloud"}).FinishComputer(record.Project, record.ID, "failed")
	}
	writer.Header().Set("Content-Type", "application/json")
	if record.State == "active" {
		record.URLs = record.Session.URLsForTarget(request.Context(), record.TargetID)
	}
	json.NewEncoder(writer).Encode(record)
}

func (service *Service) cdp(writer http.ResponseWriter, request *http.Request) {
	service.mu.Lock()
	session, _, err := service.ensureSharedLocked(request.Context(), "about:blank")
	service.mu.Unlock()
	if err != nil {
		http.Error(writer, "browser could not start; check cloud computer setup", 503)
		return
	}
	endpoint, err := session.WaitCDP(request.Context())
	if err != nil {
		http.Error(writer, "browser DevTools unavailable", 503)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(endpoint)
}

func (service *Service) start(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		URL     string `json:"url"`
		Project string `json:"project"`
		Title   string `json:"title"`
		Number  int    `json:"number,omitempty"`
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
	if service.upgrading {
		http.Error(writer, "browser service restarting for upgrade", http.StatusServiceUnavailable)
		return
	}
	// FEN-1198: if the user is actively interacting with an open screen in this
	// project, never retire it out from under them. For the same request, reuse
	// the live screen directly; for a different request, open the new tab in
	// the background and keep the active screen unretired.
	interactive := service.activeInteractiveRecordLocked(input.Project)
	if interactive != nil && (input.Number == 0 || interactive.Number == input.Number) {
		writer.Header().Set("Content-Type", "application/json")
		json.NewEncoder(writer).Encode(interactive)
		return
	}
	session, startedFresh, err := service.ensureSharedLocked(request.Context(), input.URL)
	if err != nil {
		http.Error(writer, "browser could not start; check cloud computer setup", 503)
		return
	}
	if _, err := session.WaitCDP(request.Context()); err != nil {
		http.Error(writer, "browser DevTools unavailable", 503)
		return
	}
	var targetID string
	if startedFresh {
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			pages := session.pages(request.Context())
			if len(pages) > 0 {
				targetID = pages[0].ID
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	} else {
		targetID, err = session.OpenTab(request.Context(), input.URL, interactive == nil)
		if err != nil {
			http.Error(writer, "could not open browser tab", 503)
			return
		}
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		http.Error(writer, "browser unavailable", 500)
		return
	}
	id := hex.EncodeToString(nonce)
	keepMessageID := 0
	if interactive != nil {
		keepMessageID = interactive.Message
	}
	message, err := store.PostComputerForThreadKeeping(input.Project, input.Title, id, input.Number, keepMessageID)
	if err != nil {
		if !startedFresh && targetID != "" {
			_ = session.CloseTab(request.Context(), targetID)
		}
		http.Error(writer, "could not post browser message", 500)
		return
	}
	for _, existing := range service.records {
		if existing != interactive && existing.Project == input.Project && existing.State == "active" {
			existing.State = "done"
		}
	}
	record := &Record{
		ID:       id,
		Project:  input.Project,
		State:    "active",
		Message:  message.ID,
		Number:   input.Number,
		Profile:  session.profileDir(),
		TargetID: targetID,
		Session:  session,
	}
	service.records[id] = record
	session.PruneBlankTabs(request.Context(), service.activeTargetsLocked())
	writer.Header().Set("Content-Type", "application/json")
	json.NewEncoder(writer).Encode(record)
}

func (service *Service) stream(writer http.ResponseWriter, request *http.Request, record *Record) {
	service.mu.Lock()
	if service.upgrading {
		service.mu.Unlock()
		http.Error(writer, "browser service restarting for upgrade", http.StatusServiceUnavailable)
		return
	}
	service.activeStreams++
	record.streams++
	service.mu.Unlock()
	defer func() {
		service.mu.Lock()
		service.activeStreams--
		record.streams--
		service.mu.Unlock()
		service.notifyScreenEnded()
	}()
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	if service.ctx != nil {
		stop := context.AfterFunc(service.ctx, cancel)
		defer stop()
	}
	store := board.Store{Home: service.Home, Role: "cloud"}
	changes := filewatch.Watch(ctx, []string{filepath.Join(store.MainDir(record.Project), "computers.json")}, time.Second)
	if service.viewState(record, request.URL.Query().Get("resume") == "1") != "active" {
		http.Error(writer, "screen stopped", http.StatusGone)
		return
	}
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
	activity := make(chan struct{}, 1)
	go func() {
		defer connection.Close()
		defer socket.Close()
		for {
			service.mu.Lock()
			remaining := time.Until(record.lastInput.Add(service.idleLimit()))
			service.mu.Unlock()
			timer := time.NewTimer(max(remaining, time.Millisecond))
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-changes:
			case <-activity:
			case <-timer.C:
			}
			timer.Stop()
			if service.viewState(record, false) != "active" {
				return
			}
		}
	}()
	socket.SetReadLimit(1 << 20)
	trace := service.trace.stream()
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		defer socket.Close()
		buffer := make([]byte, 16384)
		var sent int64
		for {
			count, err := connection.Read(buffer)
			if count > 0 {
				service.trace.mark(trace, "vnc", sent+int64(count))
				if err := socket.WriteMessage(websocket.BinaryMessage, buffer[:count]); err != nil {
					return
				}
				sent += int64(count)
				service.trace.mark(trace, "ws", sent)
			}
			if err != nil {
				return
			}
		}
	}()
	var received int64
	input := newInputScanner()
	for {
		kind, data, err := socket.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage {
			break
		}
		if _, err := io.Copy(connection, bytes.NewReader(data)); err != nil {
			break
		}
		received += int64(len(data))
		service.trace.mark(trace, "up", received)
		if input.feed(data) {
			service.mu.Lock()
			record.lastInput = time.Now()
			service.mu.Unlock()
			select {
			case activity <- struct{}{}:
			default:
			}
			service.egress.touch(time.Now())
		}
	}
	connection.Close()
	<-ended
}

func (service *Service) idleLimit() time.Duration {
	if service.idleTimeout > 0 {
		return service.idleTimeout
	}
	return 5 * time.Minute
}

func (service *Service) activeInputLimit() time.Duration {
	if service.activeInputWindow > 0 {
		return service.activeInputWindow
	}
	return 60 * time.Second
}

func (service *Service) activeInteractiveRecordLocked(project string) *Record {
	limit := service.activeInputLimit()
	for _, record := range service.records {
		if record.Project != project || record.State != "active" || record.streams <= 0 {
			continue
		}
		if !record.lastInput.IsZero() && time.Since(record.lastInput) < limit {
			return record
		}
	}
	return nil
}

func (service *Service) hasActiveUserInput(session *Session) bool {
	service.mu.Lock()
	defer service.mu.Unlock()
	limit := service.activeInputLimit()
	for _, record := range service.records {
		if record.Session != session || record.State != "active" || record.streams <= 0 {
			continue
		}
		if !record.lastInput.IsZero() && time.Since(record.lastInput) < limit {
			return true
		}
	}
	return false
}

func (service *Service) viewState(record *Record, resume bool) string {
	service.mu.Lock()
	defer service.mu.Unlock()
	state, err := (board.Store{Home: service.Home, Role: "cloud"}).ComputerState(record.Project, record.ID)
	if err != nil {
		return "closed"
	}
	if state != "active" {
		wasActive := record.State == "active"
		record.State = state
		if wasActive {
			service.notifyScreenEnded()
		}
		return state
	}
	if record.State != "active" {
		return record.State
	}
	if resume || record.lastInput.IsZero() {
		record.lastInput = time.Now()
	}
	if time.Since(record.lastInput) >= service.idleLimit() {
		return "idle"
	}
	return "active"
}
