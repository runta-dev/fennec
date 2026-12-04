// ux-probe is a simulated Fennec user (FEN-248). It replays what the iPhone
// app and the desktop window do, over the same network path and with the same
// commands, and records how long each step a person waits on really takes.
//
// Run it on a Mac that is signed in to Fennec (it reuses that Mac's cloud SSH
// identity and its daemon's control socket; it never reads the Runta token):
//
//	ux-probe -iterations 8 -project <probe project> -out report.json
//
// Personas:
//
//   - phone: what Fennec for iPhone does (mobile/fennecmobile.go, mobile/board.go):
//     the Runta API checks next to a fresh SSH connection through the gateway,
//     then `fennec-terminal board-watch` until the request list arrives; the
//     same after coming back from the background with the connection alive or
//     dead; one `board-call` per read; posting a request and a reply and
//     waiting until another phone's board-watch shows it.
//   - desktop: what the desktop window does (desktop/src/board.rs): reads of the
//     Mac's local board through the daemon (`board.local.call`), a reply sent
//     from the Mac until the cloud has it, and a cloud write until the Mac's
//     local board shows it.
//
// Writes go only to -project. Projects can't be paused any more (FEN-332:
// a request starts its agent when it is filed), so every request the send
// scenarios post starts a real agent: use a throwaway project and delete its
// requests afterwards. Without -project the probe only reads.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"fennec/internal/board"
	"fennec/internal/commandstream"
	"fennec/internal/control"
	"fennec/internal/runta"
	"fennec/internal/terminalstream"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

var (
	iterations   = flag.Int("iterations", 6, "samples per scenario")
	readProject  = flag.String("read-project", "", "project whose request list the phone opens (default: the largest)")
	writeProject = flag.String("project", "", "throwaway project for send scenarios (each post starts an agent); empty = read-only")
	personas     = flag.String("personas", "phone,desktop", "comma-separated personas")
	outPath      = flag.String("out", "", "write the JSON report here")
	label        = flag.String("label", "", "where this run's network is, e.g. \"MacBook, home Wi-Fi\"")
	watcher      = flag.String("terminal", "", "fennec-terminal on the cloud computer to run board-watch with (default: the installed one)")
	traces       = flag.Int("trace-handshake", 0, "print this many SSH handshake packet timelines and exit")
)

// resumeGrace mirrors mobile.resumeGrace: how long the app waits for a
// keepalive on a suspended connection before dialing a new one alongside.
const resumeGrace = 250 * time.Millisecond

const terminal = `"$HOME/.local/fennec/bin/fennec-terminal"`

type sample struct {
	Persona  string             `json:"persona"`
	Scenario string             `json:"scenario"`
	Total    float64            `json:"total_ms"`
	Steps    map[string]float64 `json:"steps_ms,omitempty"`
	Bytes    int                `json:"bytes,omitempty"`
	Error    string             `json:"error,omitempty"`
}

type summary struct {
	Persona  string             `json:"persona"`
	Scenario string             `json:"scenario"`
	N        int                `json:"n"`
	Errors   int                `json:"errors"`
	P50      float64            `json:"p50_ms"`
	P90      float64            `json:"p90_ms"`
	Max      float64            `json:"max_ms"`
	Steps    map[string]float64 `json:"steps_p50_ms,omitempty"`
	Bytes    int                `json:"bytes,omitempty"`
}

type report struct {
	Label     string    `json:"label"`
	Started   time.Time `json:"started"`
	Host      string    `json:"host"`
	SSHHost   string    `json:"ssh_host"`
	APIHost   string    `json:"api_host"`
	Project   string    `json:"project"`
	Summaries []summary `json:"summaries"`
	Samples   []sample  `json:"samples"`
}

type probe struct {
	home    string
	env     runta.Environment
	user    string
	signer  ssh.Signer
	hosts   ssh.HostKeyCallback
	address string
	project string
	thread  int

	mu      sync.Mutex
	samples []sample
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (p *probe) record(s sample) {
	p.mu.Lock()
	p.samples = append(p.samples, s)
	p.mu.Unlock()
	status := ""
	if s.Error != "" {
		status = "  ERROR " + s.Error
	}
	fmt.Fprintf(os.Stderr, "%-8s %-28s %8.0f ms%s\n", s.Persona, s.Scenario, s.Total, status)
}

func main() {
	flag.Parse()
	p, err := newProbe()
	if err != nil {
		fmt.Fprintln(os.Stderr, "ux-probe:", err)
		os.Exit(1)
	}
	if *traces > 0 {
		for i := 0; i < *traces; i++ {
			p.traceHandshake()
		}
		return
	}
	host, _ := os.Hostname()
	r := report{Label: *label, Started: time.Now().UTC(), Host: host, SSHHost: p.env.SSHHost, APIHost: p.env.API}
	if err := p.chooseProject(); err != nil {
		fmt.Fprintln(os.Stderr, "ux-probe:", err)
		os.Exit(1)
	}
	r.Project = p.project
	for _, persona := range strings.Split(*personas, ",") {
		switch strings.TrimSpace(persona) {
		case "phone":
			p.phone()
		case "desktop":
			p.desktop()
		case "reads":
			p.reads()
		}
	}
	r.Samples = p.samples
	r.Summaries = summarize(p.samples)
	printSummary(r)
	if *outPath != "" {
		data, _ := json.MarshalIndent(r, "", "  ")
		if err := os.WriteFile(*outPath, data, 0600); err != nil {
			fmt.Fprintln(os.Stderr, "ux-probe:", err)
			os.Exit(1)
		}
	}
}

func newProbe() (*probe, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(home, ".config/fennec")
	raw, err := os.ReadFile(filepath.Join(root, "preparation.json"))
	if err != nil {
		return nil, fmt.Errorf("not a signed-in Fennec Mac: %w", err)
	}
	var state struct {
		ID string `json:"runtime_id"`
	}
	if json.Unmarshal(raw, &state) != nil || state.ID == "" {
		return nil, errors.New("no paired cloud computer")
	}
	key, err := os.ReadFile(filepath.Join(root, "cloud/runtime_key"))
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, errors.New("unreadable cloud SSH identity")
	}
	hosts, err := knownhosts.New(filepath.Join(root, "cloud/known_hosts"))
	if err != nil {
		return nil, err
	}
	env := runta.ActiveEnvironment(home)
	return &probe{home: home, env: env, user: state.ID, signer: signer, hosts: hosts, address: net.JoinHostPort(env.SSHHost, "22")}, nil
}

// dial opens a new SSH connection to the cloud computer the way the phone
// does, timing DNS, TCP and the SSH handshake with authentication.
func (p *probe) dial(ctx context.Context, steps map[string]float64) (*ssh.Client, error) {
	started := time.Now()
	host, port, _ := net.SplitHostPort(p.address)
	addrs, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		return nil, err
	}
	steps["dns"] = ms(time.Since(started))
	mark := time.Now()
	raw, err := (&net.Dialer{Timeout: 20 * time.Second, KeepAlive: 15 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(addrs[0], port))
	if err != nil {
		return nil, err
	}
	if tcp, ok := raw.(*net.TCPConn); ok {
		tcp.SetNoDelay(true)
	}
	steps["tcp"] = ms(time.Since(mark))
	mark = time.Now()
	raw.SetDeadline(time.Now().Add(20 * time.Second))
	conn, channels, requests, err := ssh.NewClientConn(raw, p.address, &ssh.ClientConfig{User: p.user, Auth: []ssh.AuthMethod{ssh.PublicKeys(p.signer)}, HostKeyCallback: p.hosts})
	if err != nil {
		raw.Close()
		return nil, err
	}
	raw.SetDeadline(time.Time{})
	steps["ssh_handshake"] = ms(time.Since(mark))
	return ssh.NewClient(conn, channels, requests), nil
}

// apiCheck is one fresh HTTPS request to the Runta API, as the phone's
// account checks make on a cold start (CurrentUser and the runtime list, in
// parallel, before any command may run). Unauthenticated: only the network
// cost is of interest, and the probe holds no Runta token.
func (p *probe) apiCheck(ctx context.Context, steps map[string]float64, prefix string) error {
	var dnsStart, connStart, tlsStart time.Time
	started := time.Now()
	trace := &httptrace.ClientTrace{
		DNSStart:          func(httptrace.DNSStartInfo) { dnsStart = time.Now() },
		DNSDone:           func(httptrace.DNSDoneInfo) { steps[prefix+"dns"] = ms(time.Since(dnsStart)) },
		ConnectStart:      func(string, string) { connStart = time.Now() },
		ConnectDone:       func(string, string, error) { steps[prefix+"tcp"] = ms(time.Since(connStart)) },
		TLSHandshakeStart: func() { tlsStart = time.Now() },
		TLSHandshakeDone:  func(tls.ConnectionState, error) { steps[prefix+"tls"] = ms(time.Since(tlsStart)) },
	}
	transport := &http.Transport{ForceAttemptHTTP2: true, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	request, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), "GET", strings.TrimRight(p.env.API, "/")+"/v1/me", nil)
	response, err := (&http.Client{Transport: transport, Timeout: 20 * time.Second}).Do(request)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, response.Body)
	response.Body.Close()
	steps[prefix+"total"] = ms(time.Since(started))
	return nil
}

// exec runs one command on its own SSH channel, as commandstream does before
// the resident server is ready, and returns its output.
func exec(client *ssh.Client, command string, stdin []byte) ([]byte, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	if stdin != nil {
		session.Stdin = bytes.NewReader(stdin)
	}
	var stderr bytes.Buffer
	session.Stderr = &stderr
	out, err := session.Output(command)
	if err != nil && stderr.Len() > 0 {
		return out, errors.New(strings.TrimSpace(stderr.String()))
	}
	return out, err
}

func boardCall(client *ssh.Client, method, path string, body any) ([]byte, error) {
	var stdin []byte
	if body != nil {
		stdin, _ = json.Marshal(body)
	}
	return exec(client, "exec "+terminal+" board-call "+method+" '"+path+"'", stdin)
}

// watch is an open board-watch stream (mobile.BoardWatch).
type watch struct {
	session *ssh.Session
	stdin   io.WriteCloser
	events  chan watchEvent
}

type watchEvent struct {
	at    time.Time
	kind  string
	reset bool
	size  int
	raw   []byte
}

func startWatch(client *ssh.Client, project string, thread int) (*watch, error) {
	return startWatchHave(client, project, thread, nil)
}

// startWatchHave subscribes with the rows a phone kept from an earlier
// stream (FEN-248), so the first list is a delta against them.
func startWatchHave(client *ssh.Client, project string, thread int, have map[string]string) (*watch, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	stdin, _ := session.StdinPipe()
	stdout, _ := session.StdoutPipe()
	program := terminal
	if *watcher != "" {
		program = *watcher
	}
	if err := session.Start("exec " + program + " board-watch"); err != nil {
		session.Close()
		return nil, err
	}
	w := &watch{session: session, stdin: stdin, events: make(chan watchEvent, 64)}
	go func() {
		defer close(w.events)
		reader := bufio.NewReaderSize(stdout, 64<<10)
		for {
			line, err := reader.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				var head struct {
					Type  string `json:"type"`
					Reset bool   `json:"reset"`
				}
				json.Unmarshal(line, &head)
				w.events <- watchEvent{at: time.Now(), kind: head.Type, reset: head.Reset, size: len(line), raw: line}
			}
			if err != nil {
				return
			}
		}
	}()
	sub := map[string]any{"project": project, "thread": thread}
	if have != nil {
		sub["have"] = have
	}
	line, _ := json.Marshal(sub)
	if _, err := w.stdin.Write(append(line, '\n')); err != nil {
		w.close()
		return nil, err
	}
	return w, nil
}

func (w *watch) close() { w.stdin.Close(); w.session.Close() }

// haveFrom is what a phone keeps from a whole-list event: each row's digest.
func haveFrom(e watchEvent) map[string]string {
	var event struct {
		Requests []json.RawMessage `json:"requests"`
	}
	if json.Unmarshal(e.raw, &event) != nil || len(event.Requests) == 0 {
		return nil
	}
	have := map[string]string{}
	for _, raw := range event.Requests {
		var head struct {
			Number int `json:"number"`
		}
		json.Unmarshal(raw, &head)
		have[strconv.Itoa(head.Number)] = board.WatchRowDigest(raw)
	}
	return have
}

// until waits for the first event that matches.
func (w *watch) until(ctx context.Context, match func(watchEvent) bool) (watchEvent, error) {
	for {
		select {
		case e, ok := <-w.events:
			if !ok {
				return watchEvent{}, errors.New("board-watch ended")
			}
			if match(e) {
				return e, nil
			}
		case <-ctx.Done():
			return watchEvent{}, ctx.Err()
		}
	}
}

// chooseProject picks the project the phone opens: -read-project, else the one with
// the most requests (the user's real home list, the slow case).
func (p *probe) chooseProject() error {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	client, err := p.dial(ctx, map[string]float64{})
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer client.Close()
	if *readProject != "" {
		p.project = *readProject
	} else {
		out, err := boardCall(client, "GET", "/v1/projects", nil)
		if err != nil {
			return err
		}
		var projects []struct {
			ID     string         `json:"id"`
			Counts map[string]int `json:"counts"`
		}
		json.Unmarshal(out, &projects)
		best := -1
		for _, project := range projects {
			n := 0
			for _, c := range project.Counts {
				n += c
			}
			if n > best {
				best, p.project = n, project.ID
			}
		}
	}
	out, err := boardCall(client, "GET", "/v1/projects/"+p.project+"/requests", nil)
	if err != nil {
		return err
	}
	var requests []struct {
		Number int `json:"number"`
	}
	json.Unmarshal(out, &requests)
	if len(requests) > 0 {
		p.thread = requests[0].Number
	}
	return nil
}

func (p *probe) phone() {
	for i := 0; i < *iterations; i++ {
		p.phoneColdOpen()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client, err := p.dial(ctx, map[string]float64{})
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "connect", Error: err.Error()})
		return
	}
	defer client.Close()
	var have map[string]string
	for i := 0; i < *iterations; i++ {
		if e := p.phoneResumeLive(ctx, client, nil, "resume_live_link_list"); have == nil {
			have = haveFrom(e)
		}
	}
	if have != nil && *watcher != "" {
		for i := 0; i < *iterations; i++ {
			p.phoneResumeLive(ctx, client, have, "resume_live_link_list_have")
		}
		for i := 0; i < *iterations; i++ {
			p.phoneColdOpenHave(have)
		}
	}
	for i := 0; i < *iterations; i++ {
		p.phoneReads(client)
	}
	p.phoneResidentReads(ctx, client)
	if *writeProject != "" {
		p.phoneSends(ctx, client)
	}
}

// phoneColdOpen: the app opens (launch, or back after the 25 s background
// grace with a dead connection). The cached list is on screen; the fresh one
// needs the API checks and a new SSH connection side by side (ConnectResolved
// with the remembered runtime), then a board-watch whose first requests event
// is the full list.
func (p *probe) phoneColdOpen() {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	steps := map[string]float64{}
	var apiSteps [2]map[string]float64
	started := time.Now()
	var wg sync.WaitGroup
	var apiErr [2]error
	for i := range apiSteps {
		apiSteps[i] = map[string]float64{}
		wg.Add(1)
		go func(i int) { defer wg.Done(); apiErr[i] = p.apiCheck(ctx, apiSteps[i], "") }(i)
	}
	sshSteps := map[string]float64{}
	client, err := p.dial(ctx, sshSteps)
	sshReady := time.Since(started)
	wg.Wait()
	apiReady := time.Since(started)
	if err == nil {
		err = errors.Join(apiErr[0], apiErr[1])
	}
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "cold_open_list", Total: ms(time.Since(started)), Error: err.Error()})
		return
	}
	defer client.Close()
	for k, v := range sshSteps {
		steps["ssh."+k] = v
	}
	steps["api_checks"] = max(apiSteps[0]["total"], apiSteps[1]["total"])
	steps["api.tls"] = max(apiSteps[0]["tls"], apiSteps[1]["tls"])
	_ = apiReady
	steps["ssh_ready"] = ms(sshReady)
	gate := time.Since(started) // commands wait for both
	steps["connected"] = ms(gate)
	w, err := startWatch(client, p.project, 0)
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "cold_open_list", Total: ms(time.Since(started)), Steps: steps, Error: err.Error()})
		return
	}
	defer w.close()
	size := 0
	if e, err := w.until(ctx, func(e watchEvent) bool { return e.kind == "projects" }); err == nil {
		steps["watch_projects"] = ms(e.at.Sub(started))
	}
	e, err := w.until(ctx, func(e watchEvent) bool { return e.kind == "requests" && e.reset })
	if err == nil {
		steps["watch_requests"] = ms(e.at.Sub(started))
		size = e.size
	}
	s := sample{Persona: "phone", Scenario: "cold_open_list", Total: ms(time.Since(started)), Steps: steps, Bytes: size}
	if err != nil {
		s.Error = err.Error()
	}
	p.record(s)
	// The same open after a suspension where the old connection is dead: the
	// app first waits resumeGrace for a keepalive that never comes.
	p.record(sample{Persona: "phone", Scenario: "resume_dead_link_list", Total: s.Total + ms(resumeGrace), Steps: map[string]float64{"grace": ms(resumeGrace), "cold_open": s.Total}, Bytes: size, Error: s.Error})
}

// phoneResumeLive: back from more than 25 s in the background. The board
// stream was closed (BackgroundGrace), the connection survived: a keepalive
// check, then a new board-watch and the full list again.
func (p *probe) phoneResumeLive(ctx context.Context, client *ssh.Client, have map[string]string, scenario string) watchEvent {
	steps := map[string]float64{}
	started := time.Now()
	if _, _, err := client.SendRequest("keepalive@openssh.com", true, nil); err != nil {
		p.record(sample{Persona: "phone", Scenario: scenario, Error: err.Error()})
		return watchEvent{}
	}
	steps["keepalive"] = ms(time.Since(started))
	w, err := startWatchHave(client, p.project, 0, have)
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: scenario, Error: err.Error()})
		return watchEvent{}
	}
	defer w.close()
	if e, err := w.until(ctx, func(e watchEvent) bool { return e.kind == "projects" }); err == nil {
		steps["watch_projects"] = ms(e.at.Sub(started))
	}
	e, err := w.until(ctx, func(e watchEvent) bool { return e.kind == "requests" })
	s := sample{Persona: "phone", Scenario: scenario, Total: ms(time.Since(started)), Steps: steps, Bytes: e.size}
	if err != nil {
		s.Error = err.Error()
	}
	p.record(s)
	return e
}

// phoneColdOpenHave is phoneColdOpen with the rows kept from an earlier
// stream: the new connection, then only what changed.
func (p *probe) phoneColdOpenHave(have map[string]string) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	started := time.Now()
	steps := map[string]float64{}
	client, err := p.dial(ctx, steps)
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "resume_dead_link_list_have", Error: err.Error()})
		return
	}
	defer client.Close()
	steps["connected"] = ms(time.Since(started))
	w, err := startWatchHave(client, p.project, 0, have)
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "resume_dead_link_list_have", Error: err.Error()})
		return
	}
	defer w.close()
	e, err := w.until(ctx, func(e watchEvent) bool { return e.kind == "requests" })
	total := time.Since(started) + resumeGrace
	s := sample{Persona: "phone", Scenario: "resume_dead_link_list_have", Total: ms(total), Steps: steps, Bytes: e.size}
	if err != nil {
		s.Error = err.Error()
	}
	p.record(s)
}

// phoneReads: one board-call per read on an open connection, as the polling
// fallback, pull-to-refresh, thread open (loadThread) and search do; and the
// Sessions tab's list.
func (p *probe) phoneReads(client *ssh.Client) {
	reads := []struct{ scenario, command string }{
		{"read_projects", "exec " + terminal + " board-call GET '/v1/projects'"},
		{"read_request_list", "exec " + terminal + " board-call GET '/v1/projects/" + p.project + "/requests'"},
		{"open_thread", fmt.Sprintf("exec %s board-call GET '/v1/projects/%s/requests/%d'", terminal, p.project, p.thread)},
		{"sessions_list", "exec " + terminal + " list"},
	}
	for _, read := range reads {
		started := time.Now()
		out, err := exec(client, read.command, nil)
		s := sample{Persona: "phone", Scenario: read.scenario, Total: ms(time.Since(started)), Bytes: len(out)}
		if err != nil {
			s.Error = err.Error()
		}
		p.record(s)
	}
	started := time.Now()
	_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
	s := sample{Persona: "phone", Scenario: "network_rtt", Total: ms(time.Since(started))}
	if err != nil {
		s.Error = err.Error()
	}
	p.record(s)
}

// phoneResidentReads: the same reads the way the app sends them once its
// resident server is up (mobile warmResident): commandstream over the
// `fennec-terminal serve` transport instead of one SSH channel per read.
func (p *probe) phoneResidentReads(ctx context.Context, client *ssh.Client) {
	started := time.Now()
	program := terminal
	if *watcher != "" {
		program = *watcher
	}
	transport, err := terminalstream.StartSSHContext(ctx, client, "exec "+program+" serve")
	if err == nil {
		err = transport.Ready(ctx)
	}
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "resident_start", Error: err.Error()})
		return
	}
	defer transport.Close()
	p.record(sample{Persona: "phone", Scenario: "resident_start", Total: ms(time.Since(started))})
	reads := []struct{ scenario, command string }{
		{"resident_read_projects", "exec " + terminal + " board-call GET '/v1/projects'"},
		{"resident_read_request_list", "exec " + terminal + " board-call GET '/v1/projects/" + p.project + "/requests'"},
		{"resident_open_thread", fmt.Sprintf("exec %s board-call GET '/v1/projects/%s/requests/%d'", terminal, p.project, p.thread)},
		{"resident_sessions_list", "exec " + terminal + " list"},
	}
	for i := 0; i < *iterations; i++ {
		for _, read := range reads {
			started := time.Now()
			var out []byte
			session, err := commandstream.NewSession(ctx, client)
			if err == nil {
				out, err = session.Output(read.command)
				session.Close()
			}
			s := sample{Persona: "phone", Scenario: read.scenario, Total: ms(time.Since(started)), Bytes: len(out)}
			if err != nil {
				s.Error = err.Error()
			}
			p.record(s)
		}
	}
}

// reads: only the read scenarios, plain channel and resident, on one
// connection (quick before/after checks).
func (p *probe) reads() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client, err := p.dial(ctx, map[string]float64{})
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "connect", Error: err.Error()})
		return
	}
	defer client.Close()
	for i := 0; i < *iterations; i++ {
		p.phoneReads(client)
	}
	p.phoneResidentReads(ctx, client)
}

// phoneSends: posting a new request and a reply from one phone, until the
// board answers (the stand-in gets its number) and until a second phone's
// board-watch shows it.
func (p *probe) phoneSends(ctx context.Context, client *ssh.Client) {
	other, err := p.dial(ctx, map[string]float64{})
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "send_request", Error: err.Error()})
		return
	}
	defer other.Close()
	w, err := startWatch(other, *writeProject, 0)
	if err != nil {
		p.record(sample{Persona: "phone", Scenario: "send_request", Error: err.Error()})
		return
	}
	defer w.close()
	if _, err := w.until(ctx, func(e watchEvent) bool { return e.kind == "requests" && e.reset }); err != nil {
		p.record(sample{Persona: "phone", Scenario: "send_request", Error: err.Error()})
		return
	}
	for i := 0; i < *iterations; i++ {
		started := time.Now()
		out, err := boardCall(client, "POST", "/v1/projects/"+*writeProject+"/requests", map[string]any{"author": "ux-probe", "title": fmt.Sprintf("probe %d", i), "body": "UX probe request; safe to delete (FEN-248)."})
		acked := time.Since(started)
		var created struct {
			Number int `json:"number"`
		}
		if err == nil {
			err = json.Unmarshal(out, &created)
		}
		if err != nil {
			p.record(sample{Persona: "phone", Scenario: "send_request", Error: err.Error()})
			continue
		}
		needle := []byte(fmt.Sprintf(`"number":%d,`, created.Number))
		e, err := w.until(ctx, func(e watchEvent) bool { return e.kind == "requests" && bytes.Contains(e.raw, needle) })
		s := sample{Persona: "phone", Scenario: "send_request", Total: ms(e.at.Sub(started)), Steps: map[string]float64{"board_ack": ms(acked), "other_phone_sees": ms(e.at.Sub(started))}}
		if err != nil {
			s.Error, s.Total = err.Error(), ms(time.Since(started))
		}
		p.record(s)

		started = time.Now()
		text := fmt.Sprintf("probe reply %d %d", i, time.Now().UnixNano())
		_, err = boardCall(client, "POST", fmt.Sprintf("/v1/projects/%s/requests/%d/messages", *writeProject, created.Number), map[string]any{"author": "ux-probe", "body": text})
		acked = time.Since(started)
		if err != nil {
			p.record(sample{Persona: "phone", Scenario: "send_reply", Error: err.Error()})
			continue
		}
		e, err = w.until(ctx, func(e watchEvent) bool { return e.kind == "requests" && bytes.Contains(e.raw, needle) })
		s = sample{Persona: "phone", Scenario: "send_reply", Total: ms(e.at.Sub(started)), Steps: map[string]float64{"board_ack": ms(acked), "other_phone_sees": ms(e.at.Sub(started))}}
		if err != nil {
			s.Error, s.Total = err.Error(), ms(time.Since(started))
		}
		p.record(s)

	}
}

// desktop: the desktop window, through the Mac daemon's control socket.
func (p *probe) desktop() {
	socket := filepath.Join(p.home, ".config/fennec/ipc/control.sock")
	raw, err := os.ReadFile(filepath.Join(p.home, ".config/fennec/board-scope.json"))
	var scope struct {
		Namespace string `json:"namespace"`
	}
	if err == nil {
		err = json.Unmarshal(raw, &scope)
	}
	if err != nil || scope.Namespace == "" {
		p.record(sample{Persona: "desktop", Scenario: "setup", Error: "no board scope"})
		return
	}
	call := func(method, path string, body any) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var result json.RawMessage
		err := control.Client{Socket: socket}.Call(ctx, "board.local.call", map[string]any{"scope": scope.Namespace, "method": method, "path": path, "body": body}, &result)
		return result, err
	}
	for i := 0; i < *iterations; i++ {
		started := time.Now()
		steps := map[string]float64{}
		var size int
		var err error
		for _, read := range []struct{ step, path string }{
			{"projects", "/v1/projects"},
			{"requests", "/v1/projects/" + p.project + "/requests"},
			{"thread", fmt.Sprintf("/v1/projects/%s/requests/%d", p.project, p.thread)},
		} {
			mark := time.Now()
			var out []byte
			out, err = call("GET", read.path, nil)
			steps[read.step] = ms(time.Since(mark))
			size += len(out)
			if err != nil {
				break
			}
		}
		s := sample{Persona: "desktop", Scenario: "window_refresh", Total: ms(time.Since(started)), Steps: steps, Bytes: size}
		if err != nil {
			s.Error = err.Error()
		}
		p.record(s)
	}
	if *writeProject == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	client, err := p.dial(ctx, map[string]float64{})
	if err != nil {
		p.record(sample{Persona: "desktop", Scenario: "setup", Error: err.Error()})
		return
	}
	defer client.Close()
	out, err := boardCall(client, "POST", "/v1/projects/"+*writeProject+"/requests", map[string]any{"author": "ux-probe", "title": "desktop probe", "body": "UX probe request; safe to delete (FEN-248)."})
	var created struct {
		Number int `json:"number"`
	}
	if err == nil {
		err = json.Unmarshal(out, &created)
	}
	if err != nil {
		p.record(sample{Persona: "desktop", Scenario: "setup", Error: err.Error()})
		return
	}
	thread := fmt.Sprintf("/v1/projects/%s/requests/%d", *writeProject, created.Number)
	// The cloud side is watched the way a phone follows a thread: board-watch
	// pushes the thread as soon as the cloud board has the Mac's reply.
	cloud, err := startWatch(client, *writeProject, created.Number)
	if err != nil {
		p.record(sample{Persona: "desktop", Scenario: "setup", Error: err.Error()})
		return
	}
	defer cloud.close()
	if _, err := cloud.until(ctx, func(e watchEvent) bool { return e.kind == "thread" }); err != nil {
		p.record(sample{Persona: "desktop", Scenario: "setup", Error: err.Error()})
		return
	}
	poll := func(read func() ([]byte, error), needle string) (time.Time, error) {
		for {
			if out, err := read(); err == nil && bytes.Contains(out, []byte(needle)) {
				return time.Now(), nil
			}
			select {
			case <-ctx.Done():
				return time.Time{}, ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	for i := 0; i < *iterations; i++ {
		// An agent (or the phone) writes on the cloud; how long until the
		// Mac's local board, which the window reads, has it.
		text := fmt.Sprintf("cloud write %d %d", i, time.Now().UnixNano())
		started := time.Now()
		_, err := boardCall(client, "POST", thread+"/messages", map[string]any{"author": "ux-probe", "body": text})
		acked := time.Since(started)
		at, err2 := poll(func() ([]byte, error) { return call("GET", thread, nil) }, text)
		s := sample{Persona: "desktop", Scenario: "cloud_write_to_mac", Total: ms(at.Sub(started)), Steps: map[string]float64{"cloud_ack": ms(acked), "after_cloud_ack": ms(at.Sub(started) - acked)}}
		if err = errors.Join(err, err2); err != nil {
			s.Error, s.Total = err.Error(), ms(time.Since(started))
		}
		p.record(s)

		// A reply typed on the Mac; how long until the cloud board (where the
		// agent and the phone read) has it.
		text = fmt.Sprintf("mac write %d %d", i, time.Now().UnixNano())
		started = time.Now()
		_, err = call("POST", thread+"/messages", map[string]any{"author": "ux-probe", "body": text})
		acked = time.Since(started)
		var e watchEvent
		e, err2 = cloud.until(ctx, func(e watchEvent) bool { return e.kind == "thread" && bytes.Contains(e.raw, []byte(text)) })
		at = e.at
		s = sample{Persona: "desktop", Scenario: "mac_write_to_cloud", Total: ms(at.Sub(started)), Steps: map[string]float64{"local_ack": ms(acked)}}
		if err = errors.Join(err, err2); err != nil {
			s.Error, s.Total = err.Error(), ms(time.Since(started))
		}
		p.record(s)
	}
}

func percentile(values []float64, q float64) float64 {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	i := int(q*float64(len(sorted)-1) + 0.5)
	return sorted[i]
}

func summarize(samples []sample) []summary {
	type key struct{ persona, scenario string }
	var order []key
	groups := map[key][]sample{}
	for _, s := range samples {
		k := key{s.Persona, s.Scenario}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], s)
	}
	var out []summary
	for _, k := range order {
		var totals []float64
		steps := map[string][]float64{}
		sum := summary{Persona: k.persona, Scenario: k.scenario}
		for _, s := range groups[k] {
			sum.N++
			if s.Error != "" {
				sum.Errors++
				continue
			}
			totals = append(totals, s.Total)
			for name, v := range s.Steps {
				steps[name] = append(steps[name], v)
			}
			if s.Bytes > sum.Bytes {
				sum.Bytes = s.Bytes
			}
		}
		sum.P50, sum.P90, sum.Max = percentile(totals, 0.5), percentile(totals, 0.9), percentile(totals, 1)
		if len(steps) > 0 {
			sum.Steps = map[string]float64{}
			for name, values := range steps {
				sum.Steps[name] = percentile(values, 0.5)
			}
		}
		out = append(out, sum)
	}
	return out
}

func printSummary(r report) {
	fmt.Printf("\nux-probe %s  host=%s  project=%s  %s\n", r.Started.Format(time.RFC3339), r.Host, r.Project, r.Label)
	fmt.Printf("%-8s %-24s %4s %4s %8s %8s %8s %9s\n", "persona", "scenario", "n", "err", "p50", "p90", "max", "bytes")
	for _, s := range r.Summaries {
		fmt.Printf("%-8s %-24s %4d %4d %8.0f %8.0f %8.0f %9d\n", s.Persona, s.Scenario, s.N, s.Errors, s.P50, s.P90, s.Max, s.Bytes)
		if len(s.Steps) > 0 {
			names := make([]string, 0, len(s.Steps))
			for name := range s.Steps {
				names = append(names, name)
			}
			sort.Strings(names)
			var parts []string
			for _, name := range names {
				parts = append(parts, fmt.Sprintf("%s=%.0f", name, s.Steps[name]))
			}
			fmt.Printf("%40s %s\n", "", strings.Join(parts, " "))
		}
	}
}

// tracedConn logs every read and write of the SSH handshake with its time,
// so gateway think time shows apart from network round trips.
type tracedConn struct {
	net.Conn
	started time.Time
	mu      sync.Mutex
	events  []string
}

func (c *tracedConn) note(dir string, n int) {
	c.mu.Lock()
	c.events = append(c.events, fmt.Sprintf("%8.1f ms  %s %6d B", ms(time.Since(c.started)), dir, n))
	c.mu.Unlock()
}

func (c *tracedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if n > 0 {
		c.note("<- server", n)
	}
	return n, err
}

func (c *tracedConn) Write(b []byte) (int, error) {
	c.note("-> client", len(b))
	return c.Conn.Write(b)
}

// traceHandshake prints the packet timeline of one SSH connection through
// the gateway, up to the first command's output.
func (p *probe) traceHandshake() {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	raw, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", p.address)
	if err != nil {
		fmt.Fprintln(os.Stderr, "trace:", err)
		return
	}
	conn := &tracedConn{Conn: raw, started: time.Now()}
	conn.note("connected", 0)
	authStart := time.Time{}
	config := &ssh.ClientConfig{User: p.user, HostKeyCallback: func(h string, a net.Addr, k ssh.PublicKey) error {
		conn.note("host key checked", 0)
		authStart = time.Now()
		return p.hosts(h, a, k)
	}, Auth: []ssh.AuthMethod{ssh.PublicKeysCallback(func() ([]ssh.Signer, error) {
		conn.note("auth: offering key", 0)
		return []ssh.Signer{p.signer}, nil
	})}}
	c, channels, requests, err := ssh.NewClientConn(conn, p.address, config)
	if err != nil {
		fmt.Fprintln(os.Stderr, "trace:", err)
		return
	}
	conn.note("authenticated", 0)
	_ = authStart
	client := ssh.NewClient(c, channels, requests)
	defer client.Close()
	out, err := exec(client, "exec "+terminal+" board-call GET '/v1/projects'", nil)
	conn.note(fmt.Sprintf("first command done (%d B, err=%v)", len(out), err), 0)
	fmt.Println("\nSSH handshake timeline (" + p.address + ")")
	for _, e := range conn.events {
		fmt.Println(e)
	}
}
