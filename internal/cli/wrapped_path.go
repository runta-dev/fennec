package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"fennec/internal/agent"
	"fennec/internal/agentcmd"
	"fennec/internal/agentpath"
	"fennec/internal/launcher"
)

// Your Year with Agents finds agent CLIs from the fen service process. The desktop
// app starts that process through launchd with PATH=/usr/bin:/bin:/usr/sbin:
// /sbin, which misses Homebrew, npm, bun, nvm and the vendors' own install
// dirs. This file builds ONE augmented PATH, with internal/agentpath, that
// both the detection (localAgentAvailable) and the ask subprocess use. The
// merge rules (process PATH, login-shell PATH, known install dirs) live there.
// Detection only stats and reads a file header; it never runs a CLI.

// Path source tags written to wrapped-launch.log.
const (
	wrappedPathLoginShell        = agentpath.SourceLoginShell
	wrappedPathLoginShellTimeout = agentpath.SourceLoginShellTimeout
	wrappedPathLoginShellError   = agentpath.SourceLoginShellError
	wrappedPathProcess           = agentpath.SourceProcess
)

var (
	wrappedCLIHealthTimeout  = 3 * time.Second
	wrappedCodexDesktopRoots = agent.CodexDesktopAppRoots
	codexPlatformOS          = runtime.GOOS
	codexPlatformArch        = runtime.GOARCH
	errBrokenCLIInstall      = errors.New("agent CLI install is broken")
)

// wrappedAskAgents are the only agents Wrapped looks up, by Fennec id. Their
// CLI names are claude, codex, cursor-agent and pi.
var wrappedAskAgents = []string{"claude", "codex", "cursor", "pi"}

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
	home      string
	onResolve func(agent, path string)
	*agentpath.Resolver
}

func newWrappedPathResolver(home string, getenv func(string) string) *wrappedPathResolver {
	return &wrappedPathResolver{home: home, Resolver: agentpath.New(home, getenv)}
}

// path is the augmented PATH of this run and its source tag.
func (p *wrappedPathResolver) path() (path, source string) { return p.Path() }

// lookup finds one of the four fixed agents on the augmented PATH. It stats
// files and reads a header; it never runs the CLI. The Fennec shim dir is
// skipped inside launcher.ResolveOriginal, so a shim never resolves to itself.
func (p *wrappedPathResolver) lookup(agent string) (string, bool) {
	cands := p.candidates(agent)
	if len(cands) == 0 {
		return "", false
	}
	return cands[0], true
}

func (p *wrappedPathResolver) candidates(id string) []string {
	if !isWrappedAskAgent(id) || !launcher.Supported[id] {
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return nil
	}
	shimDir := filepath.Join(p.home, ".local", "share", "fennec", "shims")
	seen := map[string]bool{}
	var out []string
	addFromDir := func(dir string) {
		if !agentpath.ExistingDir(dir) || agentpath.InDownloads(p.home, dir) {
			return
		}
		found, err := launcher.ResolveOriginal(id, dir, shimDir, self)
		if err != nil || !filepath.IsAbs(found) || seen[found] {
			return
		}
		seen[found] = true
		out = append(out, found)
	}
	dirs := p.candidateDirs()
	for _, dir := range dirs {
		addFromDir(dir)
	}
	if id == "codex" {
		for _, dir := range codexPlatformDirs(out, dirs, codexPlatformOS, codexPlatformArch) {
			addFromDir(dir)
		}
		if wrappedCodexDesktopRoots != nil {
			for _, cliDir := range agent.CodexDesktopCLIDirs(wrappedCodexDesktopRoots(p.home)) {
				addFromDir(filepath.Join(cliDir, "CodexCLI.app", "Contents", "MacOS"))
			}
		}
	}
	return out
}

func (p *wrappedPathResolver) candidateDirs() []string {
	path, _ := p.path()
	seen := map[string]bool{}
	var dirs []string
	add := func(dir string) {
		if dir == "" || !filepath.IsAbs(dir) {
			return
		}
		dir = filepath.Clean(dir)
		if seen[dir] || agentpath.InDownloads(p.home, dir) || !agentpath.ExistingDir(dir) {
			return
		}
		seen[dir] = true
		dirs = append(dirs, dir)
	}
	for _, dir := range filepath.SplitList(path) {
		add(dir)
	}
	if filepath.IsAbs(p.home) {
		for _, pattern := range []string{
			".nvm/versions/node/*/bin",
			".local/share/fnm/node-versions/*/installation/bin",
			".fnm/node-versions/*/installation/bin",
			"Library/Application Support/fnm/node-versions/*/installation/bin",
		} {
			matches, _ := filepath.Glob(filepath.Join(p.home, filepath.FromSlash(pattern)))
			for _, dir := range matches {
				add(dir)
			}
		}
	}
	return dirs
}

func codexPlatformDirs(existing, dirs []string, goos, goarch string) []string {
	spec := map[string][2]string{
		"darwin/arm64": {"@openai/codex-darwin-arm64", "aarch64-apple-darwin"},
		"darwin/amd64": {"@openai/codex-darwin-x64", "x86_64-apple-darwin"},
		"linux/amd64":  {"@openai/codex-linux-x64", "x86_64-unknown-linux-musl"},
		"linux/arm64":  {"@openai/codex-linux-arm64", "aarch64-unknown-linux-musl"},
	}[goos+"/"+goarch]
	if spec[0] == "" {
		return nil
	}
	pkgParts, triple := filepath.FromSlash(spec[0]), spec[1]
	var out []string
	addPkg := func(pkgDir string) {
		out = append(out,
			filepath.Join(pkgDir, "vendor", triple, "bin"),
			filepath.Join(pkgDir, "vendor", triple, "codex"),
		)
	}
	for _, cand := range existing {
		if resolved, err := filepath.EvalSymlinks(cand); err == nil && filepath.Base(filepath.Dir(resolved)) == "bin" && filepath.Base(filepath.Dir(filepath.Dir(resolved))) == "codex" {
			pkgRoot := filepath.Dir(filepath.Dir(resolved))
			addPkg(filepath.Join(pkgRoot, "node_modules", pkgParts))
			addPkg(filepath.Join(filepath.Dir(filepath.Dir(pkgRoot)), pkgParts))
		}
	}
	for _, dir := range dirs {
		if filepath.Base(dir) != "bin" {
			continue
		}
		nm := filepath.Join(filepath.Dir(dir), "lib", "node_modules")
		addPkg(filepath.Join(nm, "@openai", "codex", "node_modules", pkgParts))
		addPkg(filepath.Join(nm, pkgParts))
	}
	return out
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

func (p *wrappedPathResolver) binaryEnv(binary string) []string {
	path, _ := p.path()
	if dir := filepath.Dir(binary); filepath.IsAbs(dir) {
		if path == "" {
			path = dir
		} else {
			path = dir + string(os.PathListSeparator) + path
		}
	}
	return wrappedAskEnv(launcher.LocalEnvironment(), path)
}

func checkCLIHealth(ctx context.Context, binary string, env []string, timeout time.Duration) bool {
	if timeout <= 0 {
		timeout = wrappedCLIHealthTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, binary, "--version")
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 500 * time.Millisecond
	return cmd.Run() == nil
}

func (p *wrappedPathResolver) resolveHealthy(ctx context.Context, agent string) (string, error) {
	cands := p.candidates(agent)
	if len(cands) == 0 {
		return "", launcher.ErrNotInstalled
	}
	for _, cand := range cands {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if checkCLIHealth(ctx, cand, p.binaryEnv(cand), wrappedCLIHealthTimeout) {
			if p.onResolve != nil {
				p.onResolve(agent, cand)
			}
			return cand, nil
		}
	}
	return "", errBrokenCLIInstall
}

// ask runs one agent's read-only ask with this resolver's PATH.
func (p *wrappedPathResolver) ask(ctx context.Context, agent, prompt string) (string, error) {
	binary, err := p.resolveHealthy(ctx, agent)
	if err != nil {
		return "", err
	}
	return runAgentAskBinary(ctx, binary, agent, prompt, p.binaryEnv(binary))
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
func wrappedAskEnv(base []string, path string) []string { return agentpath.ReplacePath(base, path) }
