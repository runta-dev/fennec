package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

type request struct {
	Thread   string    `json:"thread"`
	SHA      string    `json:"source_sha"`
	QueuedAt time.Time `json:"queued_at"`
}

type artifactRecord struct {
	Event     string    `json:"event"`
	SHA       string    `json:"source_sha"`
	Artifact  string    `json:"artifact"`
	ExitCode  int       `json:"exit_code"`
	Preempted bool      `json:"preempted"`
	Desktop   bool      `json:"desktop"`
	BuildID   string    `json:"build_id"`
	StartedAt time.Time `json:"started_at"`
	At        time.Time `json:"at"`
	Failure   string    `json:"failure_reason"`
}

// queueState is what the build log and request registry say about main.
type queueState struct {
	Waiting   []request
	Artifacts []artifactRecord
	// Failed counts finished, non-preempted failures per source SHA, so a
	// restarted controller does not rebuild a broken main head every minute.
	Failed     map[string]int
	LastFailed map[string]time.Time
}

// retryInfraAfter is how long a build that failed before it recorded a
// result (for example `git fetch` timing out on github.com:443, exit 128)
// waits before the controller tries the same main again. Such failures are
// transient and must not block main for the rest of the run (FEN-950).
const retryInfraAfter = time.Minute

// retryFailedAfter is how long one failed build of a SHA blocks a retry; a
// second failure blocks it until main moves (infrastructure failures such as
// a locked keychain get one automatic retry).
const retryFailedAfter = 10 * time.Minute

func (queue queueState) blocked(sha string, now time.Time) bool {
	count := queue.Failed[sha]
	return count >= 2 || (count == 1 && now.Sub(queue.LastFailed[sha]) < retryFailedAfter)
}

type attempt struct {
	ID             string
	SHA            string
	Started        time.Time
	Process        *exec.Cmd
	Output         *os.File
	PreemptFile    string
	Cancelled      bool
	Done           chan struct{}
	CompilingSince time.Time
}

type completion struct {
	Attempt *attempt
	Err     error
}

type controller struct {
	Repo, State             string
	Installer               string
	Slots                   int
	Estimate, Poll, Stagger time.Duration
	Threshold               float64
	IdleExit                time.Duration
	idleSince               time.Time
	active                  map[string]*attempt
	failed                  map[string]bool
	retryAt                 map[string]time.Time
	completed               chan completion
	lastStart               time.Time
}

var fullSHA = regexp.MustCompile(`^[a-f0-9]{40}$`)
var threadKey = regexp.MustCompile(`^FEN-[0-9]+$`)

func main() {
	var control controller
	flag.StringVar(&control.Repo, "repo", "", "fixed source repository")
	flag.StringVar(&control.State, "state", "", "internal build state directory")
	flag.StringVar(&control.Installer, "installer", "", "existing signing/install entry point; defaults to the repository script")
	flag.IntVar(&control.Slots, "slots", 1, "maximum active acceptance builds; also subject to the machine pool")
	flag.DurationVar(&control.Estimate, "estimate", 5*time.Minute, "expected build duration used for preemption")
	flag.DurationVar(&control.Poll, "poll", 15*time.Second, "request and main refresh interval")
	flag.DurationVar(&control.Stagger, "stagger", 15*time.Second, "minimum time between build starts")
	flag.Float64Var(&control.Threshold, "preempt-below", 0.30, "elapsed/estimated fraction below which a newer batch may preempt")
	flag.DurationVar(&control.IdleExit, "idle-exit", 0, "release build admission after this idle interval; zero keeps watching")
	flag.Parse()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := control.run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func (control *controller) event(kind string, fields map[string]any) error {
	fields["event"] = kind
	fields["at"] = time.Now().In(time.FixedZone("UTC+8", 8*60*60))
	fields["schema"] = 1
	output, err := os.OpenFile(filepath.Join(control.State, "batch-events.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer output.Close()
	if err := json.NewEncoder(output).Encode(fields); err != nil {
		return err
	}
	return output.Sync()
}

func (control *controller) git(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "git", append([]string{"-C", control.Repo}, args...)...)
	output, err := command.CombinedOutput()
	return strings.TrimSpace(string(output)), err
}

func (control *controller) ancestor(ctx context.Context, before, after string) (bool, error) {
	_, err := control.git(ctx, "merge-base", "--is-ancestor", before, after)
	if err == nil {
		return true, nil
	}
	var failed *exec.ExitError
	if errors.As(err, &failed) && failed.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func (control *controller) pending(ctx context.Context) (queueState, error) {
	queue := queueState{Failed: map[string]int{}, LastFailed: map[string]time.Time{}}
	var artifacts []artifactRecord
	file, err := os.Open(filepath.Join(control.State, "builds.jsonl"))
	if err != nil && !os.IsNotExist(err) {
		return queue, err
	}
	if err == nil {
		defer file.Close()
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 4096), 4*1024*1024)
		for scanner.Scan() {
			var record artifactRecord
			if json.Unmarshal(scanner.Bytes(), &record) != nil {
				continue
			}
			if record.Event == "start" {
				if build := control.active[record.SHA]; build != nil && build.ID == record.BuildID {
					build.CompilingSince = record.StartedAt
				}
			}
			if record.Event == "finish" && record.Desktop && !record.Preempted && (record.ExitCode != 0 || record.Failure != "") {
				queue.Failed[record.SHA]++
				if record.At.After(queue.LastFailed[record.SHA]) {
					queue.LastFailed[record.SHA] = record.At
				}
			}
			if (record.Event == "finish" || record.Event == "reuse") && record.ExitCode == 0 && record.Failure == "" && !record.Preempted && record.Desktop && fullSHA.MatchString(record.SHA) {
				mainAncestor, err := control.ancestor(ctx, record.SHA, "origin/main")
				if err != nil {
					return queue, err
				}
				if info, err := os.Stat(record.Artifact); mainAncestor && err == nil && info.IsDir() {
					artifacts = append(artifacts, record)
				}
			}
		}
		if err := scanner.Err(); err != nil {
			return queue, err
		}
	}
	queue.Artifacts = artifacts
	entries, err := os.ReadDir(filepath.Join(control.State, "requests"))
	if os.IsNotExist(err) {
		return queue, nil
	}
	if err != nil {
		return queue, err
	}
	var pending []request
	for _, file := range entries {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(control.State, "requests", file.Name()))
		if err != nil {
			return queue, err
		}
		var candidate request
		if json.Unmarshal(data, &candidate) != nil || !fullSHA.MatchString(candidate.SHA) || !threadKey.MatchString(candidate.Thread) {
			return queue, fmt.Errorf("invalid request %s", file.Name())
		}
		covered := false
		for _, artifact := range artifacts {
			contains, err := control.ancestor(ctx, candidate.SHA, artifact.SHA)
			if err != nil {
				return queue, err
			}
			if contains {
				covered = true
				break
			}
		}
		if !covered {
			pending = append(pending, candidate)
		}
	}
	sort.Slice(pending, func(before, after int) bool { return pending[before].QueuedAt.Before(pending[after].QueuedAt) })
	queue.Waiting = pending
	return queue, nil
}

// mainCovered reports whether a published artifact already contains sha.
func (control *controller) mainCovered(ctx context.Context, sha string, artifacts []artifactRecord) (bool, error) {
	for _, artifact := range artifacts {
		contains, err := control.ancestor(ctx, sha, artifact.SHA)
		if err != nil || contains {
			return contains, err
		}
	}
	return false, nil
}

func shouldPreempt(started, now time.Time, estimate time.Duration, threshold float64) bool {
	return estimate > 0 && now.Sub(started) >= 0 && float64(now.Sub(started))/float64(estimate) < threshold
}

func (control *controller) stop(build *attempt) error {
	if build.Cancelled {
		return nil
	}
	if err := os.WriteFile(build.PreemptFile, []byte("newer requested main batch\n"), 0600); err != nil {
		return err
	}
	build.Cancelled = true
	return terminate(build)
}

func terminate(build *attempt) error {
	select {
	case <-build.Done:
		return nil
	default:
	}
	err := syscall.Kill(-build.Process.Process.Pid, syscall.SIGTERM)
	go func() {
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-build.Done:
		case <-timer.C:
			_ = syscall.Kill(-build.Process.Process.Pid, syscall.SIGKILL)
		}
	}()
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

func (control *controller) launch(ctx context.Context, sha string, waiting []request) error {
	now := time.Now()
	identity := fmt.Sprintf("batch-%d-%s", now.UnixNano(), sha[:12])
	output, err := os.OpenFile(filepath.Join(control.State, "attempts", identity+".log"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	build := &attempt{ID: identity, SHA: sha, Started: now, Output: output, PreemptFile: filepath.Join(control.State, "attempts", identity+".preempted"), Done: make(chan struct{})}
	installer := control.Installer
	if installer == "" {
		installer = filepath.Join(control.Repo, "scripts", "dev-install-mac.sh")
	}
	command := exec.Command(installer, "--build-only", "--tag", "batch", sha)
	command.Dir = control.Repo
	command.Env = append(os.Environ(), "FENNEC_DEV_STATE_DIR="+control.State, "FENNEC_DEV_SOURCE_REPO="+control.Repo, "FENNEC_DEV_BUILD_ID="+identity, "FENNEC_DEV_PREEMPT_FILE="+build.PreemptFile, "FENNEC_BUILD_DESKTOP=1")
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Stdout, command.Stderr = output, output
	if err := command.Start(); err != nil {
		output.Close()
		return err
	}
	build.Process = command
	control.active[sha] = build
	control.lastStart = now
	go func() { err := command.Wait(); close(build.Done); control.completed <- completion{build, err} }()
	var threads []string
	for _, candidate := range waiting {
		contains, err := control.ancestor(ctx, candidate.SHA, sha)
		if err != nil {
			return err
		}
		if contains {
			threads = append(threads, candidate.Thread)
		}
	}
	return control.event("dispatched", map[string]any{"build_id": identity, "source_sha": sha, "covered_threads": threads, "estimate_ms": control.Estimate.Milliseconds()})
}

func (control *controller) tick(ctx context.Context) error {
	if output, err := control.git(ctx, "fetch", "--quiet", "origin", "main"); err != nil {
		// GitHub is flaky from Jarvis (FEN-950); the cloud computer also pushes
		// origin/main here over SSH, so keep going with the local ref.
		if recordErr := control.event("controller_error", map[string]any{"error": fmt.Sprintf("fetch main (continuing with local origin/main): %v %s", err, output)}); recordErr != nil {
			return recordErr
		}
	}
	sha, err := control.git(ctx, "rev-parse", "origin/main")
	if err != nil || !fullSHA.MatchString(sha) {
		return fmt.Errorf("cannot resolve main: %s", sha)
	}
	queue, err := control.pending(ctx)
	if err != nil {
		return err
	}
	waiting := queue.Waiting
	// Every push to main gets a package, not only registered requests:
	// push-to-installable is measured per push (FEN-829).
	covered, err := control.mainCovered(ctx, sha, queue.Artifacts)
	if err != nil {
		return err
	}
	blocked := control.failed[sha] || queue.blocked(sha, time.Now()) || time.Now().Before(control.retryAt[sha])
	mainBuilding := control.active[sha] != nil && !control.active[sha].Cancelled
	var threads []string
	needed := false
	waitingOnMain := 0
	for _, candidate := range waiting {
		threads = append(threads, candidate.Thread)
		contains, err := control.ancestor(ctx, candidate.SHA, sha)
		if err != nil {
			return err
		}
		if contains {
			waitingOnMain++
			alreadyBuilding := false
			for _, build := range control.active {
				if build.Cancelled {
					continue
				}
				covered, err := control.ancestor(ctx, candidate.SHA, build.SHA)
				if err != nil {
					return err
				}
				alreadyBuilding = alreadyBuilding || covered
			}
			needed = needed || !alreadyBuilding
		}
	}
	needed = needed || (!covered && !mainBuilding)
	// Off-main (e.g. rebased/unpublished) requests cannot be satisfied by
	// origin/main; do not let them block idle-exit forever (FEN-1044).
	if waitingOnMain == 0 && len(control.active) == 0 && (covered || blocked) {
		if control.idleSince.IsZero() {
			control.idleSince = time.Now()
		}
	} else {
		control.idleSince = time.Time{}
	}
	if err := control.event("queue", map[string]any{"waiting_threads": threads, "waiting_count": len(waiting), "active_builds": len(control.active), "main_sha": sha, "main_covered": covered, "main_blocked": blocked}); err != nil {
		return err
	}
	if !needed || blocked || control.active[sha] != nil {
		return nil
	}
	for _, build := range control.active {
		select {
		case <-build.Done:
			continue
		default:
		}
		if !build.Cancelled && (build.CompilingSince.IsZero() || shouldPreempt(build.CompilingSince, time.Now(), control.Estimate, control.Threshold)) {
			elapsed := int64(0)
			if !build.CompilingSince.IsZero() {
				elapsed = time.Since(build.CompilingSince).Milliseconds()
			}
			if err := control.stop(build); err != nil {
				return err
			}
			if err := control.event("preemption_requested", map[string]any{"build_id": build.ID, "source_sha": build.SHA, "replacement_sha": sha, "elapsed_ms": elapsed, "estimate_ms": control.Estimate.Milliseconds(), "threshold": control.Threshold}); err != nil {
				return err
			}
			return nil
		}
	}
	if len(control.active) < control.Slots && time.Since(control.lastStart) >= control.Stagger {
		return control.launch(ctx, sha, waiting)
	}
	return nil
}

func (control *controller) run(ctx context.Context) error {
	if control.Repo == "" || control.State == "" || control.Slots < 1 || control.Slots > 5 || control.Estimate <= 0 || control.Poll <= 0 || control.Stagger < 0 || control.Threshold < 0 || control.Threshold > 1 || control.IdleExit < 0 {
		return fmt.Errorf("invalid batch controller configuration")
	}
	if err := os.MkdirAll(filepath.Join(control.State, "attempts"), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(control.State, "batch-controller.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("another batch controller owns this state: %w", err)
	}
	control.active = map[string]*attempt{}
	control.failed = map[string]bool{}
	control.retryAt = map[string]time.Time{}
	control.completed = make(chan completion, control.Slots)
	defer func() {
		for _, build := range control.active {
			_ = terminate(build)
		}
		for range control.active {
			result := <-control.completed
			result.Attempt.Output.Close()
		}
	}()
	ticker := time.NewTicker(control.Poll)
	defer ticker.Stop()
	for {
		if err := control.tick(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if recordErr := control.event("controller_error", map[string]any{"error": err.Error()}); recordErr != nil {
				return recordErr
			}
		}
		if control.IdleExit > 0 && !control.idleSince.IsZero() && time.Since(control.idleSince) >= control.IdleExit {
			return control.event("idle_exit", map[string]any{"idle_ms": time.Since(control.idleSince).Milliseconds()})
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case result := <-control.completed:
			result.Attempt.Output.Close()
			delete(control.active, result.Attempt.SHA)
			infra := false
			if result.Err != nil && !result.Attempt.Cancelled {
				// Only a build that recorded its result (a compile or package
				// failure) blocks main; one that died before that (fetch,
				// checkout, lock) is retried after retryInfraAfter.
				if control.recorded(result.Attempt.ID) {
					control.failed[result.Attempt.SHA] = true
				} else {
					infra = true
					control.retryAt[result.Attempt.SHA] = time.Now().Add(retryInfraAfter)
				}
			}
			reason := ""
			if result.Err != nil {
				reason = result.Err.Error()
			}
			fields := map[string]any{"build_id": result.Attempt.ID, "source_sha": result.Attempt.SHA, "preempted": result.Attempt.Cancelled && result.Err != nil, "failure_reason": reason}
			if infra {
				fields["failure_kind"] = "infra"
				fields["retry_after_ms"] = retryInfraAfter.Milliseconds()
			}
			if err := control.event("completed", fields); err != nil {
				return err
			}
		case <-ticker.C:
		}
	}
}

// recorded reports whether builds.jsonl has a finish record for buildID, that
// is, the build got far enough to record a compile or package result.
func (control *controller) recorded(buildID string) bool {
	file, err := os.Open(filepath.Join(control.State, "builds.jsonl"))
	if err != nil {
		return false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if !strings.Contains(string(line), buildID) {
			continue
		}
		var record artifactRecord
		if json.Unmarshal(line, &record) == nil && record.Event == "finish" && record.BuildID == buildID {
			return true
		}
	}
	return false
}
