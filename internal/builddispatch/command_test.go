package builddispatch

import (
	"bytes"
	"context"
	"errors"
	"fennec/internal/localssh"
	"fennec/internal/placement"
	"fennec/internal/tailnet"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const gib = uint64(1) << 30

// fakeSSH stands in for ssh: each worker alias is a directory under
// $FAKE_WORKERS used as that worker's home. A worker with an "offline" file
// refuses the connection like an unreachable host (exit 255).
const fakeSSH = `#!/bin/sh
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-p|-l) shift 2 ;;
    -*) shift ;;
    *) break ;;
  esac
done
alias=$1; shift
root="$FAKE_WORKERS/$alias"
mkdir -p "$root"
if [ -f "$root/offline" ]; then echo "ssh: connect to host $alias: Connection timed out" >&2; exit 255; fi
echo "$alias" >> "$FAKE_WORKERS/connections"
cd "$root" && HOME="$root" exec sh -c "$*"
`

type simulation struct {
	t       *testing.T
	home    string
	workers string
	cloud   string
	mu      sync.Mutex
	metrics map[string]*tailnet.Metrics
	clock   time.Time
	sleeps  int
	// onSleep changes the simulated load while build-exec waits.
	onSleep func(s *simulation)
}

func mac(cpu, load float64, usedGiB uint64) *tailnet.Metrics {
	return &tailnet.Metrics{Name: "Mac mini", OSName: "macOS", CPUCount: 14, CPUPercent: cpu, Load1: load, MemTotal: 64 * gib, MemUsed: usedGiB * gib, DiskTotal: 500 * gib, DiskUsed: 200 * gib}
}

func linux(cpu, load float64, usedGiB uint64) *tailnet.Metrics {
	return &tailnet.Metrics{Name: "Build box", OSName: "Ubuntu", CPUCount: 16, CPUPercent: cpu, Load1: load, MemTotal: 32 * gib, MemUsed: usedGiB * gib, DiskTotal: 500 * gib, DiskUsed: 100 * gib}
}

func cloudAt(usedGiB uint64) *tailnet.Metrics {
	return &tailnet.Metrics{Name: "cloud", OSName: "Ubuntu", CPUCount: 8, CPUPercent: 40, Load1: 3, MemTotal: 16 * gib, MemUsed: usedGiB * gib}
}

var (
	idle    = map[string]*tailnet.Metrics{"mini": mac(10, 2, 20), "box": linux(10, 2, 8)}
	tight   = cloudAt(14)
	roomy   = cloudAt(6)
	busyMac = mac(95, 16, 60)
	busyBox = linux(95, 17, 30)
)

// newSimulation is one user with three worker computers: a Mac mini, a
// Linux build box and a laptop, and a cloud checkout with a commit, an
// uncommitted edit and an untracked file.
func newSimulation(t *testing.T) *simulation {
	t.Helper()
	root := t.TempDir()
	s := &simulation{t: t, home: filepath.Join(root, "home"), workers: filepath.Join(root, "workers"), cloud: filepath.Join(root, "cloud", "repo"), metrics: map[string]*tailnet.Metrics{}, clock: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)}
	for _, dir := range []string{filepath.Join(s.home, ".config", "fennec"), s.workers, s.cloud} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	list := `[{"id":"n1","name":"Mac mini","alias":"mini","primary":true},{"id":"n2","name":"Build box","alias":"box"},{"id":"n3","name":"Laptop","alias":"laptop"}]`
	if err := os.WriteFile(filepath.Join(s.home, ".config", "fennec", "tailnet-computers.json"), []byte(list), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ssh"), []byte(fakeSSH), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_WORKERS", s.workers)
	for _, args := range [][]string{{"init", "-q"}, {"config", "user.name", "Fixture"}, {"config", "user.email", "fixture@example.invalid"}} {
		s.git(args...)
	}
	os.MkdirAll(filepath.Join(s.cloud, "pkg"), 0700)
	os.WriteFile(filepath.Join(s.cloud, "pkg", "tracked.txt"), []byte("committed\n"), 0600)
	s.git("add", "-A")
	s.git("commit", "-q", "-m", "fixture")
	os.WriteFile(filepath.Join(s.cloud, "pkg", "tracked.txt"), []byte("edited\n"), 0600)
	os.WriteFile(filepath.Join(s.cloud, "pkg", "untracked.txt"), []byte("new\n"), 0600)
	t.Chdir(filepath.Join(s.cloud, "pkg"))
	return s
}

func (s *simulation) git(args ...string) {
	s.t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", s.cloud}, args...)...).CombinedOutput(); err != nil {
		s.t.Fatalf("git %v: %s", args, out)
	}
}

func (s *simulation) set(alias string, m *tailnet.Metrics) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.metrics[alias] = m
}

func (s *simulation) offline(alias string) {
	os.MkdirAll(filepath.Join(s.workers, alias), 0700)
	os.WriteFile(filepath.Join(s.workers, alias, "offline"), nil, 0600)
}

func (s *simulation) runner() runner {
	return runner{
		sample: func(_ context.Context, _, alias string) (*tailnet.Metrics, error) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if m, ok := s.metrics[alias]; ok && m != nil {
				copy := *m
				return &copy, nil
			}
			return nil, errors.New("unreachable")
		},
		ssh:   []string{filepath.Join(filepath.Dir(s.workers), "ssh")},
		local: runLocal,
		sleep: func(_ context.Context, d time.Duration) error {
			s.mu.Lock()
			s.clock = s.clock.Add(d)
			s.sleeps++
			s.mu.Unlock()
			if s.onSleep != nil {
				s.onSleep(s)
			}
			return nil
		},
		now: func() time.Time {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.clock
		},
		session: "sess1",
		poll:    30 * time.Second,
		cloudOS: placement.PlatformLinux,
	}
}

// run is one build-exec. The payload records where it ran by appending the
// worker's $HOME (or the cloud home) to a shared count file, so a command
// that ran twice shows up twice.
func (s *simulation) run(args ...string) (int, error, string, placement.Record) {
	s.t.Helper()
	count := filepath.Join(filepath.Dir(s.workers), "ran")
	payload := fmt.Sprintf(`echo "$(pwd)" >> %q; cat tracked.txt untracked.txt; exit ${EXIT:-0}`, count)
	var out, errOut bytes.Buffer
	code, err := s.runner().command(context.Background(), s.home, append(args, "--", "sh", "-c", payload), &out, &errOut)
	records, _ := placement.Read(s.home, time.Time{})
	if len(records) == 0 {
		s.t.Fatalf("no record: %s", errOut.String())
	}
	return code, err, out.String() + errOut.String(), records[len(records)-1]
}

func (s *simulation) ran() []string {
	data, _ := os.ReadFile(filepath.Join(filepath.Dir(s.workers), "ran"))
	return strings.Fields(string(data))
}

func TestCloudWithRoomRunsHere(t *testing.T) {
	s := newSimulation(t)
	s.set("", roomy)
	s.set("mini", idle["mini"])
	code, err, out, record := s.run("--platform", "any")
	if code != 0 || err != nil || record.Destination != placement.Cloud || record.Reason != placement.ReasonCloudHasRoom {
		t.Fatalf("%d %v %+v %s", code, err, record, out)
	}
	if ran := s.ran(); len(ran) != 1 || !strings.HasPrefix(ran[0], s.cloud) {
		t.Fatalf("ran %v", ran)
	}
}

func TestTightCloudOffloadsWithTheWorkingTree(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("mini", idle["mini"])
	s.set("box", idle["box"])
	code, err, out, record := s.run("--platform", "any")
	if code != 0 || err != nil {
		t.Fatalf("%d %v %s", code, err, out)
	}
	if record.Destination != "box" || record.Reason != placement.ReasonCloudBusy || !record.Started {
		t.Fatalf("%+v", record)
	}
	ran := s.ran()
	if len(ran) != 1 || !strings.HasPrefix(ran[0], filepath.Join(s.workers, "box", ".cache", "fennec", "build")) || !strings.HasSuffix(ran[0], "/src-0/pkg") {
		t.Fatalf("ran %v", ran)
	}
	if !strings.Contains(out, "edited\nnew\n") {
		t.Fatalf("uncommitted and untracked files not synced: %s", out)
	}
	if strings.Contains(out, "fennec-build-started") {
		t.Fatal("start marker leaked into the output")
	}
	if status, _ := exec.Command("git", "-C", s.cloud, "status", "--porcelain").Output(); string(status) != " M pkg/tracked.txt\n?? pkg/untracked.txt\n" {
		t.Fatalf("caller's index or files changed: %q", status)
	}
	// The second run reuses the warm checkout and sends only the new change.
	os.WriteFile("tracked.txt", []byte("edited again\n"), 0600)
	_, _, out, _ = s.run("--platform", "any")
	if !strings.Contains(out, "edited again") {
		t.Fatal(out)
	}
}

func TestLinuxOnlyCommandSkipsMacWorkers(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("mini", idle["mini"])
	s.set("box", busyBox)
	code, err, _, record := s.run()
	if code != ExitDeferred || err == nil || record.Destination != placement.Deferred || len(s.ran()) != 0 {
		t.Fatalf("%d %v %+v", code, err, record)
	}
}

func TestBusyWorkersDeferUntilOneHasRoom(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("mini", busyMac)
	s.set("box", busyBox)
	s.onSleep = func(s *simulation) {
		if s.sleeps == 2 {
			s.set("mini", idle["mini"])
		}
	}
	code, err, out, record := s.run("--platform", "any")
	if code != 0 || err != nil || record.Destination != "mini" || record.WaitedMS != 60000 {
		t.Fatalf("%d %v %+v %s", code, err, record, out)
	}
	if !strings.Contains(out, "waiting for room") || len(s.ran()) != 1 {
		t.Fatal(out)
	}
}

func TestBusyWorkersDeferAndNothingRuns(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("mini", busyMac)
	s.set("box", busyBox)
	code, err, _, record := s.run("--platform", "any", "--wait", "2m")
	if code != ExitDeferred || err == nil || record.Destination != placement.Deferred || record.Started || len(s.ran()) != 0 {
		t.Fatalf("%d %v %+v", code, err, record)
	}
	if s.sleeps != 4 {
		t.Fatalf("polled %d times in 2 minutes", s.sleeps)
	}
}

func TestOfflineWorkersFallBackToCloud(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.offline("mini")
	s.offline("box")
	code, err, _, record := s.run("--platform", "any")
	if code != 0 || err != nil || record.Destination != placement.Cloud || record.Reason != placement.ReasonNoWorker {
		t.Fatalf("%d %v %+v", code, err, record)
	}
	if ran := s.ran(); len(ran) != 1 || !strings.HasPrefix(ran[0], s.cloud) {
		t.Fatalf("ran %v", ran)
	}
}

func TestWorkerThatCannotStartFallsThroughOnce(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	// Both look healthy, but the connection fails when it is used.
	s.set("mini", idle["mini"])
	s.set("box", idle["box"])
	s.offline("box")
	s.offline("mini")
	code, err, _, record := s.run("--platform", "any")
	if code != 0 || err != nil || record.Destination != placement.Cloud || record.Reason != placement.ReasonWorkerFailed {
		t.Fatalf("%d %v %+v", code, err, record)
	}
	if strings.Join(record.Tried, ",") != "box,mini" {
		t.Fatalf("tried %v", record.Tried)
	}
	if ran := s.ran(); len(ran) != 1 || !strings.HasPrefix(ran[0], s.cloud) {
		t.Fatalf("ran %v", ran)
	}
}

func TestMissingToolOnWorkerFallsThrough(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("box", idle["box"])
	var out, errOut bytes.Buffer
	code, err := s.runner().command(context.Background(), s.home, []string{"--platform", "any", "--", "definitely-not-installed-tool"}, &out, &errOut)
	records, _ := placement.Read(s.home, time.Time{})
	record := records[len(records)-1]
	if record.Destination != placement.Cloud || record.Reason != placement.ReasonWorkerFailed || strings.Join(record.Tried, ",") != "box" {
		t.Fatalf("%d %v %+v %s", code, err, record, errOut.String())
	}
}

func TestStartedCommandIsNeverRunAgain(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("mini", idle["mini"])
	s.set("box", idle["box"])
	t.Setenv("EXIT", "3")
	code, err, _, record := s.run("--platform", "any")
	if code != 3 || err != nil || record.Destination != "box" || !record.Started || !record.Failed {
		t.Fatalf("%d %v %+v", code, err, record)
	}
	if ran := s.ran(); len(ran) != 1 {
		t.Fatalf("a failed command ran again: %v", ran)
	}
}

func TestMacOSStepGoesToAMacEvenWhenTheCloudIsIdle(t *testing.T) {
	s := newSimulation(t)
	s.set("", roomy)
	s.set("mini", idle["mini"])
	s.set("box", idle["box"])
	code, err, _, record := s.run("--platform", "macos")
	if code != 0 || err != nil || record.Destination != "mini" || record.Reason != placement.ReasonPlatform {
		t.Fatalf("%d %v %+v", code, err, record)
	}
	s.offline("mini")
	s.set("mini", nil)
	code, err, _, record = s.run("--platform", "macos")
	if code == 0 || err == nil || record.Destination != placement.Unavailable || len(s.ran()) != 1 {
		t.Fatalf("%d %v %+v", code, err, record)
	}
}

func TestSessionPrefersItsAssignedWorkerAndNamesItsRequest(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("mini", idle["mini"])
	s.set("box", idle["box"])
	if err := placement.SaveAssignment(s.home, placement.Assignment{Session: "sess1", Ref: "FEN-771", Worker: "mini"}); err != nil {
		t.Fatal(err)
	}
	_, _, _, record := s.run("--platform", "any")
	if record.Destination != "mini" || record.Ref != "FEN-771" || record.Session != "sess1" {
		t.Fatalf("%+v", record)
	}
}

func TestRemoteScriptQuoting(t *testing.T) {
	argument := "literal ' quote $(touch should-not-exist); `false`"
	script := remoteScript(".cache/x", source{revision: "abc", prefix: "a b/"}, 1, false, []string{"printf", "%s", argument})
	if !strings.Contains(script, quote(argument)) || strings.Contains(script, "\n"+argument) {
		t.Fatal(script)
	}
	if !strings.Contains(script, "cd 'a b/'") {
		t.Fatal(script)
	}
}

func TestStartWatchSplitsTheMarkerAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	w := &startWatch{w: &out}
	for _, chunk := range []string{"prep line\n\x1efennec-bu", "ild-started\nbuild ", "output\n"} {
		w.Write([]byte(chunk))
	}
	w.flush()
	if !w.started() || out.String() != "prep line\nbuild output\n" {
		t.Fatalf("%v %q", w.started(), out.String())
	}
}

func TestOnlyCredentialFreeOriginsAreFetchedByWorkers(t *testing.T) {
	for url, want := range map[string]bool{
		"https://github.com/runta-dev/fennec.git":            true,
		"git@github.com:runta-dev/fennec.git":                true,
		"ssh://git@github.com/runta-dev/fennec.git":          true,
		"https://user:token@github.com/runta-dev/fennec.git": false,
		"https://x-access-token@github.com/a/b.git":          false,
		"/srv/git/repo.git":                                  false,
		"file:///srv/git/repo.git":                           false,
		"https://github.com/a/b.git; touch pwned":            false,
	} {
		if got := publicURL(url) != ""; got != want {
			t.Fatalf("%s: %v", url, got)
		}
	}
}

func TestWorkerSeedsItsMirrorFromOrigin(t *testing.T) {
	s := newSimulation(t)
	// A Fennec-like origin the fake worker can reach; publicURL would refuse
	// a local path, so the test sets it directly after the snapshot.
	origin := filepath.Join(filepath.Dir(s.workers), "origin.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", s.cloud, origin).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
	snapshot, err := takeSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	snapshot.origin = origin
	s.set("box", idle["box"])
	worker := placement.Worker{Alias: "box", Metrics: idle["box"]}
	var out, errOut bytes.Buffer
	ran, code, err := s.runner().runWorker(context.Background(), worker, snapshot, false, []string{"sh", "-c", "cat tracked.txt"}, &out, &errOut)
	if !ran || code != 0 || err != nil || out.String() != "edited\n" {
		t.Fatalf("%v %d %v %q %s", ran, code, err, out.String(), errOut.String())
	}
	refs, _ := exec.Command("git", "-C", filepath.Join(s.workers, "box", ".cache", "fennec", "build", snapshot.key(), "mirror.git"), "for-each-ref", "--format=%(refname)", "refs/remotes/origin").Output()
	if !strings.Contains(string(refs), "refs/remotes/origin/") {
		t.Fatalf("mirror not seeded from origin: %q", refs)
	}
}

func TestExitCodeKeepsDeferral(t *testing.T) {
	var out bytes.Buffer
	if got := ExitCode(ExitDeferred, errors.New("no room"), &out); got != ExitDeferred || !strings.Contains(out.String(), "no room") {
		t.Fatalf("%d %q", got, out.String())
	}
	if ExitCode(0, errors.New("x"), &out) != 1 || ExitCode(3, nil, &out) != 3 || ExitCode(0, nil, &out) != 0 {
		t.Fatal("exit codes")
	}
}

// FEN-829: the main batch lane takes one reserved run on its worker when it
// is busy only on CPU/load; a second reserved run, or a worker short of
// memory, still waits.
func TestReservedLaneRunsOnALoadedWorkerOnce(t *testing.T) {
	s := newSimulation(t)
	s.set("", tight)
	s.set("mini", mac(95, 40, 20))
	s.set("box", busyBox)
	code, err, out, record := s.run("--platform", "macos", "--worker", "mini", "--reserve", "--wait", "1m")
	if code != 0 || err != nil || record.Destination != "mini" || record.Reason != placement.ReasonReserved || len(s.ran()) != 1 {
		t.Fatalf("%d %v %+v %s", code, err, record, out)
	}

	release, ok := acquireReserve(s.home, "mini")
	if !ok {
		t.Fatal("the reserved run must be released when the command ends")
	}
	code, _, _, record = s.run("--platform", "macos", "--worker", "mini", "--reserve", "--wait", "1m")
	release()
	if code != ExitDeferred || record.Started || len(s.ran()) != 1 {
		t.Fatalf("a second reserved run must wait: %d %+v", code, record)
	}

	s.set("mini", busyMac)
	code, _, _, record = s.run("--platform", "macos", "--worker", "mini", "--reserve", "--wait", "1m")
	if code != ExitDeferred || record.Started {
		t.Fatalf("memory gate must still apply: %d %+v", code, record)
	}
}

// FEN-851: git worktrees of the same repository must share one worker build
// cache key so per-thread worktrees do not multiply full mirrors and targets.
func TestWorktreesShareWorkerCacheKey(t *testing.T) {
	mainRepo := filepath.Join(t.TempDir(), "fennec")
	if err := os.MkdirAll(mainRepo, 0755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.name", "Test"},
		{"config", "user.email", "test@example.com"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", mainRepo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(mainRepo, "a.txt"), []byte("ok\n"), 0644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "a.txt"},
		{"commit", "-q", "-m", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", mainRepo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	wt := filepath.Join(t.TempDir(), "fennec-fen851-wt")
	if out, err := exec.Command("git", "-C", mainRepo, "worktree", "add", "--detach", wt, "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v %s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("git", "-C", mainRepo, "worktree", "remove", "--force", wt).Run()
	})
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })
	if err := os.Chdir(mainRepo); err != nil {
		t.Fatal(err)
	}
	mainSnap, err := takeSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(wt); err != nil {
		t.Fatal(err)
	}
	wtSnap, err := takeSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if mainSnap.key() != wtSnap.key() {
		t.Fatalf("worktree key %q must match main repo key %q", wtSnap.key(), mainSnap.key())
	}
}

// FEN-1193: MacBook's localssh relay runs commands with cmd.Dir set to a
// workspace directory rather than $HOME. Pushing to a relative mirror path
// fails with exit 128 ("does not appear to be a git repository"); runWorker
// must resolve the worker's $HOME and push to the absolute mirror.git path.
func TestRunWorkerPushesWhenSSHWorkdirDiffersFromHome(t *testing.T) {
	s := newSimulation(t)
	sshPath := filepath.Join(filepath.Dir(s.home), "ssh")
	workdirSSH := `#!/bin/sh
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-p|-l) shift 2 ;;
    -*) shift ;;
    *) break ;;
  esac
done
alias=$1; shift
root="$FAKE_WORKERS/$alias"
workdir="$FAKE_WORKERS/$alias-workspace"
mkdir -p "$root" "$workdir"
echo "$alias" >> "$FAKE_WORKERS/connections"
cd "$workdir" && HOME="$root" exec sh -c "$*"
`
	if err := os.WriteFile(sshPath, []byte(workdirSSH), 0700); err != nil {
		t.Fatal(err)
	}
	s.set("", tight)
	s.set("mini", mac(10, 2, 20))

	code, err, out, record := s.run("--platform", "macos", "--worker", "mini")
	if code != 0 || err != nil {
		t.Fatalf("expected worker build to succeed when SSH workdir != $HOME: code=%d err=%v out=%q record=%+v", code, err, out, record)
	}
	if record.Destination != "mini" || !record.Started {
		t.Fatalf("expected execution on mini: %+v", record)
	}
	if !strings.Contains(out, "edited\nnew\n") {
		t.Fatalf("unexpected output: %q", out)
	}
}

func TestRelayTimeoutWatchSplitWrites(t *testing.T) {
	var out bytes.Buffer
	watch := &relayTimeoutWatch{w: &out}
	line := "build output\n" + localssh.RelayTimeoutMarker + " (10 min); its process group was killed.\n"
	for i := 0; i < len(line); i += 7 {
		end := min(i+7, len(line))
		watch.Write([]byte(line[i:end]))
	}
	if !watch.seen() || out.String() != line {
		t.Fatalf("seen=%v out=%q", watch.seen(), out.String())
	}
	quiet := &relayTimeoutWatch{w: io.Discard}
	quiet.Write([]byte("exit 130\n"))
	if quiet.seen() {
		t.Fatal("ordinary output must not count as a relay timeout")
	}
}
