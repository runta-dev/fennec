// Package builddispatch is `fennec-terminal build-exec`: it runs one heavy
// build or test command on the cloud computer while it has room, and
// otherwise on the worker computer with the most room (FEN-763, FEN-771).
// The caller's source, uncommitted and untracked files included, is synced
// to the worker automatically. When every worker is busy the command waits;
// when none can start it, it falls back to the cloud computer. A command that
// started anywhere is never run a second time.
package builddispatch

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fennec/internal/board"
	"fennec/internal/clipboardbridge"
	"fennec/internal/cpusched"
	"fennec/internal/localssh"
	"fennec/internal/placement"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// ExitDeferred is build-exec's exit status when no computer had room
// within --wait: nothing ran, try again later (EX_TEMPFAIL).
const ExitDeferred = 75

// ExitRelayTimeout is build-exec's exit status when the Mac relay stopped
// the build at its time limit (the timeout(1) convention), instead of the
// bare 130 the killed process group leaves (FEN-1225).
const ExitRelayTimeout = 124

// started is the line the worker writes to stderr right before the command
// runs. Everything before it is preparation, safe to retry elsewhere.
const started = "\x1efennec-build-started\n"

type runner struct {
	sample placement.Sampler
	// ssh is the command that reaches a worker by alias; git push uses it
	// too (GIT_SSH_COMMAND).
	ssh []string
	// local runs a command on this computer.
	local  func(ctx context.Context, command []string, stdout, stderr io.Writer) (int, error)
	sleep  func(ctx context.Context, d time.Duration) error
	now    func() time.Time
	device string
	// session is the agent session calling build-exec, if any.
	session string
	poll    time.Duration
	cloudOS string
}

var sshCommand = []string{"ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10"}

func runLocal(ctx context.Context, command []string, stdout, stderr io.Writer) (int, error) {
	process := exec.CommandContext(ctx, command[0], command[1:]...)
	process.Stdin, process.Stdout, process.Stderr = os.Stdin, stdout, stderr
	process.WaitDelay = 5 * time.Second
	err := process.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 1, err
	}
	return 0, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ExitCode is build-exec's process exit status: its own code (75 when it
// deferred, the command's status otherwise), with err printed. A generic
// error exit would hide 75 from the agent waiting on it.
func ExitCode(code int, err error, stderr io.Writer) int {
	if err != nil {
		fmt.Fprintln(stderr, "fennec:", err)
		if code == 0 {
			return 1
		}
	}
	return code
}

// Command is `fennec-terminal build-exec [flags] -- command args...`.
func Command(ctx context.Context, home string, args []string, stdout, stderr io.Writer) (int, error) {
	// Its own short-lived SSH master: one handshake for the prepare, push and
	// run steps, and never stuck behind the alias's shared master.
	ssh := append(append([]string{}, sshCommand...), "-o", "ControlMaster=auto", "-o", "ControlPath="+filepath.Join(home, ".ssh", "fennec", fmt.Sprintf("build-%d-%%C", os.Getpid())), "-o", "ControlPersist=15")
	executor := runner{
		sample: nil, ssh: ssh, local: runLocal, sleep: sleep, now: time.Now,
		device:  board.Store{Home: home}.Routing().Device,
		session: os.Getenv(clipboardbridge.SessionEnv),
		poll:    30 * time.Second, cloudOS: placement.PlatformLinux,
	}
	return executor.command(ctx, home, args, stdout, stderr)
}

func (executor runner) command(ctx context.Context, home string, args []string, stdout, stderr io.Writer) (code int, resultErr error) {
	flags := flag.NewFlagSet("build-exec", flag.ContinueOnError)
	flags.SetOutput(stderr)
	platform := flags.String("platform", placement.PlatformLinux, "where the command can run: linux, macos, or any")
	portable := flags.Bool("portable", false, "same as --platform any")
	submodules := flags.Bool("submodules", false, "check out submodules on the worker")
	wait := flags.Duration("wait", 10*time.Minute, "how long to wait for a computer with room")
	workerAlias := flags.String("worker", "", "restrict execution to this already-configured worker alias")
	reserve := flags.Bool("reserve", false, "with --worker: when that worker is busy only on CPU/load, take its single reserved run (memory and disk gates still apply); the command sees FENNEC_BUILD_ADMISSION=reserved")
	flags.String("worker-dir", "", "ignored: the source is synced automatically")
	if err := flags.Parse(args); err != nil {
		return 1, err
	}
	command := flags.Args()
	if len(command) == 0 {
		return 1, fmt.Errorf("usage: build-exec [--platform linux|macos|any] [--submodules] [--wait 10m] -- command args...")
	}
	if *portable {
		*platform = placement.PlatformAny
	}
	if *reserve && *workerAlias == "" {
		return 1, fmt.Errorf("--reserve needs --worker")
	}
	releaseReserve := func() {}
	defer func() { releaseReserve() }()
	switch *platform {
	case placement.PlatformAny, placement.PlatformLinux, placement.PlatformMacOS:
	default:
		return 1, fmt.Errorf("--platform must be linux, macos or any")
	}
	assignment := placement.LoadAssignment(home, executor.session)
	begin := executor.now()
	record := placement.Record{At: begin, Kind: "command", Session: executor.session, Ref: assignment.Ref, Platform: *platform}
	defer func() {
		record.ExitCode, record.Failed = code, resultErr != nil || code != 0
		record.DurationMS = executor.now().Sub(begin).Milliseconds()
		_ = placement.Append(home, record)
	}()
	need := placement.Need{Platform: *platform, Prefer: assignment.Worker}
	var plan placement.Plan
	for {
		cloud, workers := placement.Survey(ctx, home, executor.device, executor.sample)
		if *workerAlias != "" {
			var selected []placement.Worker
			for _, worker := range workers {
				if worker.Alias == *workerAlias {
					selected = append(selected, worker)
				}
			}
			if len(selected) == 0 {
				return 1, fmt.Errorf("worker %q is not configured or enabled", *workerAlias)
			}
			workers = selected
			cloud = nil
		}
		plan = placement.Decide(cloud, executor.cloudOS, workers, need)
		if *workerAlias != "" && (plan.Destination == placement.Cloud || plan.Destination == placement.Unavailable) {
			plan.Destination = placement.Deferred
			plan.Reason = placement.ReasonWorkersBusy
		}
		if *reserve && plan.Destination == placement.Deferred {
			for _, worker := range placement.Rank(workers, "") {
				if worker.Alias != *workerAlias || !placement.ReservedRoom(worker) {
					continue
				}
				if release, ok := acquireReserve(home, worker.Alias); ok {
					releaseReserve = release
					plan = placement.Plan{Destination: worker.Alias, Reason: placement.ReasonReserved, Order: []placement.Worker{worker}}
					command = append([]string{"env", "FENNEC_BUILD_ADMISSION=reserved"}, command...)
				}
			}
		}
		record.Cloud, record.Workers = cloud, placement.Rank(workers, need.Prefer)
		record.Destination, record.Reason = plan.Destination, plan.Reason
		left := begin.Add(*wait).Sub(executor.now())
		if plan.Destination != placement.Deferred || left <= 0 {
			break
		}
		if record.WaitedMS == 0 {
			fmt.Fprintln(stderr, "fennec: the cloud computer and worker computers are busy; waiting for room")
		}
		if err := executor.sleep(ctx, min(executor.poll, left)); err != nil {
			return 1, err
		}
		record.WaitedMS = executor.now().Sub(begin).Milliseconds()
	}
	switch plan.Destination {
	case placement.Cloud:
		return executor.runCloud(ctx, home, command, stdout, stderr, &record)
	case placement.Deferred:
		return ExitDeferred, fmt.Errorf("no computer had room within %s; nothing ran, retry later", *wait)
	case placement.Unavailable:
		return 1, fmt.Errorf("no online worker computer runs %s commands", *platform)
	}
	var snapshot source
	var snapshotErr error
	for _, worker := range plan.Order {
		if snapshot.revision == "" && snapshotErr == nil {
			snapshot, snapshotErr = takeSnapshot(ctx)
		}
		if snapshotErr != nil {
			fmt.Fprintf(stderr, "fennec: can't sync this source to a worker computer: %v\n", snapshotErr)
			break
		}
		release, err := placement.Acquire(home, placement.Lease{Alias: worker.Alias, Session: executor.session, Ref: assignment.Ref})
		if err != nil {
			return 1, err
		}
		name := worker.Name
		if name == "" {
			name = worker.Alias
		}
		fmt.Fprintf(stderr, "fennec: running on %s\n", name)
		ran, exit, err := executor.runWorker(ctx, worker, snapshot, *submodules, command, stdout, stderr)
		release()
		if ran {
			record.Destination, record.Name, record.Started = worker.Alias, worker.Name, true
			if err != nil {
				return 1, fmt.Errorf("lost the connection to %s while the command ran; it was not run again: %w", name, err)
			}
			return exit, nil
		}
		record.Tried = append(record.Tried, worker.Alias)
		fmt.Fprintf(stderr, "fennec: %s could not start it\n", name)
	}
	if *workerAlias != "" || (need.Platform != placement.PlatformAny && need.Platform != executor.cloudOS) {
		record.Destination = placement.Unavailable
		return ExitDeferred, fmt.Errorf("no %s worker computer could start the command; nothing ran, retry later", need.Platform)
	}
	record.Destination, record.Reason = placement.Cloud, placement.ReasonWorkerFailed
	return executor.runCloud(ctx, home, command, stdout, stderr, &record)
}

// runCloud runs the command here, inside the shared build group that caps
// compilers' memory (FEN-754).
func (executor runner) runCloud(ctx context.Context, home string, command []string, stdout, stderr io.Writer, record *placement.Record) (int, error) {
	record.Started = true
	return executor.local(ctx, cpusched.Command(home, command), stdout, stderr)
}

// source is the caller's working tree as one commit: HEAD plus every
// tracked change and untracked, unignored file, made with a private index
// so the caller's own index and files are left alone.
type source struct {
	top, commonDir, prefix, revision string
	// origin is the checkout's origin URL when it carries no credentials:
	// the worker fetches it first, so the push only sends what is local.
	origin string
}

func git(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	process := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	process.Env = append(os.Environ(), env...)
	var errOut bytes.Buffer
	process.Stderr = &errOut
	out, err := process.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v %s", args[0], err, strings.TrimSpace(errOut.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func takeSnapshot(ctx context.Context) (source, error) {
	var s source
	cwd, err := os.Getwd()
	if err != nil {
		return s, err
	}
	if s.top, err = git(ctx, cwd, nil, "rev-parse", "--show-toplevel"); err != nil {
		return s, fmt.Errorf("not in a git checkout")
	}
	if common, err := git(ctx, s.top, nil, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && common != "" {
		if filepath.Base(common) == ".git" {
			s.commonDir = filepath.Dir(common)
		} else {
			s.commonDir = common
		}
	}
	if s.prefix, err = git(ctx, cwd, nil, "rev-parse", "--show-prefix"); err != nil {
		return s, err
	}
	if origin, err := git(ctx, s.top, nil, "remote", "get-url", "origin"); err == nil {
		s.origin = publicURL(origin)
	}
	head, err := git(ctx, s.top, nil, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return s, fmt.Errorf("the checkout has no commit yet")
	}
	index, err := git(ctx, s.top, nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return s, err
	}
	temp, err := os.MkdirTemp("", "fennec-build-index-")
	if err != nil {
		return s, err
	}
	defer os.RemoveAll(temp)
	private := filepath.Join(temp, "index")
	if data, err := os.ReadFile(index); err == nil {
		if err = os.WriteFile(private, data, 0600); err != nil {
			return s, err
		}
	}
	env := []string{"GIT_INDEX_FILE=" + private}
	if _, err = git(ctx, s.top, env, "add", "-A"); err != nil {
		return s, err
	}
	tree, err := git(ctx, s.top, env, "write-tree")
	if err != nil {
		return s, err
	}
	if headTree, _ := git(ctx, s.top, nil, "rev-parse", "HEAD^{tree}"); headTree == tree {
		s.revision = head
		return s, nil
	}
	// The snapshot commit is never referenced in the caller's repository;
	// it exists only to be pushed to the worker's private mirror.
	identity := []string{}
	if _, err := git(ctx, s.top, nil, "var", "GIT_COMMITTER_IDENT"); err != nil {
		identity = []string{"GIT_AUTHOR_NAME=Fennec build snapshot", "GIT_AUTHOR_EMAIL=build-snapshot@fennec.invalid", "GIT_COMMITTER_NAME=Fennec build snapshot", "GIT_COMMITTER_EMAIL=build-snapshot@fennec.invalid"}
	}
	s.revision, err = git(ctx, s.top, identity, "commit-tree", tree, "-p", head, "-m", "Fennec build snapshot")
	return s, err
}

var (
	httpsURL = regexp.MustCompile(`^https://[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9._/~-]+$`)
	scpURL   = regexp.MustCompile(`^git@[A-Za-z0-9.-]+:[A-Za-z0-9._/~-]+$`)
	sshURL   = regexp.MustCompile(`^ssh://git@[A-Za-z0-9.-]+(:[0-9]+)?/[A-Za-z0-9._/~-]+$`)
)

// publicURL returns url when the worker may fetch it itself: a network
// remote with no password or token in it. Anything else returns "".
func publicURL(url string) string {
	if httpsURL.MatchString(url) || scpURL.MatchString(url) || sshURL.MatchString(url) {
		return url
	}
	return ""
}

var unsafeKey = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// key names a repository's shared cache directory on a worker: all git
// worktrees of the same repository reuse one mirror and slot pool instead of
// duplicating full mirrors and build caches per thread worktree (FEN-851).
func (s source) key() string {
	root := s.commonDir
	if root == "" {
		root = s.top
	}
	sum := sha256.Sum256([]byte(root))
	base := unsafeKey.ReplaceAllString(filepath.Base(root), "-")
	if len(base) > 40 {
		base = base[:40]
	}
	return base + "-" + hex.EncodeToString(sum[:5])
}

func quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

// runWorker syncs the snapshot to the worker and runs the command there.
// ran reports whether the command itself started; when it did not, nothing
// of it ran on the worker and the caller may run it elsewhere.
func (executor runner) runWorker(ctx context.Context, worker placement.Worker, s source, submodules bool, command []string, stdout, stderr io.Writer) (ran bool, exit int, err error) {
	base := ".cache/fennec/build/" + s.key()
	prepare := "set -e; mkdir -p \"$HOME\"/" + quote(base) + "; cd \"$HOME\"/" + quote(base) + "; test -d mirror.git || git init -q --bare mirror.git >/dev/null"
	if s.origin != "" {
		// Best effort, with the worker's own access and bandwidth: a
		// private origin it cannot read just means a bigger push.
		prepare += "; GIT_TERMINAL_PROMPT=0 GIT_SSH_COMMAND='ssh -o BatchMode=yes -o ConnectTimeout=10' GIT_HTTP_LOW_SPEED_LIMIT=1000 GIT_HTTP_LOW_SPEED_TIME=20 git -C mirror.git fetch -q --no-tags " + quote(s.origin) + " '+refs/heads/*:refs/remotes/origin/*' >/dev/null 2>&1 || true"
	}
	prepare += "; printf '%s\\n' \"$HOME\""
	var prepareOut bytes.Buffer
	if code, err := executor.local(ctx, append(append([]string{}, executor.ssh...), worker.Alias, "sh -c "+quote(prepare)), &prepareOut, stderr); err != nil || code != 0 {
		return false, 0, nil
	}
	mirror := base + "/mirror.git"
	if remoteHome := lastNonEmptyLine(prepareOut.String()); remoteHome != "" {
		mirror = strings.TrimRight(remoteHome, "/") + "/" + mirror
	}
	push := []string{"git", "-C", s.top, "-c", "core.sshCommand=" + strings.Join(quoteAll(executor.ssh), " "), "push", "-q", "--no-verify", "--force", worker.Alias + ":" + mirror, s.revision + ":refs/fennec/snap/" + s.revision}
	if code, err := executor.local(ctx, push, io.Discard, stderr); err != nil || code != 0 {
		return false, 0, nil
	}
	timeout := &relayTimeoutWatch{w: stderr}
	watch := &startWatch{w: timeout}
	script := remoteScript(base, s, placement.Slots(worker.Metrics), submodules, command)
	// The prefix tells a Mac relay this is a build, which gets the relay's
	// build time limit rather than its ordinary command limit (FEN-1225).
	code, err := executor.local(ctx, append(append([]string{}, executor.ssh...), worker.Alias, localssh.BuildExecPrefix+"sh -c "+quote(script)), stdout, watch)
	watch.flush()
	if !watch.started() {
		return false, 0, nil
	}
	if timeout.seen() && code != 0 {
		fmt.Fprintf(stderr, "fennec: the build on %s was stopped by the Mac relay's time limit, not by the build itself; it was not run again\n", worker.Alias)
		return true, ExitRelayTimeout, nil
	}
	if code == 255 && err == nil {
		err = errors.New("ssh exited 255")
	}
	return true, code, err
}

func quoteAll(values []string) []string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = quote(v)
	}
	return out
}

func lastNonEmptyLine(s string) string {
	var last string
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			last = trimmed
		}
	}
	return last
}

// remoteScript prepares a slot's checkout at the snapshot and runs the
// command in it. Each slot has its own checkout, kept between builds so
// build caches stay warm, and a lock directory with the holder's pid; a lock
// whose holder is gone is taken over.
func remoteScript(base string, s source, slots int, submodules bool, command []string) string {
	submodule := ""
	if submodules {
		submodule = "git submodule update --init --recursive -q\n"
	}
	directory := "."
	if s.prefix != "" {
		directory = s.prefix
	}
	return `set -eu
export PATH="$HOME/.cargo/bin:$HOME/go/bin:$HOME/.local/bin:/opt/homebrew/bin:/usr/local/go/bin:/usr/local/bin:$PATH"
# The shared lease covers checkout preparation and the complete command.
# Recheck pending after locking: a load sample can race an installer.
if [ "$(uname -s)" = Darwin ]; then
  mkdir -p "$HOME/.cache/fennec"
  exec 6>>"$HOME/.cache/fennec/build-install.lock"
  perl -MFcntl=:flock -e 'open(my $h, ">&=", 6) or die "$!"; flock($h, LOCK_SH|LOCK_NB) or exit 75' || exit 75
  pending=$(cat "$HOME/.cache/fennec/build-install.pending" 2>/dev/null || true)
  case "$pending" in
    ''|*[!0-9]*) ;;
    *) if kill -0 "$pending" 2>/dev/null; then
         echo 'fennec: this worker has a development installation pending' >&2
         exit 75
       fi ;;
  esac
fi
base="$HOME"/` + quote(base) + `
cd "$base"
slot=
i=0
while [ "$i" -lt ` + fmt.Sprint(slots) + ` ]; do
  if mkdir "lock.$i" 2>/dev/null; then slot=$i; break; fi
  pid=$(cat "lock.$i/pid" 2>/dev/null || true)
  if [ -n "$pid" ] && ! kill -0 "$pid" 2>/dev/null; then
    rm -rf "lock.$i"
    if mkdir "lock.$i" 2>/dev/null; then slot=$i; break; fi
  fi
  i=$((i+1))
done
[ -n "$slot" ] || { echo 'fennec: this worker computer is busy' >&2; exit 75; }
echo $$ > "lock.$slot/pid"
trap 'rm -rf "$base/lock.$slot"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
src="$base/src-$slot"
[ -d "$src/.git" ] || git init -q "$src"
cd "$src"
git fetch -q --no-tags ../mirror.git ` + quote("+refs/fennec/snap/"+s.revision+":refs/fennec/snap") + `
git checkout -q --force --detach ` + quote(s.revision) + `
git clean -fdq
` + submodule + `cd ` + quote(directory) + `
command -v ` + quote(command[0]) + ` >/dev/null
export CARGO_BUILD_JOBS="${CARGO_BUILD_JOBS:-2}"
if command -v go >/dev/null 2>&1; then
  saved_go_flags=$(go env GOFLAGS)
  export GOFLAGS="${GOFLAGS:-$saved_go_flags}"
  case " $GOFLAGS " in *' -p='*|*' -p '*) ;; *) export GOFLAGS="$GOFLAGS -p=2" ;; esac
fi
set +e
printf '\036fennec-build-started\n' >&2
` + strings.Join(quoteAll(command), " ") + `
`
}

// relayTimeoutWatch passes stderr through and notes the Mac relay's
// time-limit line, which may arrive split across writes.
type relayTimeoutWatch struct {
	mu    sync.Mutex
	w     io.Writer
	found bool
	tail  []byte
}

func (r *relayTimeoutWatch) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.found {
		r.tail = append(r.tail, p...)
		if bytes.Contains(r.tail, []byte(localssh.RelayTimeoutMarker)) {
			r.found, r.tail = true, nil
		} else if keep := len(localssh.RelayTimeoutMarker); len(r.tail) > keep {
			r.tail = append(r.tail[:0], r.tail[len(r.tail)-keep:]...)
		}
	}
	return r.w.Write(p)
}

func (r *relayTimeoutWatch) seen() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.found
}

// startWatch passes a worker's stderr through and notes the started line,
// which it keeps out of the output.
type startWatch struct {
	mu   sync.Mutex
	w    io.Writer
	seen bool
	buf  []byte
}

func (s *startWatch) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen {
		return s.w.Write(p)
	}
	s.buf = append(s.buf, p...)
	for {
		i := bytes.IndexByte(s.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := s.buf[:i+1]
		rest := s.buf[i+1:]
		if string(line) == started {
			s.seen, s.buf = true, nil
			if len(rest) > 0 {
				s.w.Write(rest)
			}
			return len(p), nil
		}
		s.w.Write(line)
		s.buf = rest
	}
}

func (s *startWatch) flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.buf) > 0 {
		s.w.Write(s.buf)
		s.buf = nil
	}
}

func (s *startWatch) started() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seen
}

// acquireReserve takes the single reserved run for a worker, held by this
// process until release. A lock left by a process that exited is taken over.
func acquireReserve(home, alias string) (func(), bool) {
	directory := filepath.Join(home, ".local", "state", "fennec", "build-reserve")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, false
	}
	lock := filepath.Join(directory, alias+".lock")
	for attempt := 0; attempt < 2; attempt++ {
		if err := os.Mkdir(lock, 0700); err == nil {
			_ = os.WriteFile(filepath.Join(lock, "pid"), []byte(strconv.Itoa(os.Getpid())), 0600)
			return func() { _ = os.RemoveAll(lock) }, true
		}
		data, err := os.ReadFile(filepath.Join(lock, "pid"))
		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		if err == nil && pid > 0 && processAlive(pid) {
			return nil, false
		}
		_ = os.RemoveAll(lock)
	}
	return nil, false
}

func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return process.Signal(syscall.Signal(0)) == nil
}
