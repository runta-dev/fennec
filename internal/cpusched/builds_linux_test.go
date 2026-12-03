//go:build linux

package cpusched

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestBuildLimits: the cloud computer (8 CPUs, 16,002 MiB, 4 GiB swap) gets
// two Cargo jobs, four Go jobs, and compilers capped together at a quarter
// of RAM.
func TestBuildLimits(t *testing.T) {
	cloud := buildLimits(8, 16002*mib, 4*gib)
	if cloud.CargoJobs != 2 || cloud.GoJobs != 4 {
		t.Fatalf("jobs %+v", cloud)
	}
	if cloud.Max != 16002*mib/4 || cloud.Swap != gib {
		t.Fatalf("memory %+v", cloud)
	}
	for _, c := range []struct {
		cpus         int
		memory       int64
		cargo, goJob int
	}{
		{2, 4 * gib, 1, 1},    // never below one job
		{8, 64 * gib, 4, 4},   // half the CPUs at most
		{32, 64 * gib, 8, 16}, // a quarter of RAM at each compiler's peak
	} {
		got := buildLimits(c.cpus, c.memory, 0)
		if got.CargoJobs != c.cargo || got.GoJobs != c.goJob || got.Swap != 0 {
			t.Errorf("%d CPUs, %d GiB: %+v", c.cpus, c.memory/gib, got)
		}
	}
}

func TestMeminfo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meminfo")
	os.WriteFile(path, []byte("MemTotal:       16386720 kB\nMemFree:  1 kB\nSwapTotal:       4194300 kB\n"), 0644)
	memory, swap := meminfo(path)
	if memory != 16386720<<10 || swap != 4194300<<10 {
		t.Fatalf("%d %d", memory, swap)
	}
}

func envValue(env []string, key string) (string, int) {
	value, n := "", 0
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			value, n = v, n+1
		}
	}
	return value, n
}

// TestBuildEnv: agents get default parallelism; anything they set wins, and
// GOFLAGS written with `go env -w` is kept rather than shadowed.
func TestBuildEnv(t *testing.T) {
	limits := BuildLimits{CargoJobs: 2, GoJobs: 4}
	goEnv := filepath.Join(t.TempDir(), "env")
	for _, c := range []struct {
		name, file    string
		env           []string
		cargo, goflag string
	}{
		{"defaults", "", []string{"HOME=/root"}, "2", "-p=4"},
		{"explicit jobs", "", []string{"CARGO_BUILD_JOBS=8", "GOFLAGS=-p=1"}, "8", "-p=1"},
		{"other go flags", "", []string{"GOFLAGS=-mod=mod -tags=x"}, "2", "-mod=mod -tags=x -p=4"},
		{"go env file", "GOFLAGS=-mod=vendor\nGOPROXY=direct\n", nil, "2", "-mod=vendor -p=4"},
		{"go env file with -p", "GOFLAGS=-p=6\n", nil, "2", ""},
	} {
		os.WriteFile(goEnv, []byte(c.file), 0644)
		got := buildEnv(append([]string(nil), c.env...), limits, goEnv)
		if v, n := envValue(got, "CARGO_BUILD_JOBS"); v != c.cargo || n != 1 {
			t.Errorf("%s: CARGO_BUILD_JOBS %q ×%d", c.name, v, n)
		}
		if v, n := envValue(got, "GOFLAGS"); v != c.goflag || n > 1 {
			t.Errorf("%s: GOFLAGS %q ×%d", c.name, v, n)
		}
	}
	if got := buildEnv([]string{"A=1"}, BuildLimits{}, ""); len(got) != 1 {
		t.Fatalf("unknown limits change nothing: %q", got)
	}
	for env, want := range map[string]string{
		"GOENV=/x/env":       "/x/env",
		"XDG_CONFIG_HOME=/c": "/c/go/env",
		"HOME=/h":            "/h/.config/go/env",
	} {
		if got := goEnvFile([]string{env}); got != want {
			t.Errorf("%s: %q", env, got)
		}
	}
}

// TestEnsureBuildGroup writes the limits into a stand-in tree and enables
// memory below the root only when the root has it.
func TestEnsureBuildGroup(t *testing.T) {
	root := t.TempDir()
	saved := groupRoot
	groupRoot = root
	defer func() { groupRoot = saved }()
	os.WriteFile(root+"/cgroup.controllers", []byte("cpuset cpu io memory pids\n"), 0644)
	limits := buildLimits(8, 16002*mib, 4*gib)
	os.MkdirAll(root+"/build", 0755)
	os.WriteFile(root+"/build/memory.high", []byte("4194996224"), 0644) // set by the first deployment
	if err := ensureBuildGroup(limits); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{
		"cgroup.subtree_control": "+memory",
		"build/memory.high":      "max",
		"build/memory.max":       strconv.FormatInt(limits.Max, 10),
		"build/memory.swap.max":  strconv.FormatInt(limits.Swap, 10),
		"build/cpu.weight":       buildWeight,
		"workload/cpu.weight":    "100",
	} {
		if data, _ := os.ReadFile(filepath.Join(root, file)); string(data) != want {
			t.Errorf("%s: %q, want %q", file, data, want)
		}
	}
}

// TestContainBuilds runs real processes named like a compiler and an agent
// in a stand-in workload tree: only the compiler moves to the build group
// and becomes the first OOM victim.
func TestContainBuilds(t *testing.T) {
	root := t.TempDir()
	saved := groupRoot
	groupRoot = root
	defer func() { groupRoot = saved }()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no sleep")
	}
	bin := t.TempDir()
	start := func(name string) *exec.Cmd {
		link := filepath.Join(bin, name)
		if err := os.Symlink(sleep, link); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(link, "30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		return cmd
	}
	compiler, agent := start("clippy-driver"), start("claude")
	score := func(cmd *exec.Cmd) string {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(cmd.Process.Pid) + "/oom_score_adj")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	agentScore := score(agent)
	for _, g := range []string{"workload/seal-holder", sharedGroup, "build"} {
		os.MkdirAll(root+"/"+g, 0755)
	}
	os.WriteFile(root+"/workload/seal-holder/cgroup.procs", []byte(strconv.Itoa(agent.Process.Pid)+"\n"+strconv.Itoa(compiler.Process.Pid)+"\n"), 0644)
	os.WriteFile(root+"/build/cgroup.procs", nil, 0644)
	if moved := containBuilds(); moved != 1 {
		t.Fatalf("moved %d", moved)
	}
	if data, _ := os.ReadFile(root + "/build/cgroup.procs"); string(data) != strconv.Itoa(compiler.Process.Pid) {
		t.Fatalf("build group procs %q", data)
	}
	if score(compiler) != compilerOOMScore {
		t.Fatalf("compiler oom_score_adj %s", score(compiler))
	}
	if got := score(agent); got != agentScore {
		t.Fatalf("agent oom_score_adj changed from %s to %s", agentScore, got)
	}
}
