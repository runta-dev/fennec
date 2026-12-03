package launcher

import (
	"errors"
	"fennec/internal/agentpath"
	"fmt"
	"os"
	"path/filepath"
)

// originalNotFound is "no such CLI on this PATH", as opposed to a CLI that
// was found but could not be used. Only it triggers the augmented PATH.
type originalNotFound struct{ name string }

func (e originalNotFound) Error() string {
	return fmt.Sprintf("original %s executable not found outside Fennec shims", e.name)
}

// Launch callers that may need the augmented PATH, as written to agent-path.log.
const (
	CallerExecLocal   = "exec-local"
	CallerCursorAlias = "cursor-alias"
	CallerRunAgent    = "run-agent"
)

// Resolved is where an agent CLI was found.
type Resolved struct {
	// Original is the absolute path of the CLI.
	Original string
	// Cursor is true when the resolved `agent` is Cursor's CLI (alias only).
	Cursor bool
	// ChildPath is the augmented PATH the CLI must run with. It is "" when the
	// process PATH was enough, and then the environment stays untouched.
	ChildPath string
}

// Env is base with PATH replaced by the augmented one, when there is one.
func (r Resolved) Env(base []string) []string {
	if r.ChildPath == "" {
		return base
	}
	return agentpath.ReplacePath(base, r.ChildPath)
}

// resolveWithFallback looks the CLI up with the process PATH exactly as before.
// Only when that finds no CLI does it build the augmented PATH (login-shell
// probe, then known install dirs) and look again. Detection only stats files
// and reads a header; no CLI is ever run. Each call has its own Resolver, so
// nothing is cached and nothing probes when the process PATH was enough.
func resolveWithFallback(caller, agent, home string, find func(path string) (Resolved, error)) (Resolved, error) {
	resolved, err := find(os.Getenv("PATH"))
	var missing originalNotFound
	if err == nil || !errors.As(err, &missing) {
		return resolved, err
	}
	path, source := agentpath.New(home, os.Getenv).Path()
	record := agentpath.Record{Caller: caller, Agent: agent, PathSource: source}
	if fallback, ferr := find(path); ferr == nil {
		fallback.ChildPath = path
		record.Resolved = fallback.Original
		agentpath.AppendLog(home, record)
		return fallback, nil
	}
	record.NotFound = true
	agentpath.AppendLog(home, record)
	return Resolved{}, err
}

// ResolveOriginalFallback is ResolveOriginal for the launch paths that start
// from a possibly minimal process PATH. caller is one of the Caller tags.
func ResolveOriginalFallback(caller, agent, home, shimDir, self string) (Resolved, error) {
	return resolveWithFallback(caller, agent, home, func(path string) (Resolved, error) {
		original, err := ResolveOriginal(agent, path, shimDir, self)
		return Resolved{Original: original}, err
	})
}

// ResolveCursorAliasFallback is ResolveCursorAlias with the same fallback. A
// found `agent` that is another vendor's CLI is an answer, not a miss.
func ResolveCursorAliasFallback(home, shimDir, self string) (Resolved, error) {
	return resolveWithFallback(CallerCursorAlias, "cursor", home, func(path string) (Resolved, error) {
		original, cursor, err := ResolveCursorAlias(path, shimDir, self)
		return Resolved{Original: original, Cursor: cursor}, err
	})
}

// PrepareLocal resolves agent for ExecLocal without exec'ing it: the CLI path
// and the environment it runs with. LocalAgentEnvironment is the base; only
// PATH changes, and only when the augmented PATH found the CLI.
func PrepareLocal(agent, home, shimDir, self string) (original string, env []string, err error) {
	resolved, err := ResolveOriginalFallback(CallerExecLocal, agent, home, shimDir, self)
	if err != nil {
		if Supported[agent] {
			return "", nil, notInstalled(agent)
		}
		return "", nil, err
	}
	env, err = LocalAgentEnvironment(agent)
	if err != nil {
		return "", nil, err
	}
	return resolved.Original, resolved.Env(env), nil
}

// userHome is the home for the known install dirs; "" when there is none,
// which leaves only the machine-wide dirs.
func userHome() string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return home
}
