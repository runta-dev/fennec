package cli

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

	"fennec/internal/agentcmd"
	"fennec/internal/launcher"
	"fennec/internal/wrapped"
)

// Agents Wrapped finds agent CLIs from the fen service process. The desktop
// app starts that process through launchd with PATH=/usr/bin:/bin:/usr/sbin:
// /sbin, which misses Homebrew, npm, bun, nvm and the vendors' own install
// dirs. This file builds ONE augmented PATH that both the detection
// (localAgentAvailable) and the ask subprocess use:
//
//  1. the process PATH,
//  2. the PATH of the user's login shell (read once per run, PATH only),
//  3. the fixed install dirs that exist on this Mac.
//
// Every entry must be an absolute directory that is not world-writable.
// Detection only stats and reads a file header; it never runs a CLI.

// Path source tags written to wrapped-launch.log.
const (
	wrappedPathLoginShell        = "login-shell"
	wrappedPathLoginShellTimeout = "login-shell-timeout"
	wrappedPathLoginShellError   = "login-shell-error"
	wrappedPathProcess           = "process"
)

// wrappedAskAgents are the only agents Wrapped looks up, by Fennec id. Their
// CLI names are claude, codex, cursor-agent and pi.
var wrappedAskAgents = []string{"claude", "codex", "cursor", "pi"}

const (
	wrappedProbeMarkBegin = "<<FENNEC_PATH:"
	wrappedProbeMarkEnd   = ":FENNEC_PATH>>"
	wrappedProbeMaxOutput = 64 * 1024
)

var (
	// wrappedProbeTimeout bounds the login shell. Interactive rc files can
	// prompt or hang; the whole process group is killed at this deadline.
	wrappedProbeTimeout = 3 * time.Second

	// wrappedLoginShell returns the shell to probe, or "" when there is none.
	// Tests replace it.
	wrappedLoginShell = defaultWrappedLoginShell

	// wrappedSystemKnownDirs are the machine-wide install dirs; the per-user
	// ones come from HOME. Tests replace it.
	wrappedSystemKnownDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}
)

func defaultWrappedLoginShell() string {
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

// probeLoginShellPath runs `<shell> -lic 'printf ... "$PATH"'` and returns the
// PATH it printed and a source tag. Only PATH is read from the shell: no other
// variable is imported. Stdin is /dev/null, stderr is discarded, and the
// shell runs in its own session so the group can be killed on timeout.
func probeLoginShellPath(shell string, timeout time.Duration) (string, string) {
	if shell == "" {
		return "", wrappedPathProcess
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	script := `printf '%s' "` + wrappedProbeMarkBegin + `${PATH}` + wrappedProbeMarkEnd + `"`
	cmd := exec.CommandContext(ctx, shell, "-lic", script)
	cmd.Stdin = nil
	cmd.Stderr = nil
	out := &limitedBuffer{max: wrappedProbeMaxOutput}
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
		return "", wrappedPathLoginShellTimeout
	}
	if path, ok := parseProbedPath(out.buf.String(), err == nil); ok {
		return path, wrappedPathLoginShell
	}
	return "", wrappedPathLoginShellError
}

// parseProbedPath takes the PATH between the markers, so text that rc files
// print around it is ignored. Without markers, a single clean line from a
// shell that exited 0 is accepted.
func parseProbedPath(out string, cleanExit bool) (string, bool) {
	if i := strings.LastIndex(out, wrappedProbeMarkBegin); i >= 0 {
		rest := out[i+len(wrappedProbeMarkBegin):]
		if j := strings.Index(rest, wrappedProbeMarkEnd); j >= 0 {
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

// usableWrappedDir reports whether dir may be on the agent PATH: absolute and
// not world-writable (the sticky bit does not excuse it). A directory that does
// not exist yet is kept; it cannot hold anything.
func usableWrappedDir(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	info, err := os.Stat(dir)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	return info.Mode().Perm()&0o002 == 0
}

func existingWrappedDir(dir string) bool {
	if !filepath.IsAbs(dir) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm()&0o002 == 0
}

// wrappedKnownDirs are the install dirs of the agent CLIs that exist now.
func wrappedKnownDirs(home string) []string {
	dirs := append([]string{}, wrappedSystemKnownDirs...)
	if filepath.IsAbs(home) {
		for _, rel := range []string{".local/bin", ".npm-global/bin", ".bun/bin", ".cursor/bin", ".volta/bin"} {
			dirs = append(dirs, filepath.Join(home, filepath.FromSlash(rel)))
		}
		if nvm := nvmDefaultBin(home); nvm != "" {
			dirs = append(dirs, nvm)
		}
	}
	var found []string
	for _, dir := range dirs {
		if existingWrappedDir(dir) {
			found = append(found, dir)
		}
	}
	return found
}

// nvmDefaultBin is the bin dir of the node version nvm would use in a new
// shell: the one ~/.nvm/alias/default names, else the newest installed.
func nvmDefaultBin(home string) string {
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

// wrappedAgentResolution is what one Wrapped run knows about the agent CLIs.
type wrappedAgentResolution struct {
	Path     string            // the augmented PATH
	Source   string            // one of the wrappedPath* tags
	Found    map[string]string // CLI name -> absolute path
	NotFound []string          // CLI names that did not resolve
}

// wrappedPathResolver is the agent lookup of ONE run. It probes the login
// shell at most once, the first time it needs the PATH, and reuses that
// answer for the rest of the run (detection, the ask environment, the launch
// log). Nothing is kept between resolvers: the service is long-lived, so
// every new run, and every standalone askable check, builds a fresh one and
// sees what is installed now.
type wrappedPathResolver struct {
	home   string
	getenv func(string) string

	once           sync.Once
	probed, source string
}

func newWrappedPathResolver(home string, getenv func(string) string) *wrappedPathResolver {
	return &wrappedPathResolver{home: home, getenv: getenv}
}

// loginShellPath runs the probe on first use within this resolver.
func (p *wrappedPathResolver) loginShellPath() (string, string) {
	p.once.Do(func() {
		p.probed, p.source = probeLoginShellPath(wrappedLoginShell(), wrappedProbeTimeout)
	})
	return p.probed, p.source
}

// path merges, in order and without duplicates, the process PATH, the
// login-shell PATH and the existing known install dirs. Relative, empty and
// world-writable entries are dropped.
func (p *wrappedPathResolver) path() (path, source string) {
	probed, source := p.loginShellPath()
	var dirs []string
	seen := map[string]bool{}
	add := func(dir string, ok func(string) bool) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if seen[dir] || wrapped.InDownloads(p.home, dir) || !ok(dir) {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	processPath := ""
	if p.getenv != nil {
		processPath = p.getenv("PATH")
	}
	for _, dir := range filepath.SplitList(processPath) {
		add(dir, usableWrappedDir)
	}
	for _, dir := range filepath.SplitList(probed) {
		add(dir, usableWrappedDir)
	}
	for _, dir := range wrappedKnownDirs(p.home) {
		add(dir, existingWrappedDir)
	}
	return strings.Join(dirs, string(os.PathListSeparator)), source
}

// lookup finds one of the four fixed agents on the augmented PATH. It stats
// files and reads a header; it never runs the CLI. The Fennec shim dir is
// skipped inside launcher.ResolveOriginal, so a shim never resolves to itself.
func (p *wrappedPathResolver) lookup(agent string) (string, bool) {
	if !isWrappedAskAgent(agent) || !launcher.Supported[agent] {
		return "", false
	}
	self, err := os.Executable()
	if err != nil {
		return "", false
	}
	path, _ := p.path()
	shimDir := filepath.Join(p.home, ".local", "share", "fennec", "shims")
	found, err := launcher.ResolveOriginal(agent, path, shimDir, self)
	if err != nil || !filepath.IsAbs(found) {
		return "", false
	}
	return found, true
}

// available reports whether the agent's CLI is on this Mac.
func (p *wrappedPathResolver) available(agent string) bool {
	_, ok := p.lookup(agent)
	return ok
}

// resolveAll looks all four agents up for the launch log.
func (p *wrappedPathResolver) resolveAll() wrappedAgentResolution {
	path, source := p.path()
	res := wrappedAgentResolution{Path: path, Source: source, Found: map[string]string{}}
	for _, agent := range wrappedAskAgents {
		name := agentcmd.BinaryName(agent)
		if found, ok := p.lookup(agent); ok {
			res.Found[name] = found
		} else {
			res.NotFound = append(res.NotFound, name)
		}
	}
	return res
}

// askEnv is the environment of the ask subprocess: this process's
// environment with the augmented PATH.
func (p *wrappedPathResolver) askEnv() []string {
	path, _ := p.path()
	return wrappedAskEnv(os.Environ(), path)
}

// ask runs one agent's read-only ask with this resolver's PATH.
func (p *wrappedPathResolver) ask(ctx context.Context, agent, prompt string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return runLocalAgentAskEnv(ctx, exe, agent, prompt, p.askEnv())
}

func isWrappedAskAgent(agent string) bool {
	for _, a := range wrappedAskAgents {
		if a == agent {
			return true
		}
	}
	return false
}

// wrappedAskEnv is base with PATH replaced by path.
func wrappedAskEnv(base []string, path string) []string {
	env := make([]string, 0, len(base)+1)
	for _, kv := range base {
		if !strings.HasPrefix(kv, "PATH=") {
			env = append(env, kv)
		}
	}
	return append(env, "PATH="+path)
}
