package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fennec/fenbase"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type definition struct {
	ID, Binary, Protocol string
	Args                 []string
	Multi                bool
}
type sample struct {
	Sessions   int    `json:"sessions"`
	RSSKiB     int64  `json:"rss_kib"`
	PSSKiB     int64  `json:"pss_kib"`
	FDs        int    `json:"fds"`
	Processes  int    `json:"processes"`
	CPUTicks   uint64 `json:"cpu_ticks"`
	ReadBytes  uint64 `json:"read_bytes"`
	WriteBytes uint64 `json:"write_bytes"`
	ElapsedMS  int64  `json:"elapsed_ms"`
}
type result struct {
	Harness        string           `json:"harness"`
	Version        string           `json:"version"`
	Command        []string         `json:"command"`
	Protocol       string           `json:"protocol"`
	Multi          bool             `json:"multi_session_requested"`
	Samples        []sample         `json:"samples"`
	Stop           string           `json:"stop"`
	Error          string           `json:"error,omitempty"`
	Host           string           `json:"host"`
	Kernel         string           `json:"kernel"`
	Timestamp      string           `json:"timestamp"`
	BudgetMiB      int              `json:"budget_mib"`
	Scope          string           `json:"scope"`
	SessionIDs     []string         `json:"session_ids,omitempty"`
	MockRequests   map[string]int   `json:"mock_requests"`
	CompletedTurns int              `json:"completed_turns"`
	Flow           string           `json:"agent_flow,omitempty"`
	Leases         []map[string]any `json:"leases,omitempty"`
	MachineEvents  []map[string]any `json:"machine_events,omitempty"`
}
type process struct {
	command   *exec.Cmd
	input     io.WriteCloser
	replies   chan map[string]any
	mu        sync.Mutex
	stderr    strings.Builder
	next      int
	sawMarker bool
	cleanup   func()
}

var confined bool

func start(ctx context.Context, def definition, directory, work, endpoint string) (*process, error) {
	command := exec.CommandContext(ctx, def.Binary, def.Args...)
	command.Dir = work
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + directory, "CODEX_HOME=" + directory, "XDG_CONFIG_HOME=" + directory, "XDG_CACHE_HOME=" + directory, "FENNEC_TEST_MODE=1", "FENNEC_PURPOSE=isolated-v1", "NO_OPEN_BROWSER=1"}
	environment, err := mockSetup(def, directory, endpoint)
	if err != nil {
		return nil, err
	}
	command.Env = append(command.Env, environment...)
	cleanup := func() {}
	if confined {
		args, paths, failure := pinnedCommand(def)
		if failure != nil {
			return nil, failure
		}
		address, _ := url.Parse(endpoint)
		var sidecar []string
		if def.ID == "opencode" {
			sidecar = []string{args[0], "serve", "--hostname", "127.0.0.1", "--port", "29999"}
			executable, _ := os.Executable()
			args = []string{executable, "_opencode"}
			command.Env = append(command.Env, "OPENCODE_PASSWORD=fenbase-mock-fixture", "OPENCODE_SERVER_PASSWORD=fenbase-mock-fixture")
		}
		command, cleanup, err = fenbase.ConfinedCommand(args, work, directory, paths, command.Env, []string{address.Host}, sidecar, "")
		if err != nil {
			return nil, err
		}
	}
	if !confined {
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		command.Cancel = func() error {
			if command.Process != nil {
				return syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
			}
			return nil
		}
	}
	command.WaitDelay = time.Second
	input, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err = command.Start(); err != nil {
		cleanup()
		return nil, err
	}
	child := &process{command: command, input: input, replies: make(chan map[string]any, 256), cleanup: cleanup}
	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 4096), 1<<20)
		for scanner.Scan() {
			child.mu.Lock()
			if child.stderr.Len() < 8192 {
				child.stderr.WriteString(scanner.Text() + "\n")
			}
			child.mu.Unlock()
		}
	}()
	go func() {
		defer close(child.replies)
		var trace *os.File
		if directory := os.Getenv("FENBASE_BENCH_TRACE"); directory != "" {
			trace, _ = os.OpenFile(filepath.Join(directory, def.ID+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if trace != nil {
				defer trace.Close()
			}
		}
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 4096), 4<<20)
		for scanner.Scan() {
			if trace != nil {
				fmt.Fprintln(trace, scanner.Text())
			}
			var message map[string]any
			if json.Unmarshal(scanner.Bytes(), &message) == nil {
				select {
				case child.replies <- message:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return child, nil
}

func (child *process) request(ctx context.Context, message map[string]any) (map[string]any, error) {
	child.next++
	id := fmt.Sprintf("probe-%d", child.next)
	if message["type"] == "control_request" {
		message["request_id"] = id
	} else {
		message["id"] = id
	}
	if err := json.NewEncoder(child.input).Encode(message); err != nil {
		return nil, err
	}
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case response, open := <-child.replies:
			if !open {
				child.mu.Lock()
				text := child.stderr.String()
				child.mu.Unlock()
				return nil, fmt.Errorf("host exited: %.2000s", text)
			}
			encoded, _ := json.Marshal(response)
			if strings.Contains(string(encoded), "FENBASE_MOCK_OK") {
				child.sawMarker = true
			}
			if response["method"] == "session/requestRuntimePreferences" && response["id"] != nil {
				json.NewEncoder(child.input).Encode(map[string]any{"id": response["id"], "result": map[string]any{"nativeSearchEnhancementsEnabled": false, "toolSearchMode": "off", "memoryEnabled": false, "agentAlwaysBackgroundEnabled": false}})
				continue
			}
			matches := response["id"] == id
			if nested, ok := response["response"].(map[string]any); ok {
				matches = matches || nested["request_id"] == id
			}
			if matches {
				if failure, exists := response["error"]; exists {
					return nil, fmt.Errorf("protocol error: %v", failure)
				}
				return response, nil
			}
		case <-timer.C:
			return nil, fmt.Errorf("request timeout: %v", message["method"])
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (child *process) initialize(ctx context.Context, def definition) error {
	var message map[string]any
	switch def.Protocol {
	case "codex":
		message = map[string]any{"method": "initialize", "params": map[string]any{"clientInfo": map[string]string{"name": "fenbase_probe", "version": "1"}, "capabilities": map[string]bool{"experimentalApi": true}}}
	case "acp":
		message = map[string]any{"jsonrpc": "2.0", "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": true, "writeTextFile": true}, "terminal": true}}}
	case "claude":
		message = map[string]any{"type": "control_request", "request": map[string]any{"subtype": "initialize", "hooks": map[string]any{}}}
	case "pi":
		message = map[string]any{"type": "get_state"}
	case "zcode":
		return nil
	case "grok":
		message = map[string]any{"jsonrpc": "2.0", "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{"fs": map[string]bool{"readTextFile": true, "writeTextFile": true}, "terminal": true}, "clientInfo": map[string]string{"name": "fenbase_probe", "version": "1"}}}
	}
	_, err := child.request(ctx, message)
	if err == nil && def.Protocol == "codex" {
		err = json.NewEncoder(child.input).Encode(map[string]string{"method": "initialized"})
	}
	return err
}

func (child *process) newSession(ctx context.Context, def definition, directory string) (string, error) {
	var message map[string]any
	switch def.Protocol {
	case "codex":
		message = map[string]any{"method": "thread/start", "params": map[string]any{"cwd": directory, "approvalPolicy": "never", "sandbox": "read-only"}}
	case "acp":
		message = map[string]any{"jsonrpc": "2.0", "method": "session/new", "params": map[string]any{"cwd": directory, "mcpServers": []any{}}}
	case "zcode":
		message = map[string]any{"method": "session/create", "params": map[string]any{"workspace": map[string]string{"workspacePath": directory, "workspaceKey": directory}, "model": map[string]any{"providerId": "mock", "modelId": "fenbase-mock", "options": map[string]string{"reasoningLevel": "disabled"}}, "titleGenerationEnabled": false, "toolAllowlist": []string{}}}
		message["params"].(map[string]any)["thoughtLevel"] = "disabled"
	case "grok":
		message = map[string]any{"method": "session/new", "params": map[string]any{"cwd": directory, "mcpServers": []any{}}}
	default:
		return fmt.Sprint(child.command.Process.Pid), nil
	}
	response, err := child.request(ctx, message)
	if err != nil {
		return "", err
	}
	result, _ := response["result"].(map[string]any)
	if id, ok := result["sessionId"].(string); ok && id != "" {
		return id, nil
	}
	for _, key := range []string{"thread", "session"} {
		if nested, ok := result[key].(map[string]any); ok {
			for _, field := range []string{"id", "sessionId"} {
				if id, ok := nested[field].(string); ok && id != "" {
					return id, nil
				}
			}
		}
	}
	return "", fmt.Errorf("session response omitted native session ID: %v", result)
}

func resourceSample(processes []*process, count int, started time.Time) sample {
	value := sample{Sessions: count, ElapsedMS: time.Since(started).Milliseconds()}
	parents := map[int]int{}
	entries, _ := os.ReadDir("/proc")
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		end := strings.LastIndex(string(data), ")")
		if end < 0 {
			continue
		}
		fields := strings.Fields(string(data)[end+1:])
		if len(fields) > 1 {
			parent, _ := strconv.Atoi(fields[1])
			parents[pid] = parent
		}
	}
	pids := map[int]bool{}
	for _, process := range processes {
		pids[process.command.Process.Pid] = true
	}
	for changed := true; changed; {
		changed = false
		for pid, parent := range parents {
			if pids[parent] && !pids[pid] {
				pids[pid] = true
				changed = true
			}
		}
	}
	for pid := range pids {
		base := filepath.Join("/proc", strconv.Itoa(pid))
		data, err := os.ReadFile(filepath.Join(base, "smaps_rollup"))
		if err != nil {
			continue
		}
		value.Processes++
		for _, line := range strings.Split(string(data), "\n") {
			var name string
			var number int64
			if _, err := fmt.Sscanf(line, "%s %d", &name, &number); err == nil {
				if name == "Rss:" {
					value.RSSKiB += number
				}
				if name == "Pss:" {
					value.PSSKiB += number
				}
			}
		}
		fds, _ := os.ReadDir(filepath.Join(base, "fd"))
		value.FDs += len(fds)
		data, _ = os.ReadFile(filepath.Join(base, "io"))
		for _, line := range strings.Split(string(data), "\n") {
			var name string
			var number uint64
			fmt.Sscanf(line, "%s %d", &name, &number)
			if name == "read_bytes:" {
				value.ReadBytes += number
			}
			if name == "write_bytes:" {
				value.WriteBytes += number
			}
		}
		data, _ = os.ReadFile(filepath.Join(base, "stat"))
		end := strings.LastIndex(string(data), ")")
		if end >= 0 {
			fields := strings.Fields(string(data)[end+1:])
			if len(fields) > 12 {
				user, _ := strconv.ParseUint(fields[11], 10, 64)
				system, _ := strconv.ParseUint(fields[12], 10, 64)
				value.CPUTicks += user + system
			}
		}
	}
	return value
}

func run(def definition, max, budget int, settle time.Duration, turns bool) (report result) {
	mock := newMockProvider()
	defer mock.server.Close()
	host, _ := os.Hostname()
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	report = result{Harness: def.ID, Protocol: def.Protocol, Multi: def.Multi, Host: host, Kernel: strings.TrimSpace(string(kernel)), Timestamp: time.Now().In(time.FixedZone("UTC+8", 8*3600)).Format(time.RFC3339), BudgetMiB: budget, Scope: "no-inference initialized idle hosts; no production credentials; not active-turn capacity"}
	if turns {
		report.Scope = "resident sessions, one sequential completed mock-model turn per session; process-tree PSS budget; excludes supervisor/model fixture; not simultaneous inference throughput"
	}
	if confined {
		report.Scope += "; strict Fenbase Linux sandbox"
	}
	defer func() { report.MockRequests = mock.counts() }()
	binary, err := exec.LookPath(def.Binary)
	if err != nil {
		report.Stop = "not-installed"
		report.Error = err.Error()
		return report
	}
	def.Binary = binary
	report.Command = append([]string{binary}, def.Args...)
	versionCtx, cancelVersion := context.WithTimeout(context.Background(), 5*time.Second)
	version, _ := exec.CommandContext(versionCtx, binary, "--version").CombinedOutput()
	cancelVersion()
	report.Version = strings.TrimSpace(string(version))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	directory, _ := os.MkdirTemp("", "fenbase-bench-")
	defer os.RemoveAll(directory)
	work := filepath.Join(directory, "work")
	os.MkdirAll(work, 0700)
	processes := []*process{}
	defer func() {
		cancel()
		for _, process := range processes {
			syscall.Kill(-process.command.Process.Pid, syscall.SIGKILL)
			process.command.Wait()
			process.cleanup()
		}
	}()
	started := time.Now()
	var child *process
	for count := 1; count <= max; count++ {
		if child == nil || !def.Multi {
			home := filepath.Join(directory, fmt.Sprint(count))
			os.MkdirAll(home, 0700)
			child, err = start(ctx, def, home, work, mock.server.URL)
			if err == nil {
				processes = append(processes, child)
				err = child.initialize(ctx, def)
			}
			if err != nil {
				report.Stop = "initialization-failed"
				report.Error = err.Error()
				break
			}
		}
		var sessionID string
		if sessionID, err = child.newSession(ctx, def, work); err != nil {
			report.Stop = "session-create-failed"
			report.Error = err.Error()
			break
		}
		for _, previous := range report.SessionIDs {
			if previous == sessionID {
				err = fmt.Errorf("duplicate native session ID: %s", sessionID)
			}
		}
		if err != nil {
			report.Stop = "duplicate-session"
			report.Error = err.Error()
			break
		}
		report.SessionIDs = append(report.SessionIDs, sessionID)
		if turns {
			if err = child.turn(ctx, def, sessionID); err != nil {
				report.Stop = "mock-turn-failed"
				report.Error = err.Error()
				break
			}
			report.CompletedTurns++
		}
		time.Sleep(settle)
		measurement := resourceSample(processes, count, started)
		report.Samples = append(report.Samples, measurement)
		if measurement.PSSKiB > int64(budget)*1024 {
			report.Stop = "memory-budget"
			break
		}
		if measurement.Processes < len(processes) {
			report.Stop = "host-exited"
			break
		}
		if count == max {
			report.Stop = "session-cap-lower-bound"
		}
	}
	return report
}

func main() {
	if fenbase.NetworkProxyMain() || fenbase.SandboxMain() || fenbase.OpenCodeBridgeMain() || fenbase.MachineCLIMain() {
		return
	}
	flag.BoolVar(&confined, "sandbox", false, "use the Fenbase Linux central execution sandbox")
	harness := flag.String("harness", "all", "harness ID or all")
	maximum := flag.Int("max-sessions", 2, "session sweep cap")
	budget := flag.Int("budget-mib", 512, "stop after this aggregate PSS budget")
	settle := flag.Duration("settle", time.Second, "settle between allocations")
	turns := flag.Bool("turns", false, "complete one mock-model turn in every allocated session")
	serverMode := flag.Bool("server-smoke", false, "exercise the actual Fenbase authentication, session and streaming API")
	serverCapacity := flag.Bool("server-capacity", false, "sweep sessions through Fenbase including supervisor and mock-provider process memory")
	perSession := flag.Bool("per-session", false, "use one confined native host per session, matching the first server implementation")
	profiles := flag.String("profiles", "", "write mock-only launch profiles to this JSON file and serve their local model fixture until interrupted")
	flag.Parse()
	if runtime.GOOS != "linux" || *maximum < 1 || *budget < 128 {
		fmt.Fprintln(os.Stderr, "Linux, positive session count and budget >=128 MiB required")
		os.Exit(2)
	}
	definitions := []definition{{"codex-desktop", "codex", "codex", []string{"app-server", "--listen", "stdio://"}, true}, {"codex", "codex", "codex", []string{"app-server", "--listen", "stdio://"}, true}, {"claude", "claude", "claude", []string{"--print", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--tools", "", "--strict-mcp-config", "--mcp-config", "{\"mcpServers\":{}}"}, false}, {"agy", "agy", "acp", []string{"acp"}, true}, {"pi", "pi", "pi", []string{"--mode", "rpc", "--no-tools", "--no-session"}, false}, {"kimi", "kimi", "acp", []string{"acp"}, true}, {"zcode", "zcode", "zcode", []string{"app-server", "--stdio"}, true}, {"opencode", "opencode", "acp", []string{"acp"}, true}, {"grok", "grok", "grok", []string{"agent", "--no-leader", "stdio"}, true}, {"cursor", "cursor-agent", "acp", []string{"acp"}, true}}
	if *profiles != "" {
		mock := newMockProvider()
		defer mock.server.Close()
		configured := map[string]fenbase.HarnessConfig{}
		for _, def := range definitions {
			if *harness != "all" && !strings.Contains(","+*harness+",", ","+def.ID+",") {
				continue
			}
			profile, err := mockProfile(def, mock.server.URL)
			if err != nil {
				fmt.Fprintln(os.Stderr, def.ID+": "+err.Error())
				os.Exit(1)
			}
			configured[def.ID] = profile
		}
		data, _ := json.MarshalIndent(configured, "", "  ")
		if err := os.WriteFile(*profiles, data, 0600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("Mock-only profiles written; provider ready at", mock.server.URL)
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		<-ctx.Done()
		return
	}
	for _, def := range definitions {
		if *perSession {
			def.Multi = false
		}
		if *harness != "all" && !strings.Contains(","+*harness+",", ","+def.ID+",") {
			continue
		}
		if *serverMode || *serverCapacity {
			count := 1
			if *serverCapacity {
				count = *maximum
			}
			json.NewEncoder(os.Stdout).Encode(serverSmoke(def, count, *budget, *serverCapacity))
		} else {
			json.NewEncoder(os.Stdout).Encode(run(def, *maximum, *budget, *settle, *turns))
		}
	}
}
