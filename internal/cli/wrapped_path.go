package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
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
	selfInfo, _ := os.Stat(self)
	var shimDir, shim string
	if filepath.IsAbs(p.home) {
		shimDir = filepath.Clean(filepath.Join(p.home, ".local", "share", "fennec", "shims"))
		shim, _ = filepath.EvalSymlinks(shimDir)
	}
	name := agentcmd.BinaryName(id)
	seenPaths := map[string]bool{}
	var seenInfos []os.FileInfo
	var out []string

	validFile := func(path string) (os.FileInfo, bool) {
		if !filepath.IsAbs(path) || agentpath.InDownloads(p.home, path) || !agentpath.ExistingDir(filepath.Dir(path)) {
			return nil, false
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
			return nil, false
		}
		if selfInfo != nil && os.SameFile(selfInfo, info) {
			return nil, false
		}
		if name == "claude" {
			resolved, evalErr := filepath.EvalSymlinks(path)
			if agentcmd.IsClaudeDesktopPath(path) || (evalErr == nil && agentcmd.IsClaudeDesktopPath(resolved)) {
				return nil, false
			}
		}
		return info, true
	}

	addCandidate := func(candidate string) {
		dir := filepath.Clean(filepath.Dir(candidate))
		if shimDir != "" {
			if dir == shimDir {
				return
			}
			if resolvedDir, err := filepath.EvalSymlinks(dir); err == nil && shim != "" && resolvedDir == shim {
				return
			}
		}
		info, ok := validFile(candidate)
		if !ok {
			return
		}
		original, err := launcher.OriginalEntry(candidate)
		if err != nil {
			return
		}
		if original != candidate {
			if info, ok = validFile(original); !ok {
				return
			}
		}
		clean := filepath.Clean(original)
		resolved, _ := filepath.EvalSymlinks(original)
		if seenPaths[clean] || (resolved != "" && seenPaths[resolved]) {
			return
		}
		for _, prev := range seenInfos {
			if os.SameFile(prev, info) {
				return
			}
		}
		seenPaths[clean] = true
		if resolved != "" {
			seenPaths[resolved] = true
		}
		seenInfos = append(seenInfos, info)
		out = append(out, original)
	}

	dirs := p.candidateDirs()
	for _, dir := range dirs {
		addCandidate(filepath.Join(dir, name))
	}
	if id == "codex" {
		for _, cand := range codexPlatformCandidates(out, dirs, codexPlatformOS, codexPlatformArch) {
			addCandidate(cand)
		}
		if wrappedCodexDesktopRoots != nil {
			for _, cliDir := range agent.CodexDesktopCLIDirs(wrappedCodexDesktopRoots(p.home)) {
				addCandidate(filepath.Join(cliDir, "CodexCLI.app", "Contents", "MacOS", "codex"))
				addCandidate(filepath.Join(cliDir, "bin", "codex"))
				addCandidate(filepath.Join(filepath.Dir(cliDir), "codex"))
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
		for _, root := range []struct {
			base   string
			suffix []string
		}{
			{filepath.Join(p.home, ".nvm", "versions", "node"), []string{"bin"}},
			{filepath.Join(p.home, ".local", "share", "fnm", "node-versions"), []string{"installation", "bin"}},
			{filepath.Join(p.home, ".fnm", "node-versions"), []string{"installation", "bin"}},
			{filepath.Join(p.home, "Library", "Application Support", "fnm", "node-versions"), []string{"installation", "bin"}},
			{filepath.Join(p.home, ".volta", "tools", "image", "node"), []string{"bin"}},
		} {
			for _, dir := range sortedVersionDirs(root.base, root.suffix...) {
				add(dir)
			}
		}
	}
	return dirs
}

func sortedVersionDirs(root string, suffix ...string) []string {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool { return compareVersionNames(names[j], names[i]) })
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		dirs = append(dirs, filepath.Join(append([]string{root, name}, suffix...)...))
	}
	return dirs
}

func compareVersionNames(a, b string) bool {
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
	return a < b
}

func codexPlatformCandidates(existing, dirs []string, goos, goarch string) []string {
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
			filepath.Join(pkgDir, "vendor", triple, "bin", "codex"),
			filepath.Join(pkgDir, "vendor", triple, "codex", "codex"),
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

func redactHomePath(path, home string) string {
	if path == "" || home == "" {
		return path
	}
	sep := string(filepath.Separator)
	homes := []string{filepath.Clean(home)}
	if resolved, err := filepath.EvalSymlinks(home); err == nil && resolved != "" && resolved != homes[0] {
		homes = append(homes, filepath.Clean(resolved))
	}
	for _, h := range homes {
		if h == "" || h == sep {
			continue
		}
		if path == h {
			return "~"
		}
		if strings.HasPrefix(path, h+sep) {
			return "~" + path[len(h):]
		}
	}
	return path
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
