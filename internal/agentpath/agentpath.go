// Package agentpath builds the PATH fen uses to find agent CLIs when the
// process itself was started with a minimal one. The desktop app starts the
// fen service through launchd with PATH=/usr/bin:/bin:/usr/sbin:/sbin, which
// misses Homebrew, npm, bun, nvm and the vendors' own install dirs. A
// Resolver builds ONE augmented PATH per run:
//
//  1. the process PATH,
//  2. the PATH of the user's login shell (read once per Resolver, PATH only),
//  3. the fixed install dirs that exist on this Mac.
//
// Every entry must be an absolute directory that is not world-writable.
// Nothing here runs an agent CLI, and nothing is cached between Resolvers.
package agentpath

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Path source tags written to the launch logs.
const (
	SourceLoginShell        = "login-shell"
	SourceLoginShellTimeout = "login-shell-timeout"
	SourceLoginShellError   = "login-shell-error"
	SourceProcess           = "process"
)

const (
	probeMarkBegin = "<<FENNEC_PATH:"
	probeMarkEnd   = ":FENNEC_PATH>>"
	probeMaxOutput = 64 * 1024
)

var (
	// ProbeTimeout bounds the login shell. Interactive rc files can
	// prompt or hang; the whole process group is killed at this deadline.
	ProbeTimeout = 3 * time.Second

	// LoginShell returns the shell to probe, or "" when there is none.
	// Tests replace it.
	LoginShell = defaultLoginShell

	// SystemKnownDirs are the machine-wide install dirs; the per-user
	// ones come from HOME. Tests replace it.
	SystemKnownDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}
)

func defaultLoginShell() string {
	if shell := os.Getenv("SHELL"); filepath.IsAbs(shell) {
		return shell
	}
	for _, shell := range []string{"/bin/zsh", "/bin/sh"} {
		if info, err := os.Stat(shell); err == nil && info.Mode().IsRegular() {
			return shell
		}
	}
	return ""
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

// ProbeLoginShellPath runs `<shell> -lic 'printf ... "$PATH"'` and returns the
// PATH it printed and a source tag. Only PATH is read from the shell: no other
// variable is imported. Stdin is /dev/null, stderr is discarded, and the
// shell runs in its own session so the group can be killed on timeout.
func ProbeLoginShellPath(shell string, timeout time.Duration) (string, string) {
	if shell == "" {
		return "", SourceProcess
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	script := `printf '%s' "` + probeMarkBegin + `${PATH}` + probeMarkEnd + `"`
	cmd := exec.CommandContext(ctx, shell, "-lic", script)
	cmd.Stdin = nil
	cmd.Stderr = nil
	out := &limitedBuffer{max: probeMaxOutput}
	cmd.Stdout = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 500 * time.Millisecond
	err := cmd.Run()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", SourceLoginShellTimeout
	}
	if path, ok := ParseProbedPath(out.buf.String(), err == nil); ok {
		return path, SourceLoginShell
	}
	return "", SourceLoginShellError
}

// ParseProbedPath takes the PATH between the markers, so text that rc files
// print around it is ignored. Without markers, a single clean line from a
// shell that exited 0 is accepted.
func ParseProbedPath(out string, cleanExit bool) (string, bool) {
	if i := strings.LastIndex(out, probeMarkBegin); i >= 0 {
		rest := out[i+len(probeMarkBegin):]
		if j := strings.Index(rest, probeMarkEnd); j >= 0 {
			path := strings.TrimSpace(rest[:j])
			return path, path != ""
		}
		return "", false
	}
	line := strings.TrimSpace(out)
	if cleanExit && line != "" && !strings.ContainsAny(line, "\r\n") {
		return line, true
	}
	return "", false
}

// UsableDir reports whether dir may be on the agent PATH: absolute and
// not world-writable (the sticky bit does not excuse it). A directory that does
// not exist yet is kept; it cannot hold anything.
func UsableDir(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	info, err := os.Stat(dir)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return info.Mode().Perm()&0o002 == 0
}

func ExistingDir(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm()&0o002 == 0
}

// KnownDirs are the install dirs of the agent CLIs that exist now.
func KnownDirs(home string) []string {
	dirs := append([]string{}, SystemKnownDirs...)
	if filepath.IsAbs(home) {
		for _, rel := range []string{".local/bin", ".claude/local", ".npm-global/bin", ".bun/bin", ".cursor/bin", ".volta/bin"} {
			dirs = append(dirs, filepath.Join(home, filepath.FromSlash(rel)))
		}
		if nvm := NvmDefaultBin(home); nvm != "" {
			dirs = append(dirs, nvm)
		}
	}
	var found []string
	for _, dir := range dirs {
		if ExistingDir(dir) {
			found = append(found, dir)
		}
	}
	return found
}

// NvmDefaultBin is the bin dir of the node version nvm would use in a new
// shell: the one ~/.nvm/alias/default names, else the newest installed.
func NvmDefaultBin(home string) string {
	root := filepath.Join(home, ".nvm", "versions", "node")
	entries, err := os.ReadDir(root)
	if err != nil {
		return ""
	}
	var versions []string
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), "v") {
			versions = append(versions, e.Name())
		}
	}
	if len(versions) == 0 {
		return ""
	}
	sort.Slice(versions, func(i, j int) bool { return nodeVersionLess(versions[j], versions[i]) })
	chosen := versions[0]
	if data, err := os.ReadFile(filepath.Join(home, ".nvm", "alias", "default")); err == nil {
		want := strings.TrimPrefix(strings.TrimSpace(string(data)), "v")
		if want != "" && strings.Trim(want, "0123456789.") == "" {
			for _, v := range versions { // newest first
				if name := strings.TrimPrefix(v, "v"); name == want || strings.HasPrefix(name, want+".") {
					chosen = v
					break
				}
			}
		}
	}
	return filepath.Join(root, chosen, "bin")
}

// nodeVersionLess compares names like v20.11.0 numerically.
func nodeVersionLess(a, b string) bool {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}

// InDownloads lets automatic discovery skip the protected folder before probing it.
func InDownloads(home, path string) bool {
	if home == "" {
		return false
	}
	dir := filepath.Join(home, "Downloads")
	path = filepath.Clean(path)
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// Resolver is the PATH of ONE run. It probes the login shell at most once,
// the first time it needs the PATH, and reuses that answer for the rest of
// the run. Nothing is kept between Resolvers: the service is long-lived, so
// every new run builds a fresh one and sees what is installed now.
type Resolver struct {
	home   string
	getenv func(string) string

	once           sync.Once
	probed, source string
}

// New returns a Resolver for the user at home; getenv supplies the process PATH.
func New(home string, getenv func(string) string) *Resolver {
	return &Resolver{home: home, getenv: getenv}
}

// LoginShellPath runs the probe on first use within this Resolver and returns
// the probed PATH and its source tag.
func (r *Resolver) LoginShellPath() (string, string) {
	r.once.Do(func() {
		r.probed, r.source = ProbeLoginShellPath(LoginShell(), ProbeTimeout)
	})
	return r.probed, r.source
}

// Path merges, in order and without duplicates, the process PATH, the
// login-shell PATH and the existing known install dirs. Relative, empty and
// world-writable entries are dropped.
func (r *Resolver) Path() (path, source string) {
	probed, source := r.LoginShellPath()
	var dirs []string
	seen := map[string]bool{}
	add := func(dir string, ok func(string) bool) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if seen[dir] || InDownloads(r.home, dir) || !ok(dir) {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	processPath := ""
	if r.getenv != nil {
		processPath = r.getenv("PATH")
	}
	for _, dir := range filepath.SplitList(processPath) {
		add(dir, UsableDir)
	}
	for _, dir := range filepath.SplitList(probed) {
		add(dir, UsableDir)
	}
	for _, dir := range KnownDirs(r.home) {
		add(dir, ExistingDir)
	}
	return strings.Join(dirs, string(os.PathListSeparator)), source
}

// ReplacePath is base with PATH replaced by path. Nothing else changes.
func ReplacePath(base []string, path string) []string {
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	return append(env, "PATH="+path)
}
