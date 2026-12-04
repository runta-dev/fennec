package cli

import (
	"context"
	"os"
	"path/filepath"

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
	home string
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
func wrappedAskEnv(base []string, path string) []string { return agentpath.ReplacePath(base, path) }
