package builddispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fennec/internal/cpusched"
	"fennec/internal/tailnet"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Decision struct {
	At          time.Time        `json:"at"`
	Destination string           `json:"destination"`
	Reason      string           `json:"reason"`
	Cloud       *tailnet.Metrics `json:"cloud,omitempty"`
	Worker      *tailnet.Metrics `json:"worker,omitempty"`
	ExitCode    int              `json:"exit_code"`
	Failed      bool             `json:"failed"`
}

type runner struct {
	metrics func(context.Context, string, string) (*tailnet.Metrics, error)
	run     func(context.Context, []string) (int, error)
}

func pressured(metrics *tailnet.Metrics, worker bool) bool {
	if !valid(metrics) {
		return true
	}
	available := metrics.MemTotal - metrics.MemUsed
	cpu, load := 85.0, 1.0
	if worker {
		cpu, load = 70, 0.8
	}
	return available < 4<<30 || available < metrics.MemTotal/4 || metrics.CPUPercent >= cpu || metrics.Load1 >= float64(metrics.CPUCount)*load
}

func valid(metrics *tailnet.Metrics) bool {
	return metrics != nil && metrics.CPUCount > 0 && metrics.MemTotal > 0 && metrics.MemUsed <= metrics.MemTotal && metrics.CPUPercent >= 0 && !math.IsNaN(metrics.CPUPercent) && !math.IsInf(metrics.CPUPercent, 0) && metrics.Load1 >= 0 && !math.IsNaN(metrics.Load1) && !math.IsInf(metrics.Load1, 0)
}

func Command(ctx context.Context, home string, args []string, output, diagnostics io.Writer) (int, error) {
	executor := runner{metrics: tailnet.WorkloadMetrics, run: func(ctx context.Context, command []string) (int, error) {
		process := exec.CommandContext(ctx, command[0], command[1:]...)
		process.Stdin, process.Stdout, process.Stderr = os.Stdin, output, diagnostics
		err := process.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), nil
		}
		if err != nil {
			return 1, err
		}
		return 0, nil
	}}
	directory := filepath.Join(home, ".local", "state", "fennec")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return 1, err
	}
	file, err := os.OpenFile(filepath.Join(directory, "build-dispatch.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return 1, err
	}
	defer file.Close()
	return executor.command(ctx, home, args, io.MultiWriter(diagnostics, file))
}

func (executor runner) command(ctx context.Context, home string, args []string, diagnostics io.Writer) (code int, resultErr error) {
	flags := flag.NewFlagSet("build-exec", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	workerDir := flags.String("worker-dir", "", "absolute path to a prepared, clean worker checkout of the same commit")
	portable := flags.Bool("portable", false, "this command and its dependencies support the worker OS and architecture")
	if err := flags.Parse(args); err != nil {
		return 1, err
	}
	command := flags.Args()
	if len(command) == 0 {
		return 1, fmt.Errorf("usage: build-exec [--portable --worker-dir /absolute/checkout] -- command args...")
	}
	decision := Decision{At: time.Now(), Destination: "deferred"}
	defer func() {
		decision.ExitCode, decision.Failed = code, resultErr != nil || code != 0
		_ = json.NewEncoder(diagnostics).Encode(decision)
	}()
	cloud, err := executor.metrics(ctx, home, "")
	decision.Cloud = cloud
	if err != nil || !valid(cloud) {
		decision.Reason = "cloud_metrics_unavailable"
		return 1, fmt.Errorf("cannot safely schedule build: cloud metrics unavailable or incomplete")
	}
	if !pressured(cloud, false) {
		decision.Destination, decision.Reason = "cloud", "cloud_has_capacity"
		return executor.run(ctx, cpusched.Command(home, command))
	}
	alias := tailnet.PrimaryAlias(home)
	if alias == "" || !*portable || !filepath.IsAbs(*workerDir) || strings.ContainsAny(*workerDir, "\x00\n\r") {
		decision.Reason = "worker_not_prepared"
		return 1, fmt.Errorf("cloud is busy; prepare a clean checkout on the selected primary worker and supply --portable --worker-dir, or retry later")
	}
	worker, err := executor.metrics(ctx, home, alias)
	decision.Worker = worker
	if err != nil || pressured(worker, true) {
		decision.Reason = "worker_unavailable_or_busy"
		return 1, fmt.Errorf("cloud and primary worker lack confirmed capacity; retry later")
	}
	revision, err := cleanRevision(ctx)
	if err != nil {
		decision.Reason = "source_not_prepared"
		return 1, err
	}
	decision.Destination, decision.Reason = alias, "cloud_pressure"
	return executor.run(ctx, []string{"ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", alias, remoteCommand(*workerDir, revision, command)})
}

func cleanRevision(ctx context.Context) (string, error) {
	status, err := exec.CommandContext(ctx, "git", "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none").Output()
	if err != nil || len(status) != 0 {
		return "", fmt.Errorf("build dispatch requires a clean committed source snapshot, including relevant untracked files")
	}
	revision, err := exec.CommandContext(ctx, "git", "rev-parse", "HEAD").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(revision)), nil
}

func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func remoteCommand(directory, revision string, command []string) string {
	quoted := make([]string, len(command))
	for index, argument := range command {
		quoted[index] = quote(argument)
	}
	script := `set -eu
cd ` + quote(directory) + `
test "$(git rev-parse HEAD)" = ` + quote(revision) + `
test -z "$(git status --porcelain --untracked-files=normal --ignore-submodules=none)"
mkdir -p "$HOME/.cache/fennec"
lock="$HOME/.cache/fennec/build-dispatch.lock"
mkdir "$lock" || { echo 'Another dispatched build holds the worker; retry later' >&2; exit 75; }
trap 'rmdir "$lock"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
export CARGO_BUILD_JOBS="${CARGO_BUILD_JOBS:-2}"
if command -v go >/dev/null 2>&1; then
  saved_go_flags=$(go env GOFLAGS)
  export GOFLAGS="${GOFLAGS:-$saved_go_flags}"
  case " $GOFLAGS " in *' -p='*|*' -p '*) ;; *) export GOFLAGS="$GOFLAGS -p=2" ;; esac
fi
` + strings.Join(quoted, " ")
	return "sh -c " + quote(script)
}
