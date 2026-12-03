//go:build linux

// Command build-pressure checks that parallel compiles in agent sessions
// stay inside the build group (internal/cpusched) instead of causing a
// global OOM (FEN-754). Run it from an agent session on the cloud computer:
//
//	build-pressure -workers 8 -mib 2048                  # synthetic clippy-drivers
//	build-pressure -- cargo clippy --workspace           # sample a real build
//
// The synthetic build is a process named cargo that, once moved, starts
// -workers processes named clippy-driver growing to -mib each, like the
// eight 2 GiB clippy-drivers of the 2026-12-03 incident. They are stopped
// early if the build group does not take them within -contain (no guard
// running) or if available memory falls below -floor. The report records
// global and build-group memory every -every and whether the other
// sessions, the browser and the model gateway survived.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const buildGroup = "/sys/fs/cgroup/fennec/build"

func main() {
	if len(os.Args) == 4 && os.Args[1] == "worker" {
		worker(os.Args[2], os.Args[3])
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "driver" {
		driver(os.Args[2], os.Args[3])
		return
	}
	workers := flag.Int("workers", 8, "synthetic compilers (ignored with a command)")
	size := flag.Int("mib", 2048, "MiB each synthetic compiler grows to")
	hold := flag.Duration("hold", 30*time.Second, "how long synthetic compilers hold their memory")
	every := flag.Duration("every", 250*time.Millisecond, "sampling interval")
	contain := flag.Duration("contain", 5*time.Second, "stop synthetic compilers not in the build group by then")
	floor := flag.Int64("floor", 768, "stop synthetic compilers below this MemAvailable (MiB)")
	out := flag.String("out", "", "write the JSON report here")
	flag.Parse()

	r := run{Started: time.Now().UTC(), Host: host(), Every: every.String()}
	r.Protected = protected()
	r.OOMBefore = vmstat("oom_kill")
	r.BuildEventsBefore = events(buildGroup + "/memory.events")
	r.BuildLimits = limits()

	var cmds []*exec.Cmd
	synthetic := len(flag.Args()) == 0
	var done <-chan error
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	if !synthetic {
		args := flag.Args()
		r.Workload = strings.Join(args, " ")
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			fail(err)
		}
		ch := make(chan error, 1)
		go func() { ch <- cmd.Wait() }()
		done = ch
		cmds = append(cmds, cmd)
	} else {
		r.Workload = fmt.Sprintf("a synthetic cargo starting %d clippy-drivers × %d MiB (64 MiB per 250 ms), held %s", *workers, *size, *hold)
		self, err := os.Executable()
		if err != nil {
			fail(err)
		}
		dir, err := os.MkdirTemp("", "build-pressure-")
		if err != nil {
			fail(err)
		}
		defer os.RemoveAll(dir)
		// Like Cargo: the driver is caught first, then starts its
		// compilers, which are born in its group.
		for _, name := range []string{"cargo", "clippy-driver"} {
			if err := os.Symlink(self, filepath.Join(dir, name)); err != nil {
				fail(err)
			}
		}
		cmd := exec.Command(filepath.Join(dir, "cargo"), "driver", strconv.Itoa(*workers), strconv.Itoa(*size))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			fail(err)
		}
		cmds = append(cmds, cmd)
		ch := make(chan error, 1)
		time.AfterFunc(*hold, func() { ch <- nil })
		done = ch
	}

	ticker := time.NewTicker(*every)
	defer ticker.Stop()
	begin := time.Now()
	sample := func() {
		s := sampleNow(begin, cmds)
		r.Samples = append(r.Samples, s)
		if s.Alive > r.MaxWorkers {
			r.MaxWorkers = s.Alive
		}
		if s.AvailableMiB < r.MinAvailableMiB || r.MinAvailableMiB == 0 {
			r.MinAvailableMiB = s.AvailableMiB
		}
		if s.BuildMiB > r.PeakBuildMiB {
			r.PeakBuildMiB = s.BuildMiB
		}
		if s.BuildSwapMiB > r.PeakBuildSwapMiB {
			r.PeakBuildSwapMiB = s.BuildSwapMiB
		}
		if s.CompilersMiB > r.PeakCompilersMiB {
			r.PeakCompilersMiB = s.CompilersMiB
		}
	}
loop:
	for {
		select {
		case err := <-done:
			if err != nil {
				r.CommandError = err.Error()
			}
			break loop
		case <-stop:
			r.Stopped = "interrupted"
			if !synthetic {
				syscall.Kill(-cmds[0].Process.Pid, syscall.SIGKILL)
				<-done
			}
			break loop
		case <-ticker.C:
			sample()
			last := r.Samples[len(r.Samples)-1]
			if synthetic {
				if last.AvailableMiB < *floor {
					r.Stopped = fmt.Sprintf("MemAvailable %d MiB below the %d MiB floor", last.AvailableMiB, *floor)
					break loop
				}
				if time.Since(begin) > *contain && last.InBuild < last.Alive+1 {
					r.Stopped = fmt.Sprintf("%d of %d compiler processes outside the build group after %s: no guard", last.Alive+1-last.InBuild, last.Alive+1, *contain)
					break loop
				}
			}
		}
	}
	sample()
	if synthetic {
		// Workers gone before the run ended were killed by the kernel.
		r.WorkersKilled = r.MaxWorkers - r.Samples[len(r.Samples)-1].Alive
		syscall.Kill(-cmds[0].Process.Pid, syscall.SIGKILL)
		cmds[0].Wait()
	}
	r.Ended = time.Now().UTC()
	r.OOMAfter = vmstat("oom_kill")
	r.BuildEventsAfter = events(buildGroup + "/memory.events")
	r.GlobalOOM = globalOOM(r.Started)
	for i := range r.Protected {
		p := &r.Protected[i]
		p.Alive = startTime(p.PID) == p.Start
	}
	data, _ := json.MarshalIndent(r, "", "  ")
	if *out != "" {
		if err := os.WriteFile(*out, data, 0644); err != nil {
			fail(err)
		}
	}
	summary(r)
}

type run struct {
	Started, Ended    time.Time
	Host              map[string]string
	Workload          string
	Every             string
	BuildLimits       map[string]string
	Protected         []protectedProcess
	OOMBefore         int64
	OOMAfter          int64
	GlobalOOM         int
	BuildEventsBefore map[string]int64
	BuildEventsAfter  map[string]int64
	MinAvailableMiB   int64
	PeakBuildMiB      int64
	PeakBuildSwapMiB  int64
	PeakCompilersMiB  int64
	MaxWorkers        int
	WorkersKilled     int
	CommandError      string `json:",omitempty"`
	Stopped           string `json:",omitempty"`
	Samples           []sample
}

type sample struct {
	At           string
	AvailableMiB int64
	SwapUsedMiB  int64
	BuildMiB     int64
	BuildSwapMiB int64
	CompilersMiB int64 // RSS of every process in the build group
	Compilers    int
	// Synthetic compilers running, and how many of them and their driver
	// are in the build group.
	Alive, InBuild int
}

type protectedProcess struct {
	PID   int
	Name  string
	Start string
	Alive bool
}

// driver stands in for Cargo: it waits to be moved, then starts compilers.
func driver(workers, mib string) {
	n, _ := strconv.Atoi(workers)
	time.Sleep(2 * time.Second)
	link := filepath.Join(filepath.Dir(os.Args[0]), "clippy-driver")
	for i := 0; i < n; i++ {
		cmd := exec.Command(link, "worker", mib, "64")
		cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			fail(err)
		}
		go cmd.Wait()
	}
	for {
		time.Sleep(time.Hour)
	}
}

// held keeps a worker's memory reachable while it sleeps.
var held [][]byte

func worker(mib, step string) {
	total, _ := strconv.Atoi(mib)
	chunk, _ := strconv.Atoi(step)
	for got := 0; got < total; got += chunk {
		b := make([]byte, chunk<<20)
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1
		}
		held = append(held, b)
		time.Sleep(250 * time.Millisecond)
	}
	for {
		time.Sleep(time.Hour)
	}
}

func sampleNow(begin time.Time, cmds []*exec.Cmd) sample {
	info := meminfo()
	s := sample{
		At:           fmt.Sprintf("%.2fs", time.Since(begin).Seconds()),
		AvailableMiB: info["MemAvailable"] >> 10,
		SwapUsedMiB:  (info["SwapTotal"] - info["SwapFree"]) >> 10,
		BuildMiB:     number(buildGroup+"/memory.current") >> 20,
		BuildSwapMiB: number(buildGroup+"/memory.swap.current") >> 20,
	}
	procs, _ := os.ReadFile(buildGroup + "/cgroup.procs")
	for _, pid := range strings.Fields(string(procs)) {
		s.Compilers++
		s.CompilersMiB += rss(pid) >> 10
	}
	if len(cmds) != 1 || cmds[0].Process == nil {
		return s
	}
	inBuild := func(pid string) bool {
		group, _ := os.ReadFile("/proc/" + pid + "/cgroup")
		return strings.Contains(string(group), "/fennec/build")
	}
	driver := strconv.Itoa(cmds[0].Process.Pid)
	if inBuild(driver) {
		s.InBuild++
	}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		end := strings.LastIndexByte(string(stat), ')')
		fields := strings.Fields(string(stat[end+1:]))
		// A killed worker stays a zombie until the driver reaps it.
		if len(fields) < 2 || fields[1] != driver || fields[0] == "Z" {
			continue
		}
		s.Alive++
		if inBuild(e.Name()) {
			s.InBuild++
		}
	}
	return s
}

// protected lists what a global OOM killed or threatened in the incident:
// the browser, agents and the model gateway.
func protected() []protectedProcess {
	names := map[string]bool{"chrome": true, "claude": true, "codex": true, "kimi-code": true, "magpie": true, "agy": true, "Xvnc": true, "Xtigervnc": true}
	var list []protectedProcess
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, _ := os.ReadFile("/proc/" + e.Name() + "/comm")
		name := strings.TrimSpace(string(comm))
		if names[name] {
			list = append(list, protectedProcess{PID: pid, Name: name, Start: startTime(pid)})
		}
	}
	return list
}

func startTime(pid int) string {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	end := strings.LastIndexByte(string(stat), ')')
	fields := strings.Fields(string(stat[end+1:]))
	if len(fields) < 20 {
		return ""
	}
	return fields[19]
}

func globalOOM(since time.Time) int {
	out, err := exec.Command("journalctl", "-k", "--no-pager", "-o", "cat", "--since", since.Local().Format("2006-01-02 15:04:05")).Output()
	if err != nil {
		return -1
	}
	return strings.Count(string(out), "global_oom")
}

func meminfo() map[string]int64 {
	m := map[string]int64{}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return m
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 {
			v, _ := strconv.ParseInt(fields[1], 10, 64)
			m[strings.TrimSuffix(fields[0], ":")] = v
		}
	}
	return m
}

func rss(pid string) int64 {
	data, _ := os.ReadFile("/proc/" + pid + "/status")
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "VmRSS:"); ok {
			n, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
			return n
		}
	}
	return 0
}

func vmstat(key string) int64 {
	data, _ := os.ReadFile("/proc/vmstat")
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, key+" "); ok {
			n, _ := strconv.ParseInt(v, 10, 64)
			return n
		}
	}
	return 0
}

func events(path string) map[string]int64 {
	m := map[string]int64{}
	data, _ := os.ReadFile(path)
	for _, line := range strings.Split(string(data), "\n") {
		if k, v, ok := strings.Cut(line, " "); ok {
			m[k], _ = strconv.ParseInt(v, 10, 64)
		}
	}
	return m
}

func number(path string) int64 {
	data, _ := os.ReadFile(path)
	n, _ := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return n
}

func limits() map[string]string {
	m := map[string]string{}
	for _, name := range []string{"memory.high", "memory.max", "memory.swap.max", "cpu.weight"} {
		data, err := os.ReadFile(buildGroup + "/" + name)
		if err != nil {
			m[name] = "missing"
			continue
		}
		m[name] = strings.TrimSpace(string(data))
	}
	return m
}

func host() map[string]string {
	info := meminfo()
	kernel, _ := os.ReadFile("/proc/sys/kernel/osrelease")
	name, _ := os.Hostname()
	return map[string]string{
		"hostname":  name,
		"kernel":    strings.TrimSpace(string(kernel)),
		"cpus":      strconv.Itoa(runtime.NumCPU()),
		"mem_total": fmt.Sprintf("%d MiB", info["MemTotal"]>>10),
		"swap":      fmt.Sprintf("%d MiB", info["SwapTotal"]>>10),
		"boundary":  "cloud-local: /proc/meminfo, /proc/vmstat, the build cgroup and the kernel journal on this machine",
	}
}

func summary(r run) {
	alive, total := 0, len(r.Protected)
	for _, p := range r.Protected {
		if p.Alive {
			alive++
		}
	}
	fmt.Printf("workload: %s\n", r.Workload)
	fmt.Printf("build group limits: %v\n", r.BuildLimits)
	fmt.Printf("peak build group: %d MiB RAM (+%d MiB swap); peak compiler RSS %d MiB\n", r.PeakBuildMiB, r.PeakBuildSwapMiB, r.PeakCompilersMiB)
	fmt.Printf("lowest MemAvailable: %d MiB\n", r.MinAvailableMiB)
	fmt.Printf("build group events: high %d, max %d, oom_kill %d\n",
		r.BuildEventsAfter["high"]-r.BuildEventsBefore["high"], r.BuildEventsAfter["max"]-r.BuildEventsBefore["max"], r.BuildEventsAfter["oom_kill"]-r.BuildEventsBefore["oom_kill"])
	fmt.Printf("OOM kills (all): %d; global OOM in the kernel log: %d\n", r.OOMAfter-r.OOMBefore, r.GlobalOOM)
	if r.WorkersKilled > 0 {
		fmt.Printf("synthetic compilers killed by the kernel: %d\n", r.WorkersKilled)
	}
	fmt.Printf("browser, agents and gateway alive: %d of %d\n", alive, total)
	if r.CommandError != "" {
		fmt.Printf("command: %s\n", r.CommandError)
	}
	if r.Stopped != "" {
		fmt.Printf("stopped early: %s\n", r.Stopped)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "build-pressure:", err)
	os.Exit(1)
}
