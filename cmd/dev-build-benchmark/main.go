package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type benchmark struct {
	ctx                                                  context.Context
	repo, installer, state, output, root, readyTool, sha string
	sequence                                             int
}

func (bench *benchmark) pending() (bool, error) {
	data, err := exec.Command(bench.readyTool, "--state", bench.state, "--repo", bench.repo).Output()
	if err != nil {
		return false, err
	}
	if len(data) == 0 {
		return true, nil
	}
	var ready struct {
		SHA string `json:"source_sha"`
	}
	if err := json.Unmarshal(data, &ready); err != nil {
		return false, err
	}
	files, err := filepath.Glob(filepath.Join(bench.state, "requests", "*.json"))
	if err != nil {
		return false, err
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		var request struct {
			SHA string `json:"source_sha"`
		}
		if err := json.Unmarshal(data, &request); err != nil {
			return false, err
		}
		if err := exec.Command("git", "-C", bench.repo, "merge-base", "--is-ancestor", request.SHA, ready.SHA).Run(); err != nil {
			return true, nil
		}
	}
	return false, nil
}

func diskFree(path string) (int64, error) {
	data, err := exec.Command("df", "-Pk", path).Output()
	if err != nil {
		return 0, err
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 4 {
		return 0, fmt.Errorf("invalid disk sample")
	}
	value, err := strconv.ParseInt(fields[3], 10, 64)
	return value * 1024, err
}

func rss(groups map[int]bool) (int64, error) {
	data, err := exec.Command("ps", "-axo", "pgid=,rss=").Output()
	if err != nil {
		return 0, err
	}
	var total int64
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		group, err := strconv.Atoi(fields[0])
		if err != nil || !groups[group] {
			continue
		}
		memory, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return 0, err
		}
		total += memory * 1024
	}
	return total, nil
}

func (bench *benchmark) trial(slots []int, warmup bool) error {
	if pending, err := bench.pending(); err != nil || pending {
		return fmt.Errorf("acceptance has priority: pending=%t error=%v", pending, err)
	}
	bench.sequence++
	name := fmt.Sprintf("%02d-n%d-warmup%t", bench.sequence, len(slots), warmup)
	directory := filepath.Join(bench.output, name)
	if err := os.Mkdir(directory, 0700); err != nil {
		return err
	}
	before, err := diskFree(bench.root)
	if err != nil {
		return err
	}
	background, _ := exec.Command("uptime").Output()
	started := time.Now()
	groups := map[int]bool{}
	var processes []*exec.Cmd
	var logs []*os.File
	type completion struct {
		pid int
		err error
	}
	completed := make(chan completion, len(slots))
	defer func() {
		outstanding := len(groups)
		for _, process := range processes {
			if groups[process.Process.Pid] {
				_ = syscall.Kill(-process.Process.Pid, syscall.SIGKILL)
			}
		}
		for outstanding > 0 {
			<-completed
			outstanding--
		}
		for _, output := range logs {
			_ = output.Close()
		}
	}()
	for _, slot := range slots {
		output, err := os.Create(filepath.Join(directory, fmt.Sprintf("slot-%d.log", slot)))
		if err != nil {
			return err
		}
		logs = append(logs, output)
		command := exec.Command("sh", bench.installer, "--build-only", "--tag", "benchmark", bench.sha)
		command.Env = append(os.Environ(), "FENNEC_BUILD_DESKTOP=1", "FENNEC_DEV_SLOTS=5", "FENNEC_DEV_SLOT_ONLY="+strconv.Itoa(slot), "FENNEC_DEV_SOURCE_REPO="+bench.repo, "FENNEC_DEV_STATE_DIR="+filepath.Join(bench.output, "state"), "FENNEC_DEV_ARTIFACT_DIR="+filepath.Join(directory, fmt.Sprintf("artifact-%d", slot)), "FENNEC_DEV_BENCHMARK_TOUCH=1", "FENNEC_DEV_REQUIRE_CLONE=1", "FENNEC_DEV_LOCK_TIMEOUT=600", "CARGO_BUILD_JOBS=2", "GOMAXPROCS=2", "GOFLAGS=-p=2")
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		command.Stdout, command.Stderr = output, output
		if err := command.Start(); err != nil {
			return err
		}
		processes = append(processes, command)
		groups[command.Process.Pid] = true
		go func(command *exec.Cmd) { completed <- completion{command.Process.Pid, command.Wait()} }(command)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	timeout := time.NewTimer(20 * time.Minute)
	defer timeout.Stop()
	remaining, successes, peak, samples := len(slots), 0, int64(0), 0
	reason := ""
	for remaining > 0 && reason == "" {
		select {
		case <-bench.ctx.Done():
			reason = bench.ctx.Err().Error()
		case result := <-completed:
			delete(groups, result.pid)
			remaining--
			if result.err == nil {
				successes++
			}
		case <-timeout.C:
			reason = "trial timeout"
		case <-ticker.C:
			memory, err := rss(groups)
			if err != nil {
				reason = err.Error()
				break
			}
			samples++
			if memory > peak {
				peak = memory
			}
			if samples%5 == 0 {
				pending, err := bench.pending()
				if err != nil || pending {
					reason = fmt.Sprintf("acceptance priority: pending=%t error=%v", pending, err)
				}
			}
		}
	}
	if remaining > 0 {
		for _, process := range processes {
			if groups[process.Process.Pid] {
				_ = syscall.Kill(-process.Process.Pid, syscall.SIGTERM)
			}
		}
		grace, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		for remaining > 0 {
			select {
			case result := <-completed:
				delete(groups, result.pid)
				remaining--
			case <-grace.Done():
				for _, process := range processes {
					if groups[process.Process.Pid] {
						_ = syscall.Kill(-process.Process.Pid, syscall.SIGKILL)
					}
				}
				for remaining > 0 {
					result := <-completed
					delete(groups, result.pid)
					remaining--
				}
			}
		}
		cancel()
	}
	finished := time.Now()
	after, err := diskFree(bench.root)
	if err != nil {
		return err
	}
	zone := time.FixedZone("UTC+8", 8*60*60)
	record := map[string]any{"schema": 1, "source_sha": bench.sha, "started_at": started.In(zone), "finished_at": finished.In(zone), "slots": slots, "concurrency": len(slots), "warmup": warmup, "successes": successes, "elapsed_ms": finished.Sub(started).Milliseconds(), "builds_per_hour": float64(successes) / finished.Sub(started).Hours(), "sampled_sum_rss_peak_bytes": peak, "memory_samples": samples, "free_before_bytes": before, "free_after_bytes": after, "observed_disk_growth_bytes": before - after, "background_uptime": strings.TrimSpace(string(background)), "interrupted": reason, "logs": directory}
	output, err := os.OpenFile(filepath.Join(bench.output, "trials.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	encodeErr := json.NewEncoder(output).Encode(record)
	output.Close()
	if encodeErr != nil {
		return encodeErr
	}
	_ = json.NewEncoder(os.Stdout).Encode(record)
	if reason != "" || successes != len(slots) {
		return fmt.Errorf("trial incomplete: %s; %d/%d succeeded", reason, successes, len(slots))
	}
	return nil
}

func run(ctx context.Context) error {
	bench := benchmark{ctx: ctx}
	flag.StringVar(&bench.repo, "repo", "", "source repository")
	flag.StringVar(&bench.installer, "installer", "", "batch installer script")
	flag.StringVar(&bench.state, "state", "", "production registry")
	flag.StringVar(&bench.output, "output", "", "new benchmark output directory on APFS")
	flag.StringVar(&bench.readyTool, "ready-tool", "", "prebuilt artifact selector")
	flag.Parse()
	if bench.repo == "" || bench.installer == "" || bench.state == "" || bench.output == "" || bench.readyTool == "" {
		return fmt.Errorf("all flags are required")
	}
	root, err := os.ReadFile(filepath.Join(bench.state, "external-build-root"))
	if err != nil {
		return err
	}
	bench.root = strings.TrimSpace(string(root))
	if info, err := os.Stat(bench.root); err != nil || !info.IsDir() {
		return fmt.Errorf("external build root is unavailable")
	}
	sha, err := exec.Command("git", "-C", bench.repo, "rev-parse", "origin/main").Output()
	if err != nil {
		return err
	}
	bench.sha = strings.TrimSpace(string(sha))
	if err := os.Mkdir(bench.output, 0700); err != nil {
		return err
	}
	host, _ := os.Hostname()
	hardware, _ := exec.Command("sysctl", "hw.ncpu", "hw.memsize").Output()
	metadata, err := os.Create(filepath.Join(bench.output, "provenance.json"))
	if err != nil {
		return err
	}
	err = json.NewEncoder(metadata).Encode(map[string]any{
		"source_sha": bench.sha, "measurement_time_utc": time.Now().UTC(),
		"host": host, "hardware": strings.TrimSpace(string(hardware)),
		"client_location":         "cloud coordinator; provider and region unknown",
		"server_location":         "user-owned Jarvis; physical location unknown",
		"network":                 "SSH orchestration excluded from trial timing; provider unknown",
		"workload":                "fixed SHA Desktop incremental signed packaging after touching desktop/src/main.rs; two Cargo jobs per slot",
		"boundary":                "installer process launch through signed artifact publication, including pool wait; excludes installation",
		"samples_per_concurrency": 1, "memory_boundary": "one-second sum RSS of own process groups; shared pages may be counted repeatedly",
		"disk_boundary": "volume free-space delta; includes unrelated concurrent writes",
	})
	metadata.Close()
	if err != nil {
		return err
	}
	state := filepath.Join(bench.output, "state")
	if err := os.Mkdir(state, 0700); err != nil {
		return err
	}
	for _, name := range []string{"external-build-root", "lock-dir"} {
		data, err := os.ReadFile(filepath.Join(bench.state, name))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(state, name), data, 0600); err != nil {
			return err
		}
	}
	for slot := 1; slot <= 5; slot++ {
		if err := bench.trial([]int{slot}, true); err != nil {
			return err
		}
	}
	for count := 2; count <= 5; count++ {
		var slots []int
		for slot := 1; slot <= count; slot++ {
			slots = append(slots, slot)
		}
		if err := bench.trial(slots, false); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
