//go:build linux

package cpusched

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// buildGroup holds the compilers agents start. Sessions share one machine,
// so one group caps them together: at memory.max the kernel kills one
// compiler here, before a global OOM picks a browser or an agent. There is
// no memory.high: once the group's swap allowance is used, throttling at
// memory.high cannot reclaim and stalls every compiler in it indefinitely
// (measured: eight clippy-drivers at 0.04 CPU for minutes), which hangs an
// agent instead of failing its build. FEN-754: eight
// parallel clippy-driver processes (about 2 GiB each) took the 16 GiB cloud
// computer into eleven global OOM kills, ten of them Chrome.
const buildGroup = "build"

// buildWeight keeps agents' redraws ahead of compiles when CPUs are busy.
const buildWeight = "50"

// compilerOOMScore makes every confined compiler the first global OOM
// victim, ahead of Chrome's renderers (200/300) and agents (0).
const compilerOOMScore = "1000"

// compilers are the command names (/proc/<pid>/comm, at most 15 bytes) of
// build processes. A driver (cargo, go, make) is usually caught before it
// starts its workers, which are then born in the build group; workers that
// already exist are caught by their own names.
var compilers = map[string]bool{
	"cargo": true, "rustc": true, "clippy-driver": true, "rustdoc": true,
	"go": true, "compile": true, "link": true, "asm": true, "cgo": true, "vet": true,
	"make": true, "gmake": true, "ninja": true, "cmake": true,
	"cc": true, "gcc": true, "g++": true, "c++": true, "clang": true, "clang++": true,
	"cc1": true, "cc1plus": true, "lto1": true, "collect2": true, "as": true,
	"ld": true, "ld.bfd": true, "ld.gold": true, "ld.lld": true, "mold": true,
	"zig": true,
}

// BuildLimits are a machine's compile budget.
type BuildLimits struct {
	// CargoJobs and GoJobs are the default parallelism agents get.
	CargoJobs int `json:"cargo_jobs"`
	GoJobs    int `json:"go_jobs"`
	// Max and Swap are the build group's memory.max and memory.swap.max in
	// bytes.
	Max  int64 `json:"memory_max"`
	Swap int64 `json:"memory_swap_max"`
}

const (
	gib = int64(1) << 30
	mib = int64(1) << 20
	// rustcPeak is a heavy crate's rustc or clippy-driver peak (FEN-747
	// measured 1.9-2.1 GiB for Runta's largest); goPeak a Go compile's.
	rustcPeak = 2 * gib
	goPeak    = 512 * mib
)

// buildLimits sizes the budget: all compilers together may hold a quarter of
// RAM and a quarter of swap. Agents, Magpie and the browser already use 9-11
// GiB of the 16 GiB cloud computer (FEN-747), and a third of RAM let a
// contained build take available memory below 1 GiB. Default jobs fit that
// quarter at each compiler's peak (rounded to the nearest job) and never
// take more than half the CPUs; rustc and Go's compiler also use several
// threads each.
func buildLimits(cpus int, memory, swap int64) BuildLimits {
	budget := memory / 4
	jobs := func(peak int64) int {
		n := int((budget + peak/2) / peak)
		if half := cpus / 2; n > half {
			n = half
		}
		if n < 1 {
			n = 1
		}
		return n
	}
	return BuildLimits{CargoJobs: jobs(rustcPeak), GoJobs: jobs(goPeak), Max: budget, Swap: swap / 4}
}

// HostBuildLimits reads this machine's limits; the zero value when memory
// cannot be read.
func HostBuildLimits() BuildLimits {
	memory, swap := meminfo("/proc/meminfo")
	if memory <= 0 {
		return BuildLimits{}
	}
	return buildLimits(runtime.NumCPU(), memory, swap)
}

func meminfo(path string) (memory, swap int64) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		kib, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			memory = kib << 10
		case "SwapTotal:":
			swap = kib << 10
		}
	}
	return memory, swap
}

// buildEnv adds default compile parallelism to an agent's environment.
// Values the environment already sets win. GOFLAGS from the environment
// replaces the one in `go env -w`'s file, so that one is carried over.
func buildEnv(env []string, limits BuildLimits, goEnvFile string) []string {
	if limits.CargoJobs < 1 {
		return env
	}
	index := map[string]int{}
	for i, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok {
			index[k] = i
		}
	}
	if _, ok := index["CARGO_BUILD_JOBS"]; !ok {
		env = append(env, "CARGO_BUILD_JOBS="+strconv.Itoa(limits.CargoJobs))
	}
	flags := ""
	if i, ok := index["GOFLAGS"]; ok {
		flags = strings.TrimPrefix(env[i], "GOFLAGS=")
	} else {
		flags = goEnvValue(goEnvFile, "GOFLAGS")
	}
	for _, flag := range strings.Fields(flags) {
		if flag == "-p" || strings.HasPrefix(flag, "-p=") || flag == "--p" || strings.HasPrefix(flag, "--p=") {
			return env
		}
	}
	flags = strings.TrimSpace(flags + " -p=" + strconv.Itoa(limits.GoJobs))
	if i, ok := index["GOFLAGS"]; ok {
		env[i] = "GOFLAGS=" + flags
	} else {
		env = append(env, "GOFLAGS="+flags)
	}
	return env
}

// goEnvFile is where `go env -w` writes for this environment.
func goEnvFile(env []string) string {
	get := func(key string) string {
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, key+"="); ok {
				return v
			}
		}
		return ""
	}
	if file := get("GOENV"); file != "" {
		return file
	}
	if config := get("XDG_CONFIG_HOME"); config != "" {
		return filepath.Join(config, "go/env")
	}
	if home := get("HOME"); home != "" {
		return filepath.Join(home, ".config/go/env")
	}
	return ""
}

func goEnvValue(file, key string) string {
	if file == "" || file == "off" {
		return ""
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), key+"="); ok {
			return v
		}
	}
	return ""
}

// ensureBuildGroup creates the build group with the machine's limits. The
// memory controller is enabled below groupRoot only; groupRoot already holds
// no processes, as its cpu controller requires.
func ensureBuildGroup(limits BuildLimits) error {
	if err := groups(); err != nil {
		return err
	}
	if available, _ := os.ReadFile(groupRoot + "/cgroup.controllers"); strings.Contains(string(available), "memory") {
		if enabled, _ := os.ReadFile(groupRoot + "/cgroup.subtree_control"); !strings.Contains(string(enabled), "memory") {
			if err := os.WriteFile(groupRoot+"/cgroup.subtree_control", []byte("+memory"), 0644); err != nil {
				return err
			}
		}
	}
	dir := groupRoot + "/" + buildGroup
	if err := os.Mkdir(dir, 0755); err != nil && !os.IsExist(err) {
		return err
	}
	_ = os.WriteFile(dir+"/cpu.weight", []byte(buildWeight), 0644)
	if limits.Max <= 0 {
		return nil
	}
	// "max" also clears a memory.high an earlier version set.
	for name, value := range map[string]string{"memory.high": "max", "memory.max": strconv.FormatInt(limits.Max, 10), "memory.swap.max": strconv.FormatInt(limits.Swap, 10)} {
		if err := os.WriteFile(dir+"/"+name, []byte(value), 0644); err != nil {
			return err
		}
	}
	return nil
}

// containBuilds moves the compilers running in agent sessions into the
// build group and makes them the first OOM victims. It returns how many it
// moved. Only processes under workload are considered: services, the
// browser and the control plane are never touched.
func containBuilds() int {
	moved := 0
	target := groupRoot + "/" + buildGroup + "/cgroup.procs"
	_ = filepath.WalkDir(groupRoot+"/workload", func(path string, entry os.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return nil
		}
		procs, err := os.ReadFile(path + "/cgroup.procs")
		if err != nil {
			return nil
		}
		for _, pid := range strings.Fields(string(procs)) {
			comm, err := os.ReadFile("/proc/" + pid + "/comm")
			if err != nil || !compilers[strings.TrimSpace(string(comm))] {
				continue
			}
			// The score first: if the move fails (no group), the
			// compiler is still the first global OOM victim.
			_ = os.WriteFile("/proc/"+pid+"/oom_score_adj", []byte(compilerOOMScore), 0644)
			if os.WriteFile(target, []byte(pid), 0644) == nil {
				moved++
			}
		}
		return nil
	})
	return moved
}

// ContainBuilds keeps agents' compilers in the build group, checking every
// interval until ctx ends. One resident runs it: the session service.
func ContainBuilds(ctx context.Context, every time.Duration) {
	limits := HostBuildLimits()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for tick := 0; ; tick++ {
		// Idempotent; repeated in case the tree was rebuilt or the first
		// attempt raced another resident creating it.
		if tick%30 == 0 {
			_ = ensureBuildGroup(limits)
		}
		containBuilds()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
