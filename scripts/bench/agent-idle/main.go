package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

type Config struct {
	Agent                string
	Version              string
	Variant              string
	Command              []string
	Env                  []string
	Directory            string
	Ready                string
	Done                 string
	Reply                string
	Prompt               string
	IsolateCodex         bool
	CodexDaemonRelease   string
	CodexConfigOverrides map[string]any
	Protocol             string
	SDKModule            string
	LogicalSessions      int
	Model                string
	ReclaimHighMiB       int64
	CgroupParent         string
}

type Process struct {
	PID         int
	PPID        int
	Name        string
	StartTicks  string
	Role        string
	Exe         string
	RSSKiB      int64
	PSSKiB      int64
	PrivateKiB  int64
	SwapKiB     int64
	AnonPSSKiB  int64
	FilePSSKiB  int64
	UserTicks   int64
	SystemTicks int64
	MajorFaults int64
	Mappings    map[string]Mapping
	Cgroup      string
	Error       string `json:",omitempty"`
}

type Sample struct {
	At                  time.Time
	Phase               string
	Seconds             float64
	RSSKiB              int64
	PSSKiB              int64
	PrivateKiB          int64
	SwapKiB             int64
	Processes           []Process
	Host                string
	CgroupMemoryBytes   int64  `json:",omitempty"`
	CgroupSwapBytes     int64  `json:",omitempty"`
	HostMemAvailableKiB int64  `json:",omitempty"`
	HostMemoryPressure  string `json:",omitempty"`
}

type Result struct {
	Config                    Config
	Started                   time.Time
	Finished                  time.Time
	CodexSourceConfigSHA256   string `json:",omitempty"`
	ReadyAt                   time.Time
	ColdSeconds               float64
	ReplyAt                   time.Time
	SubmittedAt               time.Time
	ResponseSeconds           float64
	StartupCPUSeconds         float64
	ResponseCPUSeconds        float64
	FirstSessionResumeSeconds float64
	WakeResponseSeconds       float64
	ControlResponseSeconds    float64
	ControlCPUSeconds         float64
	WakeCPUSeconds            float64
	WakeMajorFaults           int64
	ReclaimError              string `json:",omitempty"`
	ReclaimSeconds            float64
	CgroupReadings            map[string]string `json:",omitempty"`
	Samples                   []Sample
	Error                     string `json:",omitempty"`
}

type Terminal struct {
	mu   sync.Mutex
	data strings.Builder
	log  *os.File
}

func (terminal *Terminal) Write(data []byte) (int, error) {
	terminal.mu.Lock()
	defer terminal.mu.Unlock()
	if terminal.log != nil {
		_, _ = terminal.log.Write(data)
	}
	return terminal.data.Write(data)
}

func (terminal *Terminal) text() string {
	terminal.mu.Lock()
	defer terminal.mu.Unlock()
	return terminal.data.String()
}

var ansi = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Z0-9]|\x1b[78=>DM]`)
var cancelled = make(chan struct{})

func plain(raw string) string { return ansi.ReplaceAllString(raw, " ") }

func procTable() map[int]Process {
	entries, _ := os.ReadDir("/proc")
	processes := map[int]Process{}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue
		}
		end := strings.LastIndexByte(string(data), ')')
		start := strings.IndexByte(string(data), '(')
		if end < 0 || start < 0 {
			continue
		}
		fields := strings.Fields(string(data[end+1:]))
		if len(fields) < 20 {
			continue
		}
		parent, _ := strconv.Atoi(fields[1])
		processes[pid] = Process{PID: pid, PPID: parent, Name: string(data[start+1 : end]), StartTicks: fields[19]}
		process := processes[pid]
		process.UserTicks, _ = strconv.ParseInt(fields[11], 10, 64)
		process.SystemTicks, _ = strconv.ParseInt(fields[12], 10, 64)
		process.MajorFaults, _ = strconv.ParseInt(fields[9], 10, 64)
		processes[pid] = process
	}
	return processes
}

func descendants(root int, known map[int]string) map[int]Process {
	processes := procTable()
	for pid, start := range known {
		if processes[pid].StartTicks != start {
			delete(known, pid)
		}
	}
	marker := fmt.Sprintf("FENNEC_IDLE_BENCH_PID=%d", root)
	for pid := range processes {
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		if err == nil && strings.Contains("\x00"+string(data), "\x00"+marker+"\x00") {
			known[pid] = processes[pid].StartTicks
		}
	}
	if process, exists := processes[root]; exists {
		known[root] = process.StartTicks
	}
	for changed := true; changed; {
		changed = false
		for pid, process := range processes {
			if known[pid] == "" && known[process.PPID] != "" {
				known[pid] = process.StartTicks
				changed = true
			}
		}
	}
	return processes
}

func sample(root int, known map[int]string, phase string, anchor time.Time) Sample {
	result := Sample{At: time.Now(), Phase: phase, Seconds: time.Since(anchor).Seconds()}
	processes := descendants(root, known)
	for pid := range known {
		process, exists := processes[pid]
		if !exists {
			continue
		}
		process.Exe, _ = os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
		membership, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
		process.Cgroup = strings.TrimSpace(string(membership))
		process.Role = "child"
		if pid == root {
			process.Role = "frontend"
		}
		command, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if strings.Contains(string(command), "\x00app-server\x00") {
			process.Role = "app-server"
		}
		if strings.Contains(string(command), "\x00pid-update-loop") {
			process.Role = "daemon-updater"
		}
		data, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", pid))
		if err != nil {
			process.Error = err.Error()
		} else {
			for _, line := range strings.Split(string(data), "\n") {
				fields := strings.Fields(line)
				if len(fields) < 2 {
					continue
				}
				value, _ := strconv.ParseInt(fields[1], 10, 64)
				switch fields[0] {
				case "Rss:":
					process.RSSKiB = value
				case "Pss:":
					process.PSSKiB = value
				case "Private_Clean:", "Private_Dirty:":
					process.PrivateKiB += value
				case "Swap:":
					process.SwapKiB = value
				case "Pss_Anon:":
					process.AnonPSSKiB = value
				case "Pss_File:":
					process.FilePSSKiB = value
				}
			}
		}
		result.RSSKiB += process.RSSKiB
		result.PSSKiB += process.PSSKiB
		result.PrivateKiB += process.PrivateKiB
		result.SwapKiB += process.SwapKiB
		result.Processes = append(result.Processes, process)
		if strings.Contains(process.Name, "claude") {
			result.Processes[len(result.Processes)-1].Mappings = memoryMappings(pid, process.Exe)
		}
	}
	sort.Slice(result.Processes, func(left, right int) bool { return result.Processes[left].PID < result.Processes[right].PID })
	load, _ := os.ReadFile("/proc/loadavg")
	result.Host = strings.TrimSpace(string(load))
	meminfo, _ := os.ReadFile("/proc/meminfo")
	for _, line := range strings.Split(string(meminfo), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && fields[0] == "MemAvailable:" {
			result.HostMemAvailableKiB, _ = strconv.ParseInt(fields[1], 10, 64)
		}
	}
	pressure, _ := os.ReadFile("/proc/pressure/memory")
	result.HostMemoryPressure = strings.TrimSpace(string(pressure))
	return result
}

func waitUntil(terminal *Terminal, pattern string, offset int, timeout time.Duration, exited <-chan struct{}) error {
	matcher := regexp.MustCompile(pattern)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		raw := terminal.text()
		if len(raw) >= offset && matcher.MatchString(raw[offset:]) {
			return nil
		}
		select {
		case <-cancelled:
			return fmt.Errorf("interrupted")
		case <-exited:
			return fmt.Errorf("process exited before pattern %q", pattern)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for %q", pattern)
}

func run(config Config, output string, checkpoints []time.Duration, only string, finish *sync.WaitGroup) (result Result) {
	barrier := func() { finish.Done(); finish.Wait() }
	defer func() {
		if barrier != nil {
			barrier()
		}
	}()
	result.Config = config
	cgroup := ""
	if config.ReclaimHighMiB > 0 {
		var err error
		cgroup, err = os.MkdirTemp(config.CgroupParent, "agent-idle-")
		if err != nil {
			result.Error = err.Error()
			return
		}
		defer os.Remove(cgroup)
	}
	if config.IsolateCodex {
		home, err := os.MkdirTemp("", "fen949-codex-")
		if err != nil {
			result.Error = err.Error()
			return
		}
		defer os.RemoveAll(home)
		source := os.Getenv("CODEX_HOME")
		if source == "" {
			userHome, _ := os.UserHomeDir()
			source = filepath.Join(userHome, ".codex")
		}
		for _, name := range []string{"config.toml", "auth.json"} {
			data, err := os.ReadFile(filepath.Join(source, name))
			if err != nil {
				continue
			}
			if name == "config.toml" {
				result.CodexSourceConfigSHA256 = configDigest(data)
				data, err = overrideCodexConfig(data, config.CodexConfigOverrides)
				if err != nil {
					result.Error = err.Error()
					return
				}
			}
			if err := os.WriteFile(filepath.Join(home, name), data, 0600); err != nil {
				result.Error = err.Error()
				return
			}
		}
		if config.CodexDaemonRelease != "" {
			packageDir := filepath.Join(home, "packages", "app-server-daemon")
			if err := os.MkdirAll(filepath.Join(packageDir, "releases"), 0700); err != nil {
				result.Error = err.Error()
				return
			}
			version := filepath.Base(config.CodexDaemonRelease)
			if err := os.Symlink(config.CodexDaemonRelease, filepath.Join(packageDir, "releases", version)); err != nil {
				result.Error = err.Error()
				return
			}
			if err := os.Symlink(config.CodexDaemonRelease, filepath.Join(packageDir, "current")); err != nil {
				result.Error = err.Error()
				return
			}
			if err := os.WriteFile(filepath.Join(packageDir, "auto-update-version"), []byte(version), 0600); err != nil {
				result.Error = err.Error()
				return
			}
		}
		config.Env = append(config.Env, "CODEX_HOME="+home)
	}
	command := exec.Command("/bin/sh", append([]string{"-c", `export FENNEC_IDLE_BENCH_PID=$$; exec "$@"`, "bench"}, config.Command...)...)
	if cgroup != "" {
		command = exec.Command("/bin/sh", append([]string{"-c", `export FENNEC_IDLE_BENCH_PID=$$; printf '%s' "$$" > "$1/cgroup.procs" || exit; shift; exec "$@"`, "bench", cgroup}, config.Command...)...)
	}
	command.Dir = config.Directory
	for _, value := range os.Environ() {
		name := strings.SplitN(value, "=", 2)[0]
		if strings.HasPrefix(name, "FENNEC_") || strings.HasPrefix(name, "CODEX_") {
			continue
		}
		command.Env = append(command.Env, value)
	}
	command.Env = append(command.Env, "TERM=xterm-256color", "COLORTERM=truecolor")
	command.Env = append(command.Env, config.Env...)
	terminal := &Terminal{}
	logFile, errLog := os.OpenFile(output+".terminal", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if errLog != nil {
		result.Error = errLog.Error()
		return
	}
	terminal.log = logFile
	defer terminal.log.Close()
	result.Started = time.Now()
	var master io.ReadWriteCloser
	var err error
	if config.Protocol == "" {
		master, err = pty.StartWithSize(command, &pty.Winsize{Rows: 40, Cols: 120})
	} else {
		master, err = startPipes(command, terminal)
	}
	if err != nil {
		result.Error = err.Error()
		return
	}
	exited := make(chan struct{})
	go func() { _ = command.Wait(); close(exited) }()
	known := map[int]string{}
	stopTracking := make(chan struct{})
	var tracking sync.Mutex
	go func() {
		for {
			select {
			case <-stopTracking:
				return
			case <-time.After(time.Second):
			}
			tracking.Lock()
			descendants(command.Process.Pid, known)
			tracking.Unlock()
		}
	}()
	go func() {
		buffer := make([]byte, 32768)
		for {
			count, readErr := master.Read(buffer)
			if count > 0 {
				_, _ = terminal.Write(buffer[:count])
			}
			if readErr != nil {
				return
			}
		}
	}()
	defer func() {
		barrier()
		barrier = nil
		close(stopTracking)
		tracking.Lock()
		descendants(command.Process.Pid, known)
		for pid := range known {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		tracking.Unlock()
		_ = syscall.Kill(-command.Process.Pid, syscall.SIGTERM)
		select {
		case <-exited:
		case <-time.After(2 * time.Second):
			_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
		}
		tracking.Lock()
		descendants(command.Process.Pid, known)
		for pid := range known {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		tracking.Unlock()
		_ = master.Close()
		result.Finished = time.Now()
		_ = os.WriteFile(output+".terminal", []byte(terminal.text()), 0600)
		encoded, _ := json.MarshalIndent(result, "", "  ")
		_ = os.WriteFile(output+".json", encoded, 0600)
	}()
	client := &protocolClient{config: config, writer: master, terminal: terminal, exited: exited}
	if config.Protocol != "" {
		err = client.initialize()
	} else {
		err = waitUntil(terminal, config.Ready, 0, 90*time.Second, exited)
	}
	if err != nil {
		result.Error = err.Error()
		return
	}
	result.ReadyAt = time.Now()
	result.ColdSeconds = result.ReadyAt.Sub(result.Started).Seconds()
	tracking.Lock()
	result.StartupCPUSeconds, _ = processCost(command.Process.Pid, known)
	tracking.Unlock()
	fmt.Printf("%s ready %.3fs\n", output, result.ColdSeconds)
	collect := func(phase string, anchor time.Time) bool {
		for _, checkpoint := range checkpoints {
			for time.Since(anchor) < checkpoint {
				select {
				case <-cancelled:
					result.Error = "interrupted"
					return false
				case <-exited:
					result.Error = "process exited during idle"
					return false
				case <-time.After(100 * time.Millisecond):
				}
			}
			tracking.Lock()
			reading := sample(command.Process.Pid, known, phase, anchor)
			tracking.Unlock()
			if cgroup != "" {
				current, _ := os.ReadFile(filepath.Join(cgroup, "memory.current"))
				swap, _ := os.ReadFile(filepath.Join(cgroup, "memory.swap.current"))
				reading.CgroupMemoryBytes, _ = strconv.ParseInt(strings.TrimSpace(string(current)), 10, 64)
				reading.CgroupSwapBytes, _ = strconv.ParseInt(strings.TrimSpace(string(swap)), 10, 64)
			}
			if phase == "reclaimed" {
				for _, process := range reading.Processes {
					if !strings.Contains(process.Cgroup, filepath.Base(cgroup)) {
						result.Error = "owned process moved out of its reclaim cgroup"
						return false
					}
				}
			}
			result.Samples = append(result.Samples, reading)
			encoded, _ := json.MarshalIndent(result, "", "  ")
			if err := os.WriteFile(output+".json", encoded, 0600); err != nil {
				result.Error = err.Error()
				return false
			}
			fmt.Printf("%s %s %.1fs RSS %.1f PSS %.1f MiB (%d processes)\n", output, phase, reading.Seconds, float64(reading.RSSKiB)/1024, float64(reading.PSSKiB)/1024, len(reading.Processes))
		}
		return true
	}
	if only != "reply" && !collect("untouched", result.ReadyAt) {
		return
	}
	if only == "untouched" {
		return
	}
	offset := len(terminal.text())
	tracking.Lock()
	beforeCPU, _ := processCost(command.Process.Pid, known)
	tracking.Unlock()
	if config.Protocol == "" {
		_, _ = master.Write([]byte(config.Prompt))
		time.Sleep(300 * time.Millisecond)
		result.SubmittedAt = time.Now()
		_, _ = master.Write([]byte("\r"))
	} else {
		result.SubmittedAt = time.Now()
		if err = client.prompt(); err != nil {
			result.Error = err.Error()
			return
		}
	}
	if err = waitUntil(terminal, config.Reply, offset, 180*time.Second, exited); err != nil {
		result.Error = err.Error()
		return
	}
	if config.Protocol == "" {
		match := regexp.MustCompile(config.Reply).FindStringIndex(terminal.text()[offset:])
		offset += match[1]
	}
	if err = waitUntil(terminal, config.Done, offset, 60*time.Second, exited); err != nil {
		result.Error = err.Error()
		return
	}
	result.ReplyAt = time.Now()
	result.ResponseSeconds = result.ReplyAt.Sub(result.SubmittedAt).Seconds()
	tracking.Lock()
	afterCPU, _ := processCost(command.Process.Pid, known)
	tracking.Unlock()
	result.ResponseCPUSeconds = afterCPU - beforeCPU
	fmt.Printf("%s reply complete\n", output)
	if !collect("after_reply", result.ReplyAt) {
		return
	}
	if config.LogicalSessions > 1 {
		firstSession := client.session
		for index := 1; index < config.LogicalSessions; index++ {
			if err = client.newSession(); err != nil {
				result.Error = err.Error()
				return
			}
			if _, err = client.turn(); err != nil {
				result.Error = err.Error()
				return
			}
		}
		if !collect(fmt.Sprintf("logical_sessions_%d", config.LogicalSessions), time.Now()) {
			return
		}
		client.session = firstSession
		result.FirstSessionResumeSeconds, err = client.turn()
		if err != nil {
			result.Error = "first session resume: " + err.Error()
			return
		}
	}
	if cgroup != "" {
		membership, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", command.Process.Pid))
		if !strings.Contains(string(membership), filepath.Base(cgroup)) {
			result.Error = "measurement process moved out of its reclaim cgroup"
			return
		}
		tracking.Lock()
		controlBefore, _ := processCost(command.Process.Pid, known)
		tracking.Unlock()
		result.ControlResponseSeconds, err = client.turn()
		if err != nil {
			result.Error = err.Error()
			return
		}
		tracking.Lock()
		controlAfter, _ := processCost(command.Process.Pid, known)
		tracking.Unlock()
		result.ControlCPUSeconds = controlAfter - controlBefore
		if err = writeCgroup(filepath.Join(cgroup, "memory.high"), strconv.FormatInt(config.ReclaimHighMiB*1024*1024, 10)); err != nil {
			result.Error = err.Error()
			return
		}
		reclaimStarted := time.Now()
		if err = writeCgroup(filepath.Join(cgroup, "memory.reclaim"), "1G"); err != nil {
			result.ReclaimError = err.Error()
		}
		result.ReclaimSeconds = time.Since(reclaimStarted).Seconds()
		if !collect("reclaimed", time.Now()) {
			return
		}
		result.CgroupReadings = map[string]string{}
		for _, name := range []string{"memory.current", "memory.swap.current", "memory.events", "memory.stat", "memory.high", "memory.pressure"} {
			data, _ := os.ReadFile(filepath.Join(cgroup, name))
			result.CgroupReadings[name] = string(data)
		}
		if err = writeCgroup(filepath.Join(cgroup, "memory.high"), "max"); err != nil {
			result.Error = err.Error()
			return
		}
		tracking.Lock()
		beforeCPU, beforeFaults := processCost(command.Process.Pid, known)
		tracking.Unlock()
		wakeStart := time.Now()
		result.WakeResponseSeconds, err = client.turn()
		if err != nil {
			result.Error = err.Error()
			return
		}
		tracking.Lock()
		afterCPU, afterFaults := processCost(command.Process.Pid, known)
		result.Samples = append(result.Samples, sample(command.Process.Pid, known, "after_wake", wakeStart))
		tracking.Unlock()
		result.WakeCPUSeconds = afterCPU - beforeCPU
		result.WakeMajorFaults = afterFaults - beforeFaults
	}
	return
}

func main() {
	reportPattern := flag.String("report", "", "summarize completed base/opt/five JSON files matching this glob")
	configPath := flag.String("config", "", "JSON launch configuration")
	output := flag.String("out", "", "output prefix; terminal transcripts are private")
	count := flag.Int("sessions", 1, "simultaneous sessions")
	seconds := flag.String("seconds", "30,300", "idle checkpoints")
	only := flag.String("only", "both", "both, untouched, or reply")
	flag.Parse()
	if *reportPattern != "" {
		if err := report(*reportPattern); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if *configPath == "" || *output == "" {
		flag.Usage()
		os.Exit(2)
	}
	data, err := os.ReadFile(*configPath)
	if err != nil {
		panic(err)
	}
	var config Config
	if err := json.Unmarshal(data, &config); err != nil {
		panic(err)
	}
	var checkpoints []time.Duration
	for _, value := range strings.Split(*seconds, ",") {
		duration, err := time.ParseDuration(value + "s")
		if err != nil {
			panic(err)
		}
		checkpoints = append(checkpoints, duration)
	}
	_ = os.MkdirAll(filepath.Dir(*output), 0700)
	if *only == "inspect" {
		input := bufio.NewScanner(os.Stdin)
		for input.Scan() {
			fmt.Println(plain(input.Text()))
		}
		return
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-signals
		close(cancelled)
	}()
	var group sync.WaitGroup
	var finish sync.WaitGroup
	finish.Add(*count)
	failed := make(chan bool, *count)
	for index := 0; index < *count; index++ {
		group.Add(1)
		go func(index int) {
			defer group.Done()
			result := run(config, fmt.Sprintf("%s-%d", *output, index+1), checkpoints, *only, &finish)
			failed <- result.Error != ""
			if result.Error != "" {
				fmt.Println(result.Error)
			}
		}(index)
	}
	group.Wait()
	close(failed)
	for failure := range failed {
		if failure {
			os.Exit(1)
		}
	}
}
