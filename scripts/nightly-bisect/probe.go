package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Runner probes units through `fennec-terminal build-exec`: Linux stays on
// the cloud computer or a Linux worker, macOS goes to a Mac worker (Jarvis).
// Each probe gets its own detached worktree, since build-exec syncs the
// checkout it is started from.
type Runner struct {
	Repo     string // the cloud checkout whose objects the worktrees share
	Trees    string // where probe worktrees go
	Logs     string // where probe output is kept
	Terminal string // fennec-terminal
	Wait     time.Duration
	Timeout  time.Duration            // per probe, enforced on the computer that runs it
	Slots    map[string]chan struct{} // per platform: probes at once
	Parallel int                      // the size of each platform's slots
	mu       sync.Mutex
	seq      int
}

func (r *Runner) slot(platform string) chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Slots[platform] == nil {
		r.Slots[platform] = make(chan struct{}, max(r.Parallel, 1))
	}
	return r.Slots[platform]
}

// Prober for one unit and command; logs go under logDir.
func (r *Runner) Prober(u Unit, command, logDir string) Prober {
	tries := map[string]int{}
	var mu sync.Mutex
	return func(ctx context.Context, sha string) Outcome {
		slot := r.slot(u.Platform)
		select {
		case slot <- struct{}{}:
		case <-ctx.Done():
			return Error
		}
		defer func() { <-slot }()
		mu.Lock()
		tries[sha]++
		try := tries[sha]
		mu.Unlock()
		return r.probe(ctx, u, command, sha, filepath.Join(logDir, fmt.Sprintf("%s-%d.log", short(sha), try)))
	}
}

func (r *Runner) probe(ctx context.Context, u Unit, command, sha, logPath string) Outcome {
	r.mu.Lock()
	r.seq++
	tree := filepath.Join(r.Trees, fmt.Sprintf("p%d-%d-%s", os.Getpid(), r.seq, short(sha)))
	r.mu.Unlock()
	if out, err := exec.CommandContext(ctx, "git", "-C", r.Repo, "worktree", "add", "-q", "--detach", "--force", tree, sha).CombinedOutput(); err != nil {
		writeLog(logPath, fmt.Sprintf("worktree add %s: %v\n%s", sha, err, out))
		return Error
	}
	defer func() {
		exec.Command("git", "-C", r.Repo, "worktree", "remove", "--force", tree).Run()
		os.RemoveAll(tree)
	}()
	script := "export PATH=\"/usr/local/go/bin:/opt/homebrew/bin:$HOME/.cargo/bin:$PATH\" FENNEC_TEST_MODE=1\n"
	if u.Platform == "macos" && u.Kind == "cargo" {
		script += "export ZIG=\"${ZIG:-$HOME/.local/opt/zig-aarch64-macos-0.16.0/zig}\" CARGO_TARGET_DIR=\"${CARGO_TARGET_DIR:-$HOME/.cache/fennec-nightly-bisect/target}\"\nexport PATH=\"$(dirname \"$ZIG\"):$PATH\"\n"
	}
	script += command + "\n"
	// perl's alarm is the same on macOS and Linux (macOS has no timeout(1)).
	args := []string{"build-exec", "--platform", u.Platform, "--wait", r.Wait.String()}
	if u.Submodules {
		args = append(args, "--submodules")
	}
	args = append(args, "--", "perl", "-e", "alarm shift @ARGV; exec @ARGV or die", fmt.Sprint(int(r.Timeout.Seconds())), "sh", "-c", script)
	cmd := exec.CommandContext(ctx, r.Terminal, args...)
	cmd.Dir = tree
	cmd.WaitDelay = 10 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	started := time.Now()
	err := cmd.Run()
	code := 0
	if err != nil {
		code = -1
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
	}
	writeLog(logPath, fmt.Sprintf("$ %s (in %s at %s)\nexit %d after %s\n\n%s", command, u.Platform, sha, code, time.Since(started).Round(time.Second), out.String()))
	switch {
	case code == 0:
		return Pass
	case ctx.Err() != nil, code == 75, code == -1:
		return Error // deadline, no computer had room, or build-exec itself did not start
	case startFailure(out.String()):
		return Error
	}
	return Fail
}

// startFailure: build-exec could not get the source to a computer, so the
// command never ran.
func startFailure(out string) bool {
	tail := out
	if len(tail) > 4000 {
		tail = tail[len(tail)-4000:]
	}
	// internal/builddispatch's own messages when the command did not run.
	for _, s := range []string{"fennec: can't sync this source", "lost the connection to", "no online worker computer runs", "could not start the command", "nothing ran, retry later"} {
		if strings.Contains(tail, s) {
			return true
		}
	}
	return false
}

func writeLog(path, text string) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(text), 0o644)
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
