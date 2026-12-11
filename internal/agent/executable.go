package agent

import (
	"bytes"
	"fennec/internal/agentcmd"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// originalExecutable never runs a launcher to discover what it wraps.
func originalExecutable(home, candidate string) bool {
	info, err := os.Stat(candidate)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return false
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return false
	}
	if agentcmd.IsClaudeDesktopPath(candidate) || agentcmd.IsClaudeDesktopPath(resolved) {
		return false
	}
	shim := filepath.Join(home, ".local/share/fennec/shims")
	if dir, err := filepath.EvalSymlinks(shim); err == nil && filepath.Dir(resolved) == dir {
		return false
	}
	if self, err := os.Executable(); err == nil {
		if executable, err := os.Stat(self); err == nil && os.SameFile(info, executable) {
			return false
		}
	}
	file, err := os.Open(candidate)
	if err != nil {
		return false
	}
	defer file.Close()
	header := make([]byte, 128)
	n, err := file.Read(header)
	if err != nil && err != io.EOF {
		return false
	}
	return !bytes.Contains(header[:n], []byte("# Fennec managed launcher v1\n"))
}

// EntryPath returns the PATH entry itself, not its resolved package binary.
func EntryPath(id string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if id == "grok" {
		path := filepath.Join(home, ".grok/bin/grok")
		if originalExecutable(home, path) {
			return path, nil
		}
	}
	for _, dir := range searchPaths(home) {
		if !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, agentcmd.BinaryName(id))
		if originalExecutable(home, candidate) {
			return candidate, nil
		}
	}
	return "", os.ErrNotExist
}

// ManagedEntryPaths includes inactive toolchain versions, not only the first
// executable currently on PATH. Sidecars identify entries owned by Fennec.
func ManagedEntryPaths(home string) []string {
	seen := map[string]bool{}
	var result []string
	for _, dir := range searchPaths(home) {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, id := range []string{"claude", "codex", "pi", "opencode", "kimi", "zcode", "cursor", "grok", "agy"} {
			path := filepath.Join(dir, agentcmd.BinaryName(id))
			if seen[path] {
				continue
			}
			seen[path] = true
			if _, err := os.Lstat(path + ".fennec-original.json"); err == nil {
				result = append(result, path)
			}
		}
	}
	return result
}

// ExecutableSearchPath includes the supported user toolchain locations even
// when a GUI LaunchAgent inherits only the system PATH.
func ExecutableSearchPath(home string) string {
	return strings.Join(searchPaths(home), string(os.PathListSeparator))
}
