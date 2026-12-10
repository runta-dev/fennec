// computer-latency measures the cloud browser in a channel message end to
// end: a key press or click on the Mac until the changed pixels are decoded
// on the Mac, over the real path the Desktop uses (its own authenticated SSH
// connection to the cloud computer, the resident stream server with the
// shared traffic broker, the computer service and a TigerVNC + Chrome
// session). The browser is a separate instance with its own profile and a
// synthetic page; the person's shared browser is never touched.
//
// Each sample is split into stages by joining clocks and byte offsets:
// the client's send time, the service's FENNEC_COMPUTER_TRACE marks (bytes
// from the viewer written to VNC; bytes read from VNC; bytes handed on to the
// stream), the page's own event/paint times, and the client's arrival and
// decode times. Cloud times are moved onto the Mac clock with the offset of
// the fastest of several clock exchanges over the same SSH connection.
//
//	client (Mac):  computer-latency -remote /path/on/cloud/computer-latency -samples type:40,click:20 -out r.json
//	server (cloud): started by the client over SSH
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fennec/internal/board"
	"fennec/internal/computer"
	"fennec/internal/runta"
	"fennec/internal/terminalstream"
	"fennec/internal/traffic"
	"fennec/internal/trafficbroker"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

var (
	role           = flag.String("role", "client", "client, server or clock")
	remote         = flag.String("remote", "", "absolute path of this program on the cloud computer")
	home           = flag.String("home", "/root/.cache/computer-latency", "cloud: private home for the measured computer service")
	profile        = flag.String("profile", "/var/lib/fennec-browser/.fennec-computer/latency-profile", "cloud: browser profile of the measured browser (never the shared one)")
	keepProfile    = flag.Bool("keep-profile", false, "cloud: keep the temporary browser profile directory after the run")
	samplesFlag    = flag.String("samples", "type:30,click:15", "workloads and counts, in order")
	uploads        = flag.Int("upload", 0, "cloud: concurrent bulk uploads to run during the measurement, like agents sending prompts")
	bulkStreams    = flag.Int("bulk-streams", 0, "concurrent file streams sharing the viewer's resident connection and broker")
	capacityWarmup = flag.Duration("capacity-warmup", 0, "cloud: three uploads for this duration before idle sampling, to exercise sustained capacity detection")
	animate        = flag.Bool("animate", false, "keep a corner of the page animating")
	quality        = flag.Int("quality", 0, "JPEG quality level the viewer asks for (client.js)")
	fineQuality    = flag.Int("fine-quality", 0, "diagnostic: TurboVNC fine JPEG quality (1-100), zero keeps ordinary quality levels")
	framePNG       = flag.String("frame-png", "", "diagnostic: save the first changed page after decoding; do not use for latency acceptance")
	compression    = flag.Int("compression", 1, "compression level the viewer asks for (client.js)")
	gap            = flag.Duration("gap", 700*time.Millisecond, "idle time before each sample")
	limit          = flag.Duration("sample-timeout", 20*time.Second, "give up on one sample after this long")
	deadline       = flag.Duration("timeout", 20*time.Minute, "bound for the whole run")
	output         = flag.String("out", "", "client: report path (JSON)")
	label          = flag.String("label", "", "client: label stored in the report")
	continuous     = flag.Bool("continuous", true, "viewer enables continuous updates when offered (noVNC does)")
	ownBroker      = flag.Bool("own-broker", false, "cloud: pace this run with its own traffic broker built from this source (capacity probe included)")
	warmup         = flag.Duration("warmup", 2*time.Second, "client: wait this long after the page appears before sampling")
	budget         = flag.Int("budget", 0, "cloud: pace this run with its own traffic broker at this capacity (bytes/s) instead of the shared one")
	source         = flag.String("source", "", "commit being measured (perf-guard reports)")
	prefix         = flag.String("metric-prefix", "", "perf-guard metric name prefix (default mac.computer_ for client, computer.local_ for local)")
	serviceEnv     = flag.String("service-env", "", "cloud: extra KEY=VALUE pairs (comma separated) for the measured computer service")
	simulatedRTT   = flag.Duration("simulated-rtt", 0, "local diagnostic only: emulate propagation delay around the resident transport")
)

func main() {
	// The computer service and traffic broker are started by re-executing
	// this program, as fennec-terminal does.
	if len(os.Args) == 3 && os.Args[1] == "computer" && os.Args[2] == "serve" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		serviceHome, _ := os.UserHomeDir()
		os.WriteFile(filepath.Join(serviceHome, "serve.pid"), []byte(strconv.Itoa(os.Getpid())), 0600)
		if err := runComputerService(ctx, serviceHome); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "traffic-broker" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
		defer stop()
		userHome, err := os.UserHomeDir()
		if err == nil {
			if budget, _ := strconv.Atoi(os.Getenv("COMPUTER_LATENCY_BUDGET")); budget > 0 {
				err = fixedBroker(ctx, userHome, budget)
			} else {
				err = trafficbroker.Run(ctx, userHome)
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	flag.Parse()
	sigCtx, stopSig := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stopSig()
	ctx, cancel := context.WithTimeout(sigCtx, *deadline)
	defer cancel()
	var err error
	switch *role {
	case "server":
		err = serve(ctx)
	case "clock":
		err = clock()
	case "client", "local":
		err = client(ctx)
	default:
		err = errors.New("unknown role")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func clock() error {
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		if _, err := fmt.Fprintf(os.Stdout, "%d\n", time.Now().UnixNano()); err != nil {
			return err
		}
	}
	return scanner.Err()
}

type serverInfo struct {
	Record string `json:"record"`
	Site   string `json:"site"`
	Error  string `json:"error,omitempty"`
}

// serve runs on the cloud computer: the resident stream server on stdin and
// stdout (through the shared traffic broker), a separate computer service in
// *home with its own browser profile, the synthetic page, and optional
// concurrent uploads.
func isDisposableProfile(path string) bool {
	clean := filepath.Clean(path)
	return strings.HasPrefix(clean, "/var/lib/fennec-browser/.fennec-computer/") &&
		clean != "/var/lib/fennec-browser/.fennec-computer" &&
		clean != "/var/lib/fennec-browser/.fennec-computer/profile" &&
		!strings.HasSuffix(clean, "/profile")
}

func removeTempProfile(path string) {
	if *keepProfile || !isDisposableProfile(path) {
		return
	}
	_ = os.RemoveAll(filepath.Clean(path))
}

func serve(ctx context.Context) error {
	if !isDisposableProfile(*profile) {
		return errors.New("refusing to measure in the shared browser profile")
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if err := os.RemoveAll(*home); err != nil {
		return err
	}
	if err := os.MkdirAll(*home, 0700); err != nil {
		return err
	}
	os.Setenv("FENNEC_COMPUTER_PROFILE", *profile)
	os.Setenv("FENNEC_COMPUTER_TRACE", filepath.Join(*home, "trace.log"))
	for _, pair := range strings.Split(*serviceEnv, ",") {
		if key, value, ok := strings.Cut(pair, "="); ok && strings.HasPrefix(key, "FENNEC_COMPUTER_") {
			os.Setenv(key, value)
		}
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	brokerHome := userHome
	if *ownBroker && *budget == 0 {
		brokerHome = filepath.Join(*home, "broker")
		os.MkdirAll(brokerHome, 0700)
		os.Setenv("HOME", brokerHome)
	}
	if *budget > 0 {
		brokerHome = filepath.Join(*home, "broker")
		os.MkdirAll(brokerHome, 0700)
		os.Setenv("COMPUTER_LATENCY_BUDGET", strconv.Itoa(*budget))
		os.Setenv("HOME", brokerHome)
	}
	broker, err := trafficbroker.Ensure(ctx, brokerHome, executable, os.Stdout)
	os.Setenv("HOME", userHome)
	if err != nil {
		return err
	}
	defer broker.Close()
	defer removeTempProfile(*profile)
	defer stopService(*home)
	if *budget > 0 {
		defer stopPID(filepath.Join(brokerHome, "broker.pid"))
	}
	go func() {
		info := serverInfo{}
		record, site, err := prepare(ctx, *home)
		if err != nil {
			info.Error = err.Error()
		} else {
			info.Record, info.Site = record, site
		}
		data, _ := json.Marshal(info)
		os.WriteFile(filepath.Join(*home, "info.json.tmp"), data, 0600)
		os.Rename(filepath.Join(*home, "info.json.tmp"), filepath.Join(*home, "info.json"))
	}()
	go sampleNetwork(ctx, filepath.Join(*home, "net.log"))
	if *capacityWarmup > 0 {
		warmCtx, cancel := context.WithTimeout(ctx, *capacityWarmup)
		defer cancel()
		for i := 0; i < 3; i++ {
			go upload(warmCtx)
		}
	}
	for i := 0; i < *uploads; i++ {
		go upload(ctx)
	}
	return terminalstream.ServeWithSockets(ctx, os.Stdin, broker, nil, nil, nil, nil, func(ctx context.Context, target string) (net.Conn, error) {
		if target == terminalstream.SocketPreview {
			reader, writer := net.Pipe()
			go func() {
				defer writer.Close()
				stop := context.AfterFunc(ctx, func() { writer.Close() })
				defer stop()
				data := make([]byte, 64<<10)
				rand.Read(data)
				for ctx.Err() == nil {
					if _, err := writer.Write(data); err != nil {
						return
					}
				}
			}()
			return reader, nil
		}
		if target != terminalstream.SocketComputer {
			return nil, errors.New("only the browser socket is served")
		}
		return computer.DialService(ctx, *home)
	})
}

func stopService(serviceHome string) { stopPID(filepath.Join(serviceHome, "serve.pid")) }

// fixedBroker paces like the shared broker but at a fixed capacity.
func fixedBroker(ctx context.Context, userHome string, capacity int) error {
	dir := filepath.Join(userHome, ".config", "fennec", "traffic-v6")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	os.WriteFile(filepath.Join(userHome, "broker.pid"), []byte(strconv.Itoa(os.Getpid())), 0600)
	path := filepath.Join(dir, "out.sock")
	os.Remove(path)
	listener, err := trafficbroker.Listen(path)
	if err != nil {
		return err
	}
	defer listener.Close()
	return trafficbroker.Serve(ctx, listener, traffic.ConfigForCapacity(capacity))
}

// stopPID stops a process this program started and recorded.
func stopPID(pidFile string) {
	data, err := os.ReadFile(pidFile)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return
	}
	syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 100; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
}

func prepare(ctx context.Context, serviceHome string) (string, string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", err
	}
	logFile, err := os.OpenFile(filepath.Join(serviceHome, "page.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return "", "", err
	}
	colors, _ := json.Marshal(cssColors())
	html := strings.Replace(page, "PALETTE", string(colors), 1)
	var logMu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("POST /log", func(writer http.ResponseWriter, request *http.Request) {
		data, _ := io.ReadAll(io.LimitReader(request.Body, 4096))
		logMu.Lock()
		logFile.Write(append(bytes.TrimSpace(data), '\n'))
		logMu.Unlock()
		writer.WriteHeader(204)
	})
	mux.HandleFunc("/", func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		writer.Header().Set("Cache-Control", "no-store")
		io.WriteString(writer, html)
	})
	go http.Serve(listener, mux)
	site := "http://" + listener.Addr().String() + "/"
	if *animate {
		site += "?animate"
	}
	store := board.Store{Home: serviceHome, Role: "cloud"}
	project, err := store.CreateProject(board.Project{Name: "Browser latency", Key: "LAT", Description: "Temporary computer-latency measurement."})
	if err != nil {
		return "", "", err
	}
	body, _ := json.Marshal(map[string]string{"url": site, "project": project.ID, "title": "Latency measurement"})
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return computer.DialService(ctx, serviceHome)
	}}
	request, err := http.NewRequestWithContext(ctx, "POST", "http://computer.fennec/sessions", bytes.NewReader(body))
	if err != nil {
		return "", "", err
	}
	response, err := (&http.Client{Transport: transport, Timeout: 90 * time.Second}).Do(request)
	if err != nil {
		return "", "", err
	}
	defer response.Body.Close()
	var record struct {
		ID string `json:"id"`
	}
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&record) != nil || record.ID == "" {
		data, _ := io.ReadAll(response.Body)
		return "", "", fmt.Errorf("browser start failed: %d %s", response.StatusCode, data)
	}
	return record.ID, site, nil
}

func cssColors() []string {
	var colors []string
	for _, c := range palette {
		colors = append(colors, fmt.Sprintf("rgb(%d,%d,%d)", c[0], c[1], c[2]))
	}
	return colors
}

// sampleNetwork records the cloud computer's total egress every 500 ms.
func sampleNetwork(ctx context.Context, path string) {
	file, err := os.Create(path)
	if err != nil {
		return
	}
	defer file.Close()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		data, err := os.ReadFile("/sys/class/net/eth0/statistics/tx_bytes")
		if err == nil {
			fmt.Fprintf(file, "%d %s\n", time.Now().UnixNano(), strings.TrimSpace(string(data)))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// upload keeps one bulk HTTPS upload running, like an agent sending a long
// prompt to its model API. The body is random bytes.
func upload(ctx context.Context) {
	body := make([]byte, 4<<20)
	rand.Read(body)
	client := &http.Client{Timeout: 5 * time.Minute}
	for ctx.Err() == nil {
		request, err := http.NewRequestWithContext(ctx, "POST", "https://speed.cloudflare.com/__up", bytes.NewReader(body))
		if err != nil {
			return
		}
		response, err := client.Do(request)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		io.Copy(io.Discard, response.Body)
		response.Body.Close()
	}
}

// ---------------------------------------------------------------- client

type sample struct {
	Kind      string  `json:"kind"`
	Index     int     `json:"index"`
	Seq       int     `json:"seq"`
	Started   string  `json:"started_utc"`
	TotalMS   float64 `json:"total_ms"`
	TimedOut  bool    `json:"timed_out,omitempty"`
	UpdateKB  float64 `json:"update_kb"`
	BacklogKB float64 `json:"backlog_kb"` // bytes the service had read from VNC but the viewer had not received, at send time
	// Stages, ms. Negative or missing values mean a boundary was not seen.
	UplinkMS  float64   `json:"uplink_ms"`  // send on the Mac → bytes written to VNC on the cloud
	RenderMS  float64   `json:"render_ms"`  // → page painted the change (rAF + task)
	EncodeMS  float64   `json:"encode_ms"`  // → VNC finished sending the rectangle to the service
	ServiceMS float64   `json:"service_ms"` // → service handed it to the resident stream
	DownMS    float64   `json:"down_ms"`    // → last byte arrived on the Mac (pacing, network, queues)
	DecodeMS  float64   `json:"decode_ms"`  // → decoded into the viewer's framebuffer
	SentAt    time.Time `json:"sent_at"`
	SentOff   int64     `json:"sent_offset"`
	RectEnd   int64     `json:"rect_end_offset"`
	DoneAt    time.Time `json:"decoded_at"`
	Received  int64     `json:"received_at_send"`
	ArrivedAt time.Time `json:"arrived_at"`
}

type stats struct {
	Count  int     `json:"count"`
	P50    float64 `json:"p50_ms"`
	P95    float64 `json:"p95_ms"`
	Max    float64 `json:"max_ms"`
	Mean   float64 `json:"mean_ms"`
	Missed int     `json:"missing,omitempty"`
}

type metricValues struct {
	Values []float64 `json:"values"`
}

// Per-update evidence distinguishes a changed frame from the lossless refresh
// that can still be draining when the next input is sent.
type updateStats struct {
	Started    time.Time `json:"started_at"`
	Finished   time.Time `json:"finished_at"`
	Bytes      int64     `json:"bytes"`
	Rectangles int       `json:"rectangles"`
	Pixels     int       `json:"pixels"`
	TightBytes int64     `json:"tight_bytes"`
	OtherBytes int64     `json:"other_bytes"`
	JPEGBytes  int       `json:"jpeg_bytes"`
	SampleSeq  int       `json:"sample_seq,omitempty"`
}

type report struct {
	Kind           string                      `json:"kind"` // perf-guard judge input
	Source         string                      `json:"source,omitempty"`
	Host           string                      `json:"host,omitempty"`
	At             string                      `json:"at"`
	Metrics        map[string]metricValues     `json:"metrics"`
	Label          string                      `json:"label"`
	Boundary       string                      `json:"boundary"`
	Started        string                      `json:"started_utc"`
	Quality        int                         `json:"quality"`
	FineQuality    int                         `json:"fine_quality,omitempty"`
	Compression    int                         `json:"compression"`
	Uploads        int                         `json:"concurrent_uploads"`
	Animate        bool                        `json:"animate"`
	Continuous     bool                        `json:"continuous_updates"`
	Budget         int                         `json:"fixed_budget_bytes_per_s,omitempty"`
	ClockOffset    float64                     `json:"clock_offset_ms"`
	ClockRTT       float64                     `json:"clock_rtt_ms"`
	ClockDrift     float64                     `json:"clock_offset_change_ms"`
	EgressKBps     float64                     `json:"cloud_egress_kb_per_s"`
	ReceivedKBps   float64                     `json:"viewer_received_kb_per_s"`
	Summary        map[string]map[string]stats `json:"summary"`
	Samples        []*sample                   `json:"samples"`
	Updates        []updateStats               `json:"updates,omitempty"`
	FullRequests   int                         `json:"full_update_requests"`
	DeltaRequests  int                         `json:"incremental_update_requests"`
	BulkStreams    int                         `json:"bulk_streams"`
	BulkKBps       float64                     `json:"bulk_kb_per_s"`
	CapacityWarmup string                      `json:"capacity_warmup,omitempty"`
}

func dial(ctx context.Context) (*ssh.Client, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	root := filepath.Join(userHome, ".config/fennec")
	rawState, err := os.ReadFile(filepath.Join(root, "preparation.json"))
	if err != nil {
		return nil, err
	}
	var state struct {
		ID string `json:"runtime_id"`
	}
	if json.Unmarshal(rawState, &state) != nil || state.ID == "" {
		return nil, errors.New("paired runtime unavailable")
	}
	key, err := os.ReadFile(filepath.Join(root, "cloud/runtime_key"))
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		return nil, errors.New("invalid paired SSH identity")
	}
	verify, err := knownhosts.New(filepath.Join(root, "cloud/known_hosts"))
	if err != nil {
		return nil, err
	}
	address := net.JoinHostPort(runta.ActiveSSHHost(userHome), "22")
	raw, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	if tcp, ok := raw.(*net.TCPConn); ok {
		tcp.SetNoDelay(runta.SSHNoDelayEnabled(userHome))
	}
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	conn, channels, requests, err := ssh.NewClientConn(raw, address, &ssh.ClientConfig{User: state.ID, Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)}, HostKeyCallback: verify})
	if err != nil {
		raw.Close()
		return nil, err
	}
	raw.SetDeadline(time.Time{})
	return ssh.NewClient(conn, channels, requests), nil
}

func run(client *ssh.Client, command string) ([]byte, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return session.Output(command)
}

// syncClock returns cloud minus Mac (ms) from the fastest of n exchanges.
func syncClock(client *ssh.Client, n int) (offset, rtt float64, err error) {
	session, err := client.NewSession()
	if err != nil {
		return 0, 0, err
	}
	defer session.Close()
	in, _ := session.StdinPipe()
	out, _ := session.StdoutPipe()
	if err := session.Start(*remote + " -role clock"); err != nil {
		return 0, 0, err
	}
	reader := bufio.NewReader(out)
	rtt = math.Inf(1)
	for i := 0; i < n; i++ {
		before := time.Now()
		if _, err := io.WriteString(in, "t\n"); err != nil {
			return 0, 0, err
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			return 0, 0, err
		}
		after := time.Now()
		cloud, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64)
		if err != nil {
			return 0, 0, err
		}
		if d := float64(after.Sub(before).Microseconds()) / 1000; d < rtt {
			rtt = d
			mid := before.Add(after.Sub(before) / 2)
			offset = float64(cloud-mid.UnixNano()) / 1e6
		}
		time.Sleep(50 * time.Millisecond)
	}
	in.Close()
	return offset, rtt, nil
}

type mark struct {
	at     int64 // unix ns, cloud clock
	offset int64
}

func client(ctx context.Context) error {
	if (*remote == "" && *role == "client") || *output == "" {
		return errors.New("-remote (for client) and -out are required")
	}
	type workload struct {
		kind  string
		count int
	}
	var workloads []workload
	for _, part := range strings.Split(*samplesFlag, ",") {
		kind, count, ok := strings.Cut(part, ":")
		n, err := strconv.Atoi(count)
		if !ok || err != nil || n < 1 || (kind != "type" && kind != "click") {
			return fmt.Errorf("invalid -samples %q", part)
		}
		workloads = append(workloads, workload{kind, n})
	}
	var link remoteLink
	if *role == "local" && *simulatedRTT > 0 {
		simulated, err := startSimulated(ctx)
		if err != nil {
			return err
		}
		link = simulated
	} else if *role == "local" {
		local, err := startLocal(ctx)
		if err != nil {
			return err
		}
		link = local
	} else {
		remoteSide, err := startRemote(ctx)
		if err != nil {
			return err
		}
		link = remoteSide
	}
	defer link.close()
	var info serverInfo
	for start := time.Now(); ; {
		data, _ := link.read("info.json")
		if json.Unmarshal(data, &info) == nil && (info.Record != "" || info.Error != "") {
			break
		}
		if time.Since(start) > 90*time.Second {
			return errors.New("measured browser did not start")
		}
		time.Sleep(time.Second)
	}
	if info.Error != "" {
		return errors.New(info.Error)
	}
	offset, clockRTT, err := link.clock(30)
	if err != nil {
		return fmt.Errorf("clock: %w", err)
	}
	result := report{Label: *label, Started: time.Now().UTC().Format(time.RFC3339), Quality: *quality, Compression: *compression, Uploads: *uploads, Animate: *animate, Continuous: *continuous, Budget: *budget, ClockOffset: offset, ClockRTT: clockRTT,
		Boundary: "Mac: RFB key/pointer event written to the resident socket → end of the framebuffer update whose decoded pixels show the change (noVNC flips its display there). Excludes WKWebView canvas paint and display scan-out."}
	if *role == "local" {
		result.Boundary = "Cloud-local RFB input to complete framebuffer decode; excludes native UI paint."
		if *simulatedRTT > 0 {
			result.Boundary += " SIMULATED resident propagation RTT: " + simulatedRTT.String() + "; not a WAN measurement."
		}
	}
	result.CapacityWarmup = capacityWarmup.String()
	result.FineQuality = *fineQuality
	conn, err := link.socket(ctx)
	if err != nil {
		return fmt.Errorf("socket: %w", err)
	}
	defer conn.Close()
	dialer := websocket.Dialer{NetDialContext: func(context.Context, string, string) (net.Conn, error) { return conn, nil }, Subprotocols: []string{"binary"}, ReadBufferSize: 65536}
	socket, _, err := dialer.DialContext(ctx, "ws://computer.fennec/vnc?id="+info.Record, nil)
	if err != nil {
		return fmt.Errorf("websocket: %w", err)
	}
	defer socket.Close()
	times := &arrivals{}
	reader := &countingReader{times: times, next: func() ([]byte, time.Time, error) {
		_, data, err := socket.ReadMessage()
		return data, time.Now(), err
	}}
	viewer := &rfbClient{in: reader, quality: *quality, fineQuality: *fineQuality, compression: *compression, noContinuous: !*continuous, send: func(data []byte) error { return socket.WriteMessage(websocket.BinaryMessage, data) }}
	if err := viewer.handshake(); err != nil {
		return fmt.Errorf("rfb: %w", err)
	}
	var mu sync.Mutex
	var markerX, markerY = -1, -1
	var current *sample
	var expected [3]byte
	matched := false
	frameSaved := false
	found := make(chan struct{})
	done := make(chan struct{}, 1)
	viewer.onRect = func(x, y, w, h int, end int64) {
		mu.Lock()
		defer mu.Unlock()
		if markerX < 0 {
			if mx, my, ok := locate(viewer, calibration); ok {
				markerX, markerY = mx, my
				close(found)
			}
			return
		}
		if current == nil || x > markerX+8 || y > markerY+8 || x+w <= markerX-8 || y+h <= markerY-8 {
			return
		}
		if nearest(viewer, markerX, markerY) == expected {
			matched = true
		}
	}
	// noVNC shows an update only when the whole framebuffer update has
	// arrived (display.flip), so a change counts as seen at the end of the
	// update that carried it.
	viewer.onUpdate = func(start, end, size int64) {
		mu.Lock()
		defer mu.Unlock()
		update := viewer.updateStats
		update.Finished, update.Bytes = time.Now(), size
		if current != nil && matched {
			update.SampleSeq = current.Seq
		}
		result.Updates = append(result.Updates, update)
		result.FullRequests, result.DeltaRequests = viewer.fullRequests, viewer.deltaRequests
		if current == nil || !matched {
			return
		}
		matched = false
		current.DoneAt = time.Now()
		current.RectEnd = end
		current.ArrivedAt = times.at(end)
		if *framePNG != "" && !frameSaved && current.Kind == "click" {
			frameSaved = true
			picture := image.NewRGBA(image.Rect(0, 0, viewer.width, viewer.height))
			copy(picture.Pix, viewer.pixels)
			for i := 3; i < len(picture.Pix); i += 4 {
				picture.Pix[i] = 255
			}
			file, err := os.Create(*framePNG)
			if err == nil {
				err = png.Encode(file, picture)
				file.Close()
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, "frame snapshot:", err)
			}
		}
		current = nil
		done <- struct{}{}
	}
	loopErr := make(chan error, 1)
	go func() { loopErr <- viewer.loop() }()
	select {
	case <-found:
	case err := <-loopErr:
		return fmt.Errorf("viewer: %w", err)
	case <-time.After(60 * time.Second):
		return errors.New("marker never appeared")
	}
	time.Sleep(*warmup)
	var bulkBytes atomic.Int64
	for i := 0; i < *bulkStreams; i++ {
		bulk, err := link.bulkSocket(ctx)
		if err != nil {
			return fmt.Errorf("bulk stream: %w", err)
		}
		defer bulk.Close()
		go func() {
			buffer := make([]byte, 64<<10)
			for {
				n, err := bulk.Read(buffer)
				bulkBytes.Add(int64(n))
				if err != nil {
					return
				}
			}
		}()
	}
	startBytes, startTime := reader.total, time.Now()
	var samples []*sample
	seq := 0
	letters := "abcdefghijklmnopqrstuvwxyz"
	for _, load := range workloads {
		for i := 0; i < load.count; i++ {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			time.Sleep(*gap + time.Duration(i%5)*40*time.Millisecond)
			seq++
			s := &sample{Kind: load.kind, Index: i, Seq: seq}
			mu.Lock()
			expected = palette[seq%len(palette)]
			current = s
			matched = false
			mu.Unlock()
			clickX, clickY := markerX+300, markerY+250
			if load.kind == "click" {
				viewer.pointer(clickX, clickY, 0)
			}
			s.SentAt = time.Now()
			s.Started = s.SentAt.UTC().Format(time.RFC3339Nano)
			s.Received = reader.total // bytes received when sent; joined with the trace later
			if load.kind == "type" {
				symbol := uint32(letters[(seq-1)%len(letters)])
				s.SentOff, err = viewer.key(symbol, true)
				if err == nil {
					_, err = viewer.key(symbol, false)
				}
			} else {
				s.SentOff, err = viewer.pointer(clickX, clickY, 1)
				if err == nil {
					_, err = viewer.pointer(clickX, clickY, 0)
				}
			}
			if err != nil {
				return err
			}
			select {
			case <-done:
			case err := <-loopErr:
				return fmt.Errorf("viewer: %w", err)
			case <-time.After(*limit):
				mu.Lock()
				current = nil
				mu.Unlock()
				s.TimedOut = true
			}
			samples = append(samples, s)
			fmt.Fprintf(os.Stderr, "%s %d: %v\n", s.Kind, s.Index, s.DoneAt.Sub(s.SentAt).Round(time.Millisecond))
		}
	}
	endTime := time.Now()
	result.ReceivedKBps = float64(reader.total-startBytes) / 1024 / endTime.Sub(startTime).Seconds()
	result.BulkStreams = *bulkStreams
	result.BulkKBps = float64(bulkBytes.Load()) / 1024 / time.Since(startTime).Seconds()
	socket.Close()
	offsetAfter, _, _ := link.clock(20)
	result.ClockDrift = offsetAfter - offset
	raw, _ := json.Marshal(struct {
		Samples []*sample `json:"samples"`
		Offset  float64   `json:"offset_ms"`
	}{samples, offset})
	os.WriteFile(*output+".partial", raw, 0600)
	var traceData []byte
	for attempt := 0; ; attempt++ {
		if traceData, err = link.read("trace.log"); err == nil && len(traceData) > 0 {
			break
		}
		if attempt == 5 {
			return fmt.Errorf("trace: %v", err)
		}
		time.Sleep(time.Duration(attempt+1) * 3 * time.Second)
	}
	pageData, _ := link.read("page.log")
	netData, _ := link.read("net.log")
	marks := map[string][]mark{}
	stream := ""
	for _, line := range strings.Split(string(traceData), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			continue
		}
		stream = fields[1] // the last stream is this viewer's
		at, _ := strconv.ParseInt(fields[0], 10, 64)
		off, _ := strconv.ParseInt(fields[3], 10, 64)
		marks[fields[1]+" "+fields[2]] = append(marks[fields[1]+" "+fields[2]], mark{at, off})
	}
	firstAt := func(direction string, offset int64) int64 {
		list := marks[stream+" "+direction]
		i := sort.Search(len(list), func(i int) bool { return list[i].offset >= offset })
		if i == len(list) {
			return 0
		}
		return list[i].at
	}
	readAt := func(direction string, at int64) int64 { // bytes passed by a cloud time
		list := marks[stream+" "+direction]
		i := sort.Search(len(list), func(i int) bool { return list[i].at > at })
		if i == 0 {
			return 0
		}
		return list[i-1].offset
	}
	pages := map[int]map[string]float64{}
	for _, line := range strings.Split(string(pageData), "\n") {
		var entry map[string]any
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		values := map[string]float64{}
		for k, v := range entry {
			if f, ok := v.(float64); ok {
				values[k] = f
			}
		}
		pages[int(values["seq"])] = values
	}
	toMac := func(cloudNS int64) float64 { return float64(cloudNS)/1e6 - offset } // ms since epoch on the Mac clock
	ms := func(t time.Time) float64 { return float64(t.UnixNano()) / 1e6 }
	for _, s := range samples {
		if s.TimedOut {
			s.TotalMS = limit.Seconds() * 1000
			continue
		}
		s.TotalMS = ms(s.DoneAt) - ms(s.SentAt)
		sent := ms(s.SentAt)
		up := firstAt("up", s.SentOff)
		vnc := firstAt("vnc", s.RectEnd)
		ws := firstAt("ws", s.RectEnd)
		arrived := s.ArrivedAt
		stage := func(from, to float64) float64 {
			if from == 0 || to == 0 {
				return -1
			}
			return to - from
		}
		var upT, vncT, wsT, paintT float64
		if up != 0 {
			upT = toMac(up)
		}
		if vnc != 0 {
			vncT = toMac(vnc)
		}
		if ws != 0 {
			wsT = toMac(ws)
		}
		if p, ok := pages[s.Seq]; ok {
			paintT = p["paint"] - offset
		}
		s.UplinkMS = stage(sent, upT)
		s.RenderMS = stage(upT, paintT)
		s.EncodeMS = stage(paintT, vncT)
		if paintT == 0 {
			s.EncodeMS = stage(upT, vncT)
		}
		s.ServiceMS = stage(vncT, wsT)
		s.DownMS = stage(wsT, ms(arrived))
		s.DecodeMS = ms(s.DoneAt) - ms(arrived)
		// What the viewer still had to receive when the input was sent: bytes
		// VNC had handed the service by then, minus what had arrived.
		if up != 0 {
			s.BacklogKB = float64(readAt("vnc", up)-s.Received) / 1024
		}
	}
	// Size of the update that carried each change: from the end of the
	// previous sample's change (or the send) to this rectangle.
	for _, s := range samples {
		if !s.TimedOut {
			s.UpdateKB = float64(s.RectEnd-s.Received) / 1024
		}
	}
	result.Samples = samples
	result.Summary = map[string]map[string]stats{}
	for _, load := range workloads {
		pick := func(f func(*sample) float64) stats {
			var values []float64
			missing := 0
			for _, s := range samples {
				if s.Kind != load.kind {
					continue
				}
				v := f(s)
				if v < 0 || (s.TimedOut && f(s) != s.TotalMS) {
					missing++
					continue
				}
				values = append(values, v)
			}
			return summarize(values, missing)
		}
		result.Summary[load.kind] = map[string]stats{
			"total":   pick(func(s *sample) float64 { return s.TotalMS }),
			"uplink":  pick(func(s *sample) float64 { return s.UplinkMS }),
			"render":  pick(func(s *sample) float64 { return s.RenderMS }),
			"encode":  pick(func(s *sample) float64 { return s.EncodeMS }),
			"service": pick(func(s *sample) float64 { return s.ServiceMS }),
			"down":    pick(func(s *sample) float64 { return s.DownMS }),
			"decode":  pick(func(s *sample) float64 { return s.DecodeMS }),
			"update_kb": pick(func(s *sample) float64 {
				if s.TimedOut {
					return -1
				}
				return s.UpdateKB
			}),
			"backlog_kb": pick(func(s *sample) float64 {
				if s.TimedOut {
					return -1
				}
				return s.BacklogKB
			}),
		}
	}
	// Exclude capacity warmup and clock calibration from workload throughput.
	var workloadNet strings.Builder
	for _, line := range strings.Split(string(netData), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		at, _ := strconv.ParseInt(fields[0], 10, 64)
		if float64(at)/1e6-offset >= ms(startTime) && float64(at)/1e6-offset <= ms(endTime) {
			workloadNet.WriteString(line + "\n")
		}
	}
	result.EgressKBps = egress(workloadNet.String())
	// perf-guard: one value per sample; a sample that never showed counts as
	// the timeout, so a stall can't hide as a missing value.
	name := *prefix
	if name == "" {
		name = "mac.computer_"
		if *role == "local" {
			name = "computer.local_"
		}
	}
	result.Kind, result.Source, result.At = "computer", *source, time.Now().UTC().Format(time.RFC3339)
	result.Host, _ = os.Hostname()
	result.Metrics = map[string]metricValues{}
	for _, s := range samples {
		metric := name + "key_to_pixels_ms"
		if s.Kind == "click" {
			metric = name + "click_to_pixels_ms"
		}
		m := result.Metrics[metric]
		m.Values = append(m.Values, s.TotalMS)
		result.Metrics[metric] = m
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(*output, data, 0600); err != nil {
		return err
	}
	printSummary(result)
	return nil
}

func egress(data string) float64 {
	var first, last [2]int64
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		at, _ := strconv.ParseInt(fields[0], 10, 64)
		bytes, _ := strconv.ParseInt(fields[1], 10, 64)
		if first[0] == 0 {
			first = [2]int64{at, bytes}
		}
		last = [2]int64{at, bytes}
	}
	if last[0] <= first[0] {
		return 0
	}
	return float64(last[1]-first[1]) / 1024 / (float64(last[0]-first[0]) / 1e9)
}

func summarize(values []float64, missing int) stats {
	if len(values) == 0 {
		return stats{Missed: missing}
	}
	sort.Float64s(values)
	sum := 0.0
	for _, v := range values {
		sum += v
	}
	p95 := values[int(math.Ceil(0.95*float64(len(values))))-1]
	return stats{Count: len(values), P50: values[(len(values)-1)/2], P95: p95, Max: values[len(values)-1], Mean: sum / float64(len(values)), Missed: missing}
}

func printSummary(r report) {
	fmt.Printf("%s  quality=%d uploads=%d animate=%t egress=%.0f KB/s viewer=%.0f KB/s clock rtt=%.0f ms drift=%.1f ms\n", r.Label, r.Quality, r.Uploads, r.Animate, r.EgressKBps, r.ReceivedKBps, r.ClockRTT, r.ClockDrift)
	for kind, stages := range r.Summary {
		fmt.Printf("  %-5s", kind)
		for _, name := range []string{"total", "uplink", "render", "encode", "service", "down", "decode", "update_kb", "backlog_kb"} {
			s := stages[name]
			fmt.Printf("  %s %.0f/%.0f", name, s.P50, s.P95)
		}
		fmt.Printf("  (n=%d, timeouts=%d)\n", stages["total"].Count, timeouts(r, kind))
	}
}

func timeouts(r report, kind string) int {
	n := 0
	for _, s := range r.Samples {
		if s.Kind == kind && s.TimedOut {
			n++
		}
	}
	return n
}

// locate finds the calibration square and returns a point near its centre.
func locate(c *rfbClient, color [3]byte) (int, int, bool) {
	for y := 0; y < c.height; y += 4 {
		for x := 0; x < c.width; x += 4 {
			if close3(c.rgb(x, y), color) {
				// walk to the square's top-left corner, then to its centre
				left, top := x, y
				for left > 0 && close3(c.rgb(left-1, y), color) {
					left--
				}
				for top > 0 && close3(c.rgb(x, top-1), color) {
					top--
				}
				if left+20 < c.width && top+20 < c.height && close3(c.rgb(left+20, top+20), color) {
					return left + 20, top + 20, true
				}
			}
		}
	}
	return 0, 0, false
}

func close3(a, b [3]byte) bool {
	for i := 0; i < 3; i++ {
		if d := int(a[i]) - int(b[i]); d > 40 || d < -40 {
			return false
		}
	}
	return true
}

func nearest(c *rfbClient, x, y int) [3]byte {
	var sum [3]int
	points := [][2]int{{-8, -8}, {8, -8}, {-8, 8}, {8, 8}, {0, 0}}
	for _, p := range points {
		r, g, b := c.pixel(x+p[0], y+p[1])
		sum[0] += int(r)
		sum[1] += int(g)
		sum[2] += int(b)
	}
	avg := [3]int{sum[0] / len(points), sum[1] / len(points), sum[2] / len(points)}
	best, distance := calibration, math.MaxInt
	for _, candidate := range append([][3]byte{calibration}, palette...) {
		d := 0
		for i := 0; i < 3; i++ {
			d += (avg[i] - int(candidate[i])) * (avg[i] - int(candidate[i]))
		}
		if d < distance {
			best, distance = candidate, d
		}
	}
	if distance > 3*70*70 {
		return [3]byte{1, 2, 3}
	}
	return best
}

// remoteLink is how the client reaches the measured service: over its own
// SSH connection and resident stream (client), or directly on the cloud
// computer with no network in between (local).
type remoteLink interface {
	read(name string) ([]byte, error)
	clock(n int) (offset, rtt float64, err error)
	socket(ctx context.Context) (net.Conn, error)
	bulkSocket(ctx context.Context) (net.Conn, error)
	close()
}

type sshLink struct {
	client    *ssh.Client
	transport *terminalstream.Transport
}

func startRemote(ctx context.Context) (*sshLink, error) {
	sshClient, err := dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("ssh: %w", err)
	}
	command := fmt.Sprintf("%s -role server -home %s -profile %s -upload %d -animate=%t -budget %d -own-broker=%t -capacity-warmup %s -timeout %s", *remote, *home, *profile, *uploads, *animate, *budget, *ownBroker, capacityWarmup.String(), (*deadline + time.Minute).String())
	if *keepProfile {
		command += " -keep-profile=true"
	}
	if *serviceEnv != "" {
		command += " -service-env " + *serviceEnv
	}
	transport, err := terminalstream.StartSSHContext(ctx, sshClient, command)
	if err != nil {
		sshClient.Close()
		return nil, fmt.Errorf("stream: %w", err)
	}
	if err := transport.Ready(ctx); err != nil {
		transport.Close()
		sshClient.Close()
		return nil, fmt.Errorf("stream ready: %w", err)
	}
	return &sshLink{sshClient, transport}, nil
}

func (l *sshLink) read(name string) ([]byte, error) {
	return run(l.client, "cat "+*home+"/"+name+" 2>/dev/null")
}
func (l *sshLink) clock(n int) (float64, float64, error) { return syncClock(l.client, n) }
func (l *sshLink) socket(ctx context.Context) (net.Conn, error) {
	return l.transport.DialSocket(ctx, terminalstream.SocketComputer, "")
}
func (l *sshLink) bulkSocket(ctx context.Context) (net.Conn, error) {
	return l.transport.DialSocket(ctx, terminalstream.SocketPreview, "")
}
func (l *sshLink) close() { l.transport.Close(); l.client.Close() }

type localLink struct{ cancel context.CancelFunc }

func startLocal(ctx context.Context) (*localLink, error) {
	if err := os.RemoveAll(*home); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(*home, 0700); err != nil {
		return nil, err
	}
	if !isDisposableProfile(*profile) {
		return nil, errors.New("refusing to measure in the shared browser profile")
	}
	os.Setenv("FENNEC_COMPUTER_PROFILE", *profile)
	os.Setenv("FENNEC_COMPUTER_TRACE", filepath.Join(*home, "trace.log"))
	for _, pair := range strings.Split(*serviceEnv, ",") {
		if key, value, ok := strings.Cut(pair, "="); ok && strings.HasPrefix(key, "FENNEC_COMPUTER_") {
			os.Setenv(key, value)
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		info := serverInfo{}
		record, site, err := prepare(ctx, *home)
		if err != nil {
			info.Error = err.Error()
		} else {
			info.Record, info.Site = record, site
		}
		data, _ := json.Marshal(info)
		os.WriteFile(filepath.Join(*home, "info.json"), data, 0600)
	}()
	go sampleNetwork(ctx, filepath.Join(*home, "net.log"))
	for i := 0; i < *uploads; i++ {
		go upload(ctx)
	}
	return &localLink{cancel}, nil
}

func (l *localLink) read(name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(*home, name))
}
func (l *localLink) clock(int) (float64, float64, error) { return 0, 0, nil }
func (l *localLink) socket(ctx context.Context) (net.Conn, error) {
	return computer.DialService(ctx, *home)
}
func (l *localLink) bulkSocket(context.Context) (net.Conn, error) {
	return nil, errors.New("bulk streams require the resident SSH path")
}
func (l *localLink) close() { l.cancel(); stopService(*home); removeTempProfile(*profile) }
