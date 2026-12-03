package builddispatch

import (
	"bytes"
	"context"
	"errors"
	"fennec/internal/tailnet"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func source(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	for _, args := range [][]string{{"init", directory}, {"-C", directory, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "fixture"}} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("fixture: %s: %v", output, err)
		}
	}
	t.Chdir(directory)
	return directory
}

func TestDispatchUnderPressure(t *testing.T) {
	source(t)
	home := t.TempDir()
	config := filepath.Join(home, ".config", "fennec")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "tailnet-computers.json"), []byte(`[{"alias":"jarvis","primary":true}]`), 0600); err != nil {
		t.Fatal(err)
	}
	healthy := &tailnet.Metrics{CPUCount: 8, MemTotal: 16 << 30, MemUsed: 6 << 30, CPUPercent: 20, Load1: 1}
	lowMemory := &tailnet.Metrics{CPUCount: 8, MemTotal: 16 << 30, MemUsed: 13 << 30}
	highCPU := &tailnet.Metrics{CPUCount: 8, MemTotal: 16 << 30, MemUsed: 6 << 30, CPUPercent: 95}
	highLoad := &tailnet.Metrics{CPUCount: 8, MemTotal: 16 << 30, MemUsed: 6 << 30, Load1: 12}
	for _, test := range []struct {
		name                  string
		cloud, worker         *tailnet.Metrics
		portable, workerError bool
		want                  string
	}{
		{"healthy stays local", healthy, healthy, true, false, "cloud"},
		{"low memory offloads", lowMemory, healthy, true, false, "jarvis"},
		{"CPU pressure offloads", highCPU, healthy, true, false, "jarvis"},
		{"load pressure offloads", highLoad, healthy, true, false, "jarvis"},
		{"busy worker defers", lowMemory, highCPU, true, false, "deferred"},
		{"offline worker defers", lowMemory, nil, true, true, "deferred"},
		{"Linux only defers", lowMemory, healthy, false, false, "deferred"},
		{"unknown cloud defers", nil, healthy, true, false, "deferred"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var launched []string
			probes := 0
			executor := runner{metrics: func(_ context.Context, _, alias string) (*tailnet.Metrics, error) {
				if alias == "" {
					return test.cloud, nil
				}
				probes++
				if alias != "jarvis" {
					t.Fatalf("unselected host: %s", alias)
				}
				if test.workerError {
					return nil, errors.New("offline")
				}
				return test.worker, nil
			}, run: func(_ context.Context, command []string) (int, error) { launched = command; return 23, nil }}
			args := []string{"--worker-dir", "/prepared/repo"}
			if test.portable {
				args = append(args, "--portable")
			}
			args = append(args, "--", "go", "test", "-race", "./...")
			var output bytes.Buffer
			code, err := executor.command(context.Background(), home, args, &output)
			if !strings.Contains(output.String(), `"destination":"`+test.want+`"`) {
				t.Fatal(output.String())
			}
			if test.want == "deferred" {
				if err == nil || len(launched) != 0 {
					t.Fatalf("unsafe launch: %v %v", launched, err)
				}
			} else {
				if code != 23 || err != nil {
					t.Fatalf("exit code lost: %d %v", code, err)
				}
				if test.want == "jarvis" && (launched[0] != "ssh" || launched[6] != "jarvis") {
					t.Fatal(launched)
				}
				if test.want == "cloud" && (launched[0] != "go" || probes != 0) {
					t.Fatal(launched, probes)
				}
			}
		})
	}
}

func TestRemoteSnapshotLockAndQuoting(t *testing.T) {
	directory := source(t)
	revision, err := cleanRevision(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	run := func(rev string, command []string) (string, error) {
		process := exec.Command("sh", "-c", remoteCommand(directory, rev, command))
		process.Env = append(os.Environ(), "HOME="+home)
		output, err := process.CombinedOutput()
		return string(output), err
	}
	argument := "literal ' quote $(touch should-not-exist); `false`"
	output, err := run(revision, []string{"printf", "%s", argument})
	if err != nil || output != argument {
		t.Fatalf("%q %v", output, err)
	}
	if _, err := os.Stat("should-not-exist"); !os.IsNotExist(err) {
		t.Fatal("shell expansion executed")
	}
	if _, err := run("incorrect", []string{"touch", "wrong-revision"}); err == nil {
		t.Fatal("wrong revision accepted")
	}
	lock := filepath.Join(home, ".cache", "fennec", "build-dispatch.lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := run(revision, []string{"touch", "busy-worker"}); err == nil {
		t.Fatal("busy worker accepted")
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if _, err := run(revision, []string{"sh", "-c", "exit 27"}); err == nil {
		t.Fatal("failure swallowed")
	}
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatal("lock retained")
	}
	if err := os.WriteFile("untracked", []byte("work"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanRevision(context.Background()); err == nil {
		t.Fatal("dirty source accepted")
	}
	if _, err := run(revision, []string{"touch", "dirty-worker"}); err == nil {
		t.Fatal("dirty worker accepted")
	}
}

func TestSimulatedPressureExecutesOnWorkerCheckout(t *testing.T) {
	cloudDirectory := source(t)
	workerDirectory := filepath.Join(t.TempDir(), "worker")
	if output, err := exec.Command("git", "clone", "--quiet", cloudDirectory, workerDirectory).CombinedOutput(); err != nil {
		t.Fatalf("worker snapshot: %s %v", output, err)
	}
	home := t.TempDir()
	config := filepath.Join(home, ".config", "fennec")
	if err := os.MkdirAll(config, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "tailnet-computers.json"), []byte(`[{"alias":"isolated-worker","primary":true}]`), 0600); err != nil {
		t.Fatal(err)
	}
	var processOutput bytes.Buffer
	executor := runner{metrics: func(_ context.Context, _, alias string) (*tailnet.Metrics, error) {
		used := uint64(6 << 30)
		if alias == "" {
			used = 15 << 30
		}
		return &tailnet.Metrics{CPUCount: 8, MemTotal: 16 << 30, MemUsed: used}, nil
	}, run: func(ctx context.Context, command []string) (int, error) {
		if len(command) != 8 || command[0] != "ssh" || command[6] != "isolated-worker" {
			t.Fatalf("not sent to worker: %v", command)
		}
		process := exec.CommandContext(ctx, "sh", "-c", command[7])
		process.Env = append(os.Environ(), "HOME="+home)
		process.Stdout, process.Stderr = &processOutput, &processOutput
		return 0, process.Run()
	}}
	var decisions bytes.Buffer
	code, err := executor.command(context.Background(), home, []string{"--portable", "--worker-dir", workerDirectory, "--", "sh", "-c", "pwd; printf dispatched > executed-on-worker"}, &decisions)
	if err != nil || code != 0 {
		t.Fatalf("%d %v %s", code, err, processOutput.String())
	}
	if !strings.Contains(processOutput.String(), workerDirectory) {
		t.Fatal(processOutput.String())
	}
	if _, err := os.Stat(filepath.Join(workerDirectory, "executed-on-worker")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cloudDirectory, "executed-on-worker")); !os.IsNotExist(err) {
		t.Fatal("command ran on cloud")
	}
	t.Logf("simulated cloud available=1GiB; destination=isolated-worker; executed in worker checkout; no cloud execution; %s", decisions.String())
}

func TestNoPrimaryNeverUsesThisMac(t *testing.T) {
	probes := 0
	executor := runner{metrics: func(_ context.Context, _, alias string) (*tailnet.Metrics, error) {
		probes++
		if alias != "" {
			t.Fatalf("unexpected host probe: %s", alias)
		}
		return &tailnet.Metrics{CPUCount: 8, MemTotal: 16 << 30, MemUsed: 15 << 30}, nil
	}, run: func(context.Context, []string) (int, error) { t.Fatal("unexpected execution"); return 0, nil }}
	var output bytes.Buffer
	code, err := executor.command(context.Background(), t.TempDir(), []string{"--portable", "--worker-dir", "/prepared", "--", "go", "test", "./..."}, &output)
	if code == 0 || err == nil || probes != 1 {
		t.Fatalf("code=%d err=%v probes=%d", code, err, probes)
	}
}
