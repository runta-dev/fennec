//go:build linux

package cpusched

import (
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Contained compilers together never get more than a quarter of RAM, and the
// default job counts fit that cap at each compiler's peak, rounded to the
// nearest job, without exceeding half the CPUs.
func TestPropertyBuildLimitsCapCompilersAtAQuarterOfRAM(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		cpus := 1 + r.Intn(128)
		memory := gib + r.Int63n(1024*gib)
		swap := r.Int63n(64 * gib)
		limits := buildLimits(cpus, memory, swap)
		if limits.Max > memory/4 || limits.Max < memory/4-1 {
			t.Fatalf("%d CPUs, %d MiB: compilers may hold %d MiB, want a quarter", cpus, memory/mib, limits.Max/mib)
		}
		if limits.Swap > swap/4 {
			t.Fatalf("swap cap %d of %d", limits.Swap, swap)
		}
		for _, job := range []struct {
			n    int
			peak int64
		}{{limits.CargoJobs, rustcPeak}, {limits.GoJobs, goPeak}} {
			if job.n < 1 || job.n > max(1, cpus/2) || job.n > 1 && int64(job.n)*job.peak > limits.Max+job.peak/2 {
				t.Fatalf("%d CPUs, %d MiB: %d jobs at %d MiB peak against a %d MiB cap", cpus, memory/mib, job.n, job.peak/mib, limits.Max/mib)
			}
		}
	})
}

// Configuring the build group never leaves a memory.high throttle on it,
// whatever an earlier deployment wrote, and caps it only at memory.max.
func TestPropertyBuildGroupHasNoMemoryHighThrottle(t *testing.T) {
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		root := t.TempDir()
		saved := groupRoot
		groupRoot = root
		defer func() { groupRoot = saved }()
		if err := os.WriteFile(root+"/cgroup.controllers", []byte("cpuset cpu io memory pids\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if r.Intn(3) > 0 {
			if err := os.MkdirAll(root+"/build", 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(root+"/build/memory.high", []byte(proptest.Pick(r, "max", strconv.FormatInt(r.Int63n(64*gib), 10))), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		limits := buildLimits(1+r.Intn(64), gib+r.Int63n(256*gib), r.Int63n(16*gib))
		for range 1 + r.Intn(2) {
			if err := ensureBuildGroup(limits); err != nil {
				t.Fatal(err)
			}
		}
		for file, want := range map[string]string{
			"build/memory.high":     "max",
			"build/memory.max":      strconv.FormatInt(limits.Max, 10),
			"build/memory.swap.max": strconv.FormatInt(limits.Swap, 10),
		} {
			if data, _ := os.ReadFile(filepath.Join(root, file)); string(data) != want {
				t.Fatalf("%s = %q, want %q for %+v", file, data, want, limits)
			}
		}
	})
}

// An agent's environment always ends up with exactly one Cargo job count and
// one Go -p flag in effect, keeping any value it or `go env -w` already
// chose and every other variable unchanged.
func TestPropertyBuildEnvCapsCompileParallelismOnce(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		limits := buildLimits(1+r.Intn(64), gib+r.Int63n(256*gib), 0)
		var env []string
		for i := range r.Intn(4) {
			env = append(env, "VAR"+strconv.Itoa(i)+"="+proptest.Word(r, 8))
		}
		cargo := ""
		if r.Intn(2) == 0 {
			cargo = strconv.Itoa(1 + r.Intn(16))
			env = append(env, "CARGO_BUILD_JOBS="+cargo)
		}
		flags := proptest.Pick(r, "", "-mod=mod", "-p=3", "-trimpath -p 5", "--p=7", "-race")
		inEnv := r.Intn(2) == 0
		if inEnv {
			env = append(env, "GOFLAGS="+flags)
		}
		file := filepath.Join(t.TempDir(), "env")
		fileFlags := proptest.Pick(r, "", "-buildvcs=false", "-p=9")
		if err := os.WriteFile(file, []byte("GOFLAGS="+fileFlags+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.Shuffle(len(env), func(i, j int) { env[i], env[j] = env[j], env[i] })
		original := append([]string{}, env...)
		got := buildEnv(env, limits, file)
		values := map[string][]string{}
		for _, kv := range got {
			k, v, _ := strings.Cut(kv, "=")
			values[k] = append(values[k], v)
		}
		for _, kv := range original {
			if k, _, _ := strings.Cut(kv, "="); k != "GOFLAGS" && !slices.Contains(got, kv) {
				t.Fatalf("%q lost from %v", kv, got)
			}
		}
		wantCargo := cargo
		if wantCargo == "" {
			wantCargo = strconv.Itoa(limits.CargoJobs)
		}
		if len(values["CARGO_BUILD_JOBS"]) != 1 || values["CARGO_BUILD_JOBS"][0] != wantCargo {
			t.Fatalf("CARGO_BUILD_JOBS %v, want %s", values["CARGO_BUILD_JOBS"], wantCargo)
		}
		base := fileFlags
		if inEnv {
			base = flags
		}
		if len(values["GOFLAGS"]) > 1 {
			t.Fatalf("GOFLAGS set twice: %v", got)
		}
		goflags := fileFlags
		if len(values["GOFLAGS"]) == 1 {
			goflags = values["GOFLAGS"][0]
		}
		p := 0
		for _, flag := range strings.Fields(goflags) {
			if flag == "-p" || flag == "--p" || strings.HasPrefix(flag, "-p=") || strings.HasPrefix(flag, "--p=") {
				p++
			}
		}
		if p != 1 || !strings.HasPrefix(goflags, base) {
			t.Fatalf("GOFLAGS %q from %q (env=%v): want them kept with one -p", goflags, base, inEnv)
		}
	})
}
