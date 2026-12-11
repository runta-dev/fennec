// Package launcher owns local CLI interception. No original binary is replaced.
package launcher

import (
	"errors"
	agents "fennec/internal/agentcmd"
	"fennec/internal/setup"
	"fmt"
	"golang.org/x/term"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var Supported = map[string]bool{"claude": true, "codex": true, "pi": true, "opencode": true, "kimi": true, "zcode": true, "cursor": true, "grok": true, "agy": true}

// ShellAgent is a plain login shell on the cloud computer, started like an
// agent session (Desktop's sidebar Sessions +, Terminal; FEN-749). It is not
// a Supported agent: no shims, entries or Mac launches.
const ShellAgent = "shell"

// Attachable: a session of this agent can be listed and attached.
func Attachable(agent string) bool { return Supported[agent] || agent == ShellAgent }

// ResolveOriginal excludes the shim directory and every alias of the running
// executable, including symlinks and hard links. Relative PATH entries are
// deliberately excluded to avoid executing a project-local impersonator.
func ResolveOriginal(agent, path, shimDir, self string) (string, error) {
	if !Supported[agent] {
		return "", fmt.Errorf("unsupported agent %q", agent)
	}
	return resolveCommand(agents.BinaryName(agent), path, shimDir, self)
}

// ResolveCursorAlias finds the `agent` the shell would run without Fennec and
// reports whether it is Cursor's CLI.
func ResolveCursorAlias(path, shimDir, self string) (original string, cursor bool, err error) {
	original, err = resolveCommand(agents.CursorAlias, path, shimDir, self)
	return original, err == nil && agents.IsCursorCLI(original), err
}

func resolveCommand(name, path, shimDir, self string) (string, error) {
	selfInfo, _ := os.Stat(self)
	shim, _ := filepath.EvalSymlinks(shimDir)
	for _, directory := range filepath.SplitList(path) {
		if !filepath.IsAbs(directory) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(directory)
		if err != nil {
			continue
		}
		if resolved == shim || filepath.Clean(directory) == filepath.Clean(shimDir) {
			continue
		}
		candidate := filepath.Join(directory, name)
		info, err := os.Stat(candidate)
		if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
			continue
		}
		if selfInfo != nil && os.SameFile(selfInfo, info) {
			continue
		}
		if name == "claude" {
			resolvedCandidate, evalErr := filepath.EvalSymlinks(candidate)
			if agents.IsClaudeDesktopPath(candidate) || (evalErr == nil && agents.IsClaudeDesktopPath(resolvedCandidate)) {
				continue
			}
		}
		original, err := OriginalEntry(candidate)
		if errors.Is(err, errManagedLauncher) {
			continue
		}
		return original, err
	}
	return "", originalNotFound{name}
}

// BeforeLocalExec observes interactive local dispatch; arguments stay on-device.
var BeforeLocalExec func(string, []string)

func ExecLocal(agent string, args []string, shimDir string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	original, env, err := PrepareLocal(agent, userHome(), shimDir, self)
	if err != nil {
		return err
	}
	if BeforeLocalExec != nil {
		BeforeLocalExec(agent, args)
	}
	// exec replaces the launcher: terminal, signal behavior, cwd and exit code
	// remain the original CLI's rather than being reimplemented in a wrapper.
	return syscall.Exec(original, append([]string{original}, args...), env)
}

func LocalAgentEnvironment(agent string) ([]string, error) {
	env := LocalEnvironment()
	if agent == "zcode" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		values, err := setup.ZCodeLocalEnvironment(home)
		if err != nil {
			return nil, err
		}
		env = append(env, values...)
	}
	return env, nil
}

// LocalEnvironment is this process's environment for an agent run on this
// Mac, marked as dispatched so the agent's own subprocesses that start an
// agent stay local instead of reaching the cloud computer.
func LocalEnvironment() []string {
	return localEnvironment(os.Environ(), term.IsTerminal(int(os.Stdout.Fd())))
}

func localEnvironment(source []string, interactive bool) []string {
	// Existing Desktop shells may predate the GUI launch environment fix. Repair
	// agent color without changing the routing decision or noninteractive output.
	desktop := false
	for _, value := range source {
		if value == "HC_SESSION=fennec" {
			desktop = true
		}
	}
	env := make([]string, 0, len(source)+1)
	for _, value := range source {
		if strings.HasPrefix(value, "FENNEC_LAUNCH_MODE=") || strings.HasPrefix(value, DispatchedEnv+"=") {
			continue
		}
		if desktop && interactive && strings.HasPrefix(value, "NO_COLOR=") {
			continue
		}
		env = append(env, value)
	}
	return append(env, DispatchedEnv+"=1")
}
