package runtime

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// TerminalEnvKeys is the allowlist of local terminal identity variables
// forwarded to cloud sessions and herdr-core so agents see the real outer
// terminal (for example Apple_Terminal instead of herdr-core's default
// ghostty + truecolor). Local paths and sockets (such as GHOSTTY_RESOURCES_DIR,
// WEZTERM_EXECUTABLE, VSCODE_IPC_HOOK_CLI) are intentionally excluded.
var TerminalEnvKeys = map[string]bool{
	"TERM":                 true,
	"TERM_PROGRAM":         true,
	"TERM_PROGRAM_VERSION": true,
	"COLORTERM":            true,
	"LC_TERMINAL":          true,
	"LC_TERMINAL_VERSION":  true,
	"ITERM_SESSION_ID":     true,
	"KITTY_WINDOW_ID":      true,
	"KITTY_PID":            true,
	"WEZTERM_PANE":         true,
	"VSCODE_INJECTION":     true,
	"WT_SESSION":           true,
	"KONSOLE_VERSION":      true,
	"VTE_VERSION":          true,
	"ZED_TERM":             true,
	"ALACRITTY_WINDOW_ID":  true,
	"XTERM_VERSION":        true,
	"__CFBundleIdentifier": true,
}

var termNamePattern = regexp.MustCompile(`^[A-Za-z0-9+._-]{1,64}$`)

const maxTerminalEnvValue = 256

// CaptureLocalTerminalEnv snapshots the local terminal's identity variables.
func CaptureLocalTerminalEnv() map[string]string {
	return CaptureTerminalEnv(os.LookupEnv)
}

// CaptureTerminalEnv snapshots allowlisted terminal identity variables using
// lookup. TERM_PROGRAM and COLORTERM are always included (empty when unset)
// because herdr-core otherwise injects TERM_PROGRAM=ghostty and
// COLORTERM=truecolor, which causes agents to send Kitty probes and 24-bit
// color to terminals like Apple_Terminal that do not support them.
func CaptureTerminalEnv(lookup func(string) (string, bool)) map[string]string {
	out := make(map[string]string, 4)
	for key := range TerminalEnvKeys {
		value, ok := lookup(key)
		if !ok {
			if key == "TERM_PROGRAM" || key == "COLORTERM" {
				out[key] = ""
			}
			continue
		}
		if !validTerminalEnvValue(key, value) {
			if key == "TERM_PROGRAM" || key == "COLORTERM" {
				out[key] = ""
			}
			continue
		}
		if value == "" && key != "TERM_PROGRAM" && key != "COLORTERM" {
			continue
		}
		out[key] = value
	}
	return out
}

func validTerminalEnvValue(key, value string) bool {
	if len(value) > maxTerminalEnvValue || strings.ContainsAny(value, "\x00\r\n") {
		return false
	}
	if key == "TERM" && value != "" && !termNamePattern.MatchString(value) {
		return false
	}
	return true
}

// ValidateTerminalEnv rejects non-allowlisted keys or malformed values.
func ValidateTerminalEnv(env map[string]string) error {
	if len(env) > len(TerminalEnvKeys) {
		return fmt.Errorf("too many terminal environment variables")
	}
	for key, value := range env {
		if !TerminalEnvKeys[key] || !validTerminalEnvValue(key, value) {
			return fmt.Errorf("invalid terminal environment variable")
		}
	}
	return nil
}

// SanitizeTerminalEnv returns a clean copy containing only valid allowlisted
// terminal identity variables, or nil when none are present.
func SanitizeTerminalEnv(env map[string]string) map[string]string {
	if len(env) == 0 {
		return nil
	}
	out := make(map[string]string, len(env))
	for key, value := range env {
		if TerminalEnvKeys[key] && validTerminalEnvValue(key, value) {
			out[key] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// resolveCloudTerminalEnv prepares TerminalEnv for a cloud herdr-core session.
// If the client's TERM (e.g. xterm-ghostty, xterm-kitty) has no terminfo entry
// on the cloud host, TERM falls back to xterm-256color while TERM_PROGRAM,
// COLORTERM, and other identity variables stay intact.
func resolveCloudTerminalEnv(env map[string]string, hasTerminfo func(string) bool) map[string]string {
	clean := SanitizeTerminalEnv(env)
	if len(clean) == 0 {
		return nil
	}
	if termName := clean["TERM"]; termName != "" && hasTerminfo != nil && !hasTerminfo(termName) {
		clean["TERM"] = "xterm-256color"
	}
	return clean
}

// terminfoExists checks standard terminfo directories on the current host.
func terminfoExists(name string) bool {
	if !termNamePattern.MatchString(name) || strings.Contains(name, "/") || name == "." || name == ".." {
		return false
	}
	dirs := []string{}
	if custom := os.Getenv("TERMINFO"); custom != "" {
		dirs = append(dirs, custom)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		dirs = append(dirs, filepath.Join(home, ".terminfo"))
	}
	dirs = append(dirs, "/etc/terminfo", "/lib/terminfo", "/usr/share/terminfo")
	first := name[:1]
	firstHex := fmt.Sprintf("%x", name[0])
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, first, name)); err == nil {
			return true
		}
		if _, err := os.Stat(filepath.Join(dir, firstHex, name)); err == nil {
			return true
		}
	}
	return false
}

// MergeTerminalEnv applies sanitized terminal identity variables onto base,
// replacing existing entries for the same keys.
func MergeTerminalEnv(base []string, extra map[string]string) []string {
	clean := SanitizeTerminalEnv(extra)
	if len(clean) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(clean))
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if ok && TerminalEnvKeys[key] {
			if _, override := clean[key]; override {
				continue
			}
		}
		out = append(out, entry)
	}
	for _, key := range slices.Sorted(maps.Keys(clean)) {
		out = append(out, key+"="+clean[key])
	}
	return out
}
