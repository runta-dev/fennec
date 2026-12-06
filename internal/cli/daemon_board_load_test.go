package cli

// FEN-1087: request count and CPU of the Mac daemon and the cloud board while
// a Desktop window sits on a quiet channel, then sends one message.
//
// Three processes, as in production: this test is the Desktop (it repeats the
// window's always-on loops below), a child is the daemon (real control socket,
// real installBoard handlers, real boardClient over a terminalstream
// transport) and a grandchild is the cloud side (terminalstream server whose
// board socket is the real board handler on its own home). Only the WAN and
// the Desktop's rendering are left out.
//
// Desktop loops repeated here, from desktop/src:
//   - follow_main_heads (app/main_channel.rs): GET /v1/main/heads?since=S&wait_ms=20000;
//     when that call fails, GET /v1/projects/{p}/main/head for every project,
//     then 10 s of sleep.
//   - the open channel's follow (app/main_channel.rs): GET
//     /v1/projects/{p}/main/bare/wait/{stamp}/after/{last id}.
//   - follow_board (app.rs): board.wait on the local board, 25 s.
//
// The loops are the same code on every revision; a difference in the
// numbers comes from the daemon and board under test. Run it with
// scripts/perf-guard/daemon-load.sh, which copies this file onto each
// revision; the test is skipped unless FENNEC_DAEMON_LOAD_OUT is set.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"fennec/internal/account"
	"fennec/internal/board"
	"fennec/internal/control"
	"fennec/internal/controlplane"
	"fennec/internal/terminalstream"
)

const (
	loadRoleEnv  = "FENNEC_DAEMON_LOAD_ROLE"
	loadDirEnv   = "FENNEC_DAEMON_LOAD_DIR"
	loadOutEnv   = "FENNEC_DAEMON_LOAD_OUT"
	loadIdleEnv  = "FENNEC_DAEMON_LOAD_IDLE_S"
	loadAfterEnv = "FENNEC_DAEMON_LOAD_AFTER_S"
	loadProjEnv  = "FENNEC_DAEMON_LOAD_PROJECTS"
)

// loadCounter counts requests by route and writes them with the process's
// CPU time whenever the process gets SIGUSR1.
type loadCounter struct {
	mu     sync.Mutex
	counts map[string]int
}

var loadIDs = regexp.MustCompile(`/v1/projects/[^/]+`)
var loadNumbers = regexp.MustCompile(`/[0-9][0-9-]*`)

func loadRoute(method, path string) string {
	path, query, _ := strings.Cut(path, "?")
	path = loadIDs.ReplaceAllString(path, "/v1/projects/{p}")
	path = loadNumbers.ReplaceAllString(path, "/{n}")
	if strings.Contains(query, "wait_ms") {
		path += "?wait_ms"
	}
	return method + " " + path
}

func (c *loadCounter) add(route string) {
	c.mu.Lock()
	c.counts[route]++
	c.mu.Unlock()
}

func (c *loadCounter) serveSnapshots(dir, role string) {
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGUSR1)
	go func() {
		for range signals {
			var usage syscall.Rusage
			_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
			c.mu.Lock()
			counts := map[string]int{}
			for k, v := range c.counts {
				counts[k] = v
			}
			c.mu.Unlock()
			data, _ := json.Marshal(map[string]any{
				"cpu_s":  loadSeconds(usage.Utime) + loadSeconds(usage.Stime),
				"counts": counts,
			})
			temp := filepath.Join(dir, role+".snap.tmp")
			if os.WriteFile(temp, data, 0o600) == nil {
				_ = os.Rename(temp, filepath.Join(dir, role+".snap"))
			}
		}
	}()
}

func loadSeconds(t syscall.Timeval) float64 {
	return float64(t.Sec) + float64(t.Usec)/1e6
}

type loadSnapshot struct {
	CPU    float64        `json:"cpu_s"`
	Counts map[string]int `json:"counts"`
}

func TestDaemonBoardLoad(t *testing.T) {
	switch os.Getenv(loadRoleEnv) {
	case "cloud":
		runLoadCloud()
		return
	case "daemon":
		runLoadDaemon()
		return
	}
	out := os.Getenv(loadOutEnv)
	if out == "" {
		t.Skip("set " + loadOutEnv + " to measure daemon and board load (scripts/perf-guard/daemon-load.sh)")
	}
	idle := loadDuration(loadIdleEnv, 300)
	after := loadDuration(loadAfterEnv, 60)
	projects := int(loadDuration(loadProjEnv, 7) / time.Second)
	// Short: the control socket lives here, and Unix socket paths are short.
	dir, err := os.MkdirTemp("", "fdl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	cloudHome := filepath.Join(dir, "cloud")
	daemonHome := filepath.Join(dir, "daemon")
	ids := seedLoadBoard(t, cloudHome, projects)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	daemon := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDaemonBoardLoad$", "-test.v=false")
	daemon.Env = append(os.Environ(), loadRoleEnv+"=daemon", loadDirEnv+"="+dir, "HOME="+daemonHome, "FENNEC_HOME="+daemonHome)
	daemon.Stdout, daemon.Stderr = os.Stderr, os.Stderr
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = daemon.Wait() }()
	socket := filepath.Join(dir, "c.sock")
	client := control.Client{Socket: socket}
	cloudPID := 0
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if data, err := os.ReadFile(filepath.Join(dir, "cloud.pid")); err == nil {
			cloudPID, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
		var answer any
		if cloudPID > 0 && client.Call(ctx, "board.context", nil, &answer) == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("daemon did not start")
		}
	}
	snapshot := func() (loadSnapshot, loadSnapshot) {
		os.Remove(filepath.Join(dir, "daemon.snap"))
		os.Remove(filepath.Join(dir, "cloud.snap"))
		_ = daemon.Process.Signal(syscall.SIGUSR1)
		_ = syscall.Kill(cloudPID, syscall.SIGUSR1)
		read := func(role string) loadSnapshot {
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				var snap loadSnapshot
				if data, err := os.ReadFile(filepath.Join(dir, role+".snap")); err == nil && json.Unmarshal(data, &snap) == nil {
					return snap
				}
				if time.Now().After(deadline) {
					t.Fatalf("no %s snapshot", role)
				}
			}
		}
		return read("daemon"), read("cloud")
	}

	desktop := &loadDesktop{client: client, projects: ids, open: ids[0]}
	loops, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	for _, loop := range []func(context.Context){desktop.followHeads, desktop.followChannel, desktop.followBoard} {
		wg.Add(1)
		go func(loop func(context.Context)) { defer wg.Done(); loop(loops) }(loop)
	}
	// Let the window settle (first reads answer at once), as a person would
	// leave it before looking away.
	time.Sleep(5 * time.Second)
	d0, c0 := snapshot()
	desktop.reset()
	idleStart := time.Now()
	time.Sleep(idle)
	d1, c1 := snapshot()
	idleTook := time.Since(idleStart)
	idleClient := desktop.reset()

	sent := time.Now()
	var message struct {
		ID int `json:"id"`
	}
	if err := client.Call(ctx, "board.local.call", map[string]any{
		"method": "POST", "path": "/v1/projects/" + desktop.open + "/main/messages",
		"body": map[string]any{"body": "FEN-1087 load probe", "client_message_id": fmt.Sprintf("fen1087-%d", time.Now().UnixNano())},
	}, &message); err != nil {
		t.Fatalf("send: %v", err)
	}
	sendMS := float64(time.Since(sent).Microseconds()) / 1000
	seen := desktop.waitSeen(message.ID, 30*time.Second)
	time.Sleep(time.Until(sent.Add(after)))
	d2, c2 := snapshot()
	afterTook := time.Since(sent)
	afterClient := desktop.reset()
	stop()
	cancel()
	wg.Wait()

	window := func(name string, took time.Duration, client map[string]int, d0, d1, c0, c1 loadSnapshot) map[string]any {
		boardCounts := diffCounts(c1.Counts, c0.Counts)
		daemonCounts := diffCounts(d1.Counts, d0.Counts)
		return map[string]any{
			"window":            name,
			"seconds":           took.Seconds(),
			"desktop_calls":     client,
			"daemon_calls":      daemonCounts,
			"daemon_calls_n":    sumCounts(daemonCounts),
			"board_requests":    boardCounts,
			"board_requests_n":  sumCounts(boardCounts),
			"daemon_cpu_s":      d1.CPU - d0.CPU,
			"board_cpu_s":       c1.CPU - c0.CPU,
			"daemon_cpu_pct":    (d1.CPU - d0.CPU) / took.Seconds() * 100,
			"board_cpu_pct":     (c1.CPU - c0.CPU) / took.Seconds() * 100,
			"board_requests_pm": float64(sumCounts(boardCounts)) / took.Minutes(),
		}
	}
	report := map[string]any{
		"source":   os.Getenv("FENNEC_DAEMON_LOAD_SOURCE"),
		"projects": len(ids),
		"boundary": "Desktop loops (heads, open channel, local board.wait) -> daemon control socket -> boardClient -> terminalstream -> cloud board handler; no WAN, no rendering",
		"idle":     window("idle", idleTook, idleClient, d0, d1, c0, c1),
		"send":     window("send", afterTook, afterClient, d1, d2, c1, c2),
		"send_ms":  sendMS,
		"send_seen_by_heads_ms": func() any {
			if seen < 0 {
				return nil
			}
			return float64(seen.Microseconds()) / 1000
		}(),
	}
	data, _ := json.MarshalIndent(report, "", "  ")
	if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s", data)
}

func loadDuration(name string, fallback int) time.Duration {
	if n, err := strconv.Atoi(os.Getenv(name)); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return time.Duration(fallback) * time.Second
}

func diffCounts(now, before map[string]int) map[string]int {
	out := map[string]int{}
	for k, v := range now {
		if d := v - before[k]; d != 0 {
			out[k] = d
		}
	}
	return out
}

func sumCounts(counts map[string]int) int {
	n := 0
	for _, v := range counts {
		n += v
	}
	return n
}

// seedLoadBoard makes a cloud board of projects, each with a channel of
// alternating person/agent messages, deterministic across revisions.
func seedLoadBoard(t *testing.T, home string, projects int) []string {
	t.Helper()
	store := board.Store{Home: home, Role: "cloud"}
	var ids []string
	for i := 0; i < projects; i++ {
		project, err := store.CreateProject(board.Project{Name: fmt.Sprintf("Load %d", i+1)})
		if err != nil {
			t.Fatal(err)
		}
		for m := 0; m < 40; m++ {
			body := fmt.Sprintf("Message %d of project %d. %s", m+1, i+1, strings.Repeat("Steady channel text. ", 8))
			if _, err := store.PostMain(project.ID, "", body, m%2 == 1); err != nil {
				t.Fatal(err)
			}
		}
		ids = append(ids, project.ID)
	}
	sort.Strings(ids)
	return ids
}

// runLoadCloud is the cloud computer: the terminalstream server on stdio,
// its board socket answered by the board handler, every request counted.
func runLoadCloud() {
	dir := os.Getenv(loadDirEnv)
	counter := &loadCounter{counts: map[string]int{}}
	counter.serveSnapshots(dir, "cloud")
	store := board.Store{Home: filepath.Join(dir, "cloud"), Role: "cloud"}
	handler := store.Handler()
	counted := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		counter.add(loadRoute(r.Method, r.URL.RequestURI()))
		handler.ServeHTTP(w, r)
	})
	ctx := context.Background()
	_ = terminalstream.ServeWithSockets(ctx, os.Stdin, os.Stdout, nil, nil, nil, nil, func(ctx context.Context, target string) (net.Conn, error) {
		if target != terminalstream.SocketBoard {
			return nil, fmt.Errorf("no %s here", target)
		}
		// As board.Store.Dial: one HTTP server on one in-memory connection.
		client, server := net.Pipe()
		listener := &oneConnListener{conn: server, done: make(chan struct{})}
		srv := &http.Server{Handler: counted, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: time.Minute, WriteTimeout: time.Minute, IdleTimeout: 30 * time.Second}
		srv.ConnState = func(_ net.Conn, state http.ConnState) {
			if state == http.StateClosed {
				listener.Close()
			}
		}
		stop := context.AfterFunc(ctx, func() { srv.Close(); server.Close(); client.Close(); listener.Close() })
		go func() { defer stop(); _ = srv.Serve(listener) }()
		return client, nil
	})
}

type oneConnListener struct {
	mu   sync.Mutex
	conn net.Conn
	done chan struct{}
	once sync.Once
}

func (l *oneConnListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	conn := l.conn
	l.conn = nil
	l.mu.Unlock()
	if conn != nil {
		return conn, nil
	}
	<-l.done
	return nil, io.EOF
}

func (l *oneConnListener) Close() error   { l.once.Do(func() { close(l.done) }); return nil }
func (l *oneConnListener) Addr() net.Addr { return &net.UnixAddr{Name: "board", Net: "unix"} }

// runLoadDaemon is the Mac daemon: the control socket with the board
// handlers, connected to the cloud child over a terminalstream transport.
func runLoadDaemon() {
	dir := os.Getenv(loadDirEnv)
	ctx := context.Background()
	counter := &loadCounter{counts: map[string]int{}}
	counter.serveSnapshots(dir, "daemon")
	cloud := exec.Command(os.Args[0], "-test.run=^TestDaemonBoardLoad$", "-test.v=false")
	cloud.Env = append(os.Environ(), loadRoleEnv+"=cloud")
	cloudIn, _ := cloud.StdinPipe()
	cloudOut, _ := cloud.StdoutPipe()
	cloud.Stderr = os.Stderr
	if err := cloud.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "cloud:", err)
		os.Exit(1)
	}
	defer cloud.Process.Kill()
	transport, err := startTestTransport(ctx, cloudIn, cloudOut)
	if err != nil {
		fmt.Fprintln(os.Stderr, "transport:", err)
		os.Exit(1)
	}
	home := filepath.Join(dir, "daemon")
	// Signed in and verified, so the board is scoped and replicates with
	// the cloud as a real daemon's does.
	manager := account.New(ctx, &tokenCredentials{token: "fen1087-load"}, "http://127.0.0.1:1")
	_ = manager.Restore(ctx)
	_, _, epoch, _ := manager.Session()
	s := &daemonServices{home: home, account: manager}
	s.epoch, s.user, s.config.RuntimeID = epoch, "owner", "load-machine"
	s.brokerReady = true
	s.mu.Lock()
	s.channel = &terminalChannel{ctx: ctx, transport: transport}
	s.channelSetLocked()
	s.mu.Unlock()
	c := &controlplane.Controller{Additional: map[string]control.Handler{}}
	installBoard(ctx, s, c)
	startBoard(ctx, s)
	handlers := map[string]control.Handler{}
	for _, method := range []string{"board.context", "board.wait", "board.call", "board.local.call"} {
		method, handler := method, c.Additional[method]
		handlers[method] = func(ctx context.Context, raw json.RawMessage) (any, error) {
			route := method
			var params struct{ Method, Path string }
			if json.Unmarshal(raw, &params) == nil && params.Path != "" {
				route += " " + loadRoute(params.Method, params.Path)
			}
			counter.add(route)
			return handler(ctx, raw)
		}
	}
	_ = os.WriteFile(filepath.Join(dir, "cloud.pid"), []byte(strconv.Itoa(cloud.Process.Pid)), 0o600)
	if err := control.Serve(ctx, filepath.Join(dir, "c.sock"), handlers, nil); err != nil {
		fmt.Fprintln(os.Stderr, "control:", err)
		os.Exit(1)
	}
}

// loadDesktop repeats the Desktop window's always-on board loops.
type loadDesktop struct {
	client   control.Client
	projects []string
	open     string
	mu       sync.Mutex
	calls    map[string]int
	notify   atomic.Int64 // newest message id the heads loop saw in the open project
	seenAt   atomic.Int64
}

func (d *loadDesktop) count(name string) {
	d.mu.Lock()
	if d.calls == nil {
		d.calls = map[string]int{}
	}
	d.calls[name]++
	d.mu.Unlock()
}

func (d *loadDesktop) reset() map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	calls := d.calls
	d.calls = map[string]int{}
	return calls
}

func (d *loadDesktop) get(ctx context.Context, path string, result any) error {
	d.count(loadRoute("GET", path))
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return d.client.Call(call, "board.local.call", map[string]any{"method": "GET", "path": path}, result)
}

func (d *loadDesktop) sleep(ctx context.Context, wait time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
		return true
	}
}

// waitSeen is how long after now the heads loop reports message id in the
// open project, or -1.
func (d *loadDesktop) waitSeen(id int, limit time.Duration) time.Duration {
	started := time.Now()
	for time.Since(started) < limit {
		if d.notify.Load() >= int64(id) {
			return time.Duration(d.seenAt.Load() - started.UnixNano())
		}
		time.Sleep(5 * time.Millisecond)
	}
	return -1
}

func (d *loadDesktop) saw(agent, next uint64) {
	if int64(next) > 0 && int64(next)-1 > d.notify.Load() {
		d.seenAt.Store(time.Now().UnixNano())
		d.notify.Store(int64(next) - 1)
	}
}

// followHeads is follow_main_heads.
func (d *loadDesktop) followHeads(ctx context.Context) {
	since := ""
	for ctx.Err() == nil {
		var all struct {
			Stamp string
			Heads map[string]struct{ Next, Agent uint64 }
		}
		err := d.get(ctx, "/v1/main/heads?since="+since+"&wait_ms=20000", &all)
		if err == nil && all.Stamp != "" {
			if head, ok := all.Heads[d.open]; ok {
				d.saw(head.Agent, head.Next)
			}
			since = all.Stamp
			continue
		}
		for _, project := range d.projects {
			var head struct{ Next, Agent uint64 }
			if d.get(ctx, "/v1/projects/"+project+"/main/head", &head) == nil && project == d.open {
				d.saw(head.Agent, head.Next)
			}
		}
		since = ""
		if !d.sleep(ctx, 10*time.Second) {
			return
		}
	}
}

// followChannel is the open channel's follow: a page, then held reads of
// what is newer than the last message kept.
func (d *loadDesktop) followChannel(ctx context.Context) {
	stamp := ""
	last := 0
	for ctx.Err() == nil {
		var channel struct {
			Messages []struct{ ID int }
			Working  bool
			Next     int
			Revision int
		}
		path := "/v1/projects/" + d.open + "/main/bare/last/50"
		if stamp != "" {
			path = fmt.Sprintf("/v1/projects/%s/main/bare/wait/%s/after/%d", d.open, stamp, last)
		}
		if err := d.get(ctx, path, &channel); err != nil {
			if !d.sleep(ctx, 2*time.Second) {
				return
			}
			continue
		}
		for _, m := range channel.Messages {
			last = max(last, m.ID)
		}
		working := 0
		if channel.Working {
			working = 1
		}
		stamp = fmt.Sprintf("%d-%d", max(channel.Next, 1), working)
		if channel.Revision > 0 {
			stamp += "-" + strconv.Itoa(channel.Revision)
		}
	}
}

// followBoard is follow_board's held board.wait on the local board.
func (d *loadDesktop) followBoard(ctx context.Context) {
	since := ""
	for ctx.Err() == nil {
		d.count("board.wait")
		var answer struct{ Stamp string }
		call, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := d.client.Call(call, "board.wait", map[string]any{"since": since, "wait_ms": 25000}, &answer)
		cancel()
		if err != nil || answer.Stamp == "" {
			if !d.sleep(ctx, 2*time.Second) {
				return
			}
			continue
		}
		since = answer.Stamp
	}
}
