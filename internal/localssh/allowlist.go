package localssh

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// User overrides of auto-review denials, like turning a denied app back on in
// macOS Privacy settings: the user allows a command from the Activity list and
// the same or equivalent command from the same paired device then runs without
// review. Grants are keyed by hashes of device and command (and normalized
// action segments), so the store never holds the raw command, and are cleared
// together with device trust.

const allowListFile = "allowed_commands.json"

var allowListMu sync.Mutex

// GrantKey identifies one exact command from one paired device.
func GrantKey(fingerprint, command string) string {
	if fingerprint == "" || command == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(fingerprint + "\n" + command))
	return hex.EncodeToString(sum[:])
}

func segmentGrantKey(fingerprint, cwd, action string) string {
	if fingerprint == "" || action == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(fingerprint + "\nseg\n" + cwd + "\n" + action))
	return hex.EncodeToString(sum[:])
}

// GrantKeys returns the exact grant key plus normalized action-segment keys so
// an allowed command also covers equivalent retries (e.g. different whitespace,
// benign non-interactive env prefixes, `set -e`, `cd <dir> &&` vs `git -C`,
// `refs/heads/X:refs/heads/X` vs `X`, or retrying a single already-allowed
// action from a compound command).
func GrantKeys(fingerprint, command string) []string {
	exact := GrantKey(fingerprint, command)
	if exact == "" {
		return nil
	}
	keys := []string{exact}
	seen := map[string]bool{exact: true}
	for _, seg := range actionSegments(command) {
		key := segmentGrantKey(fingerprint, seg.cwd, seg.action)
		if key != "" && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	return keys
}

func readAllowList(directory string) (map[string]bool, error) {
	allowed := map[string]bool{}
	data, err := os.ReadFile(filepath.Join(directory, allowListFile))
	if errors.Is(err, os.ErrNotExist) {
		return allowed, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(data, &allowed) != nil {
		return nil, fmt.Errorf("invalid allow list")
	}
	return allowed, nil
}

// Granted reports whether the user allowed this grant key.
func Granted(directory, key string) bool {
	if directory == "" || key == "" {
		return false
	}
	allowListMu.Lock()
	defer allowListMu.Unlock()
	allowed, err := readAllowList(directory)
	return err == nil && allowed[key]
}

// GrantedEntry reports whether an audited refusal has been allowed by the user,
// either directly by its exact key or because all of its action-segment keys
// are already granted.
func GrantedEntry(directory, exact string, grantKeys []string) bool {
	if directory == "" || (exact == "" && len(grantKeys) == 0) {
		return false
	}
	allowListMu.Lock()
	defer allowListMu.Unlock()
	allowed, err := readAllowList(directory)
	if err != nil {
		return false
	}
	if exact != "" && allowed[exact] {
		return true
	}
	segCount := 0
	for _, k := range grantKeys {
		if k == "" || k == exact {
			continue
		}
		segCount++
		if !allowed[k] {
			return false
		}
	}
	return segCount > 0
}

// GrantedCommand reports whether the user allowed this command (exact match or
// every normalized action segment covered by prior grants for this device).
func GrantedCommand(directory, fingerprint, command string) bool {
	exact := GrantKey(fingerprint, command)
	if directory == "" || exact == "" {
		return false
	}
	allowListMu.Lock()
	defer allowListMu.Unlock()
	allowed, err := readAllowList(directory)
	if err != nil {
		return false
	}
	if allowed[exact] {
		return true
	}
	segs := actionSegments(command)
	if len(segs) == 0 {
		return false
	}
	for _, seg := range segs {
		if !allowed[segmentGrantKey(fingerprint, seg.cwd, seg.action)] {
			return false
		}
	}
	return true
}

// AllowGrant records the user's decision to allow a previously refused command.
func AllowGrant(directory, key string) error {
	return AllowGrants(directory, key)
}

// AllowGrants records one or more grant keys atomically.
func AllowGrants(directory string, keys ...string) error {
	if directory == "" || len(keys) == 0 {
		return fmt.Errorf("invalid grant")
	}
	valid := make([]string, 0, len(keys))
	for _, key := range keys {
		if len(key) != sha256.Size*2 {
			return fmt.Errorf("invalid grant")
		}
		valid = append(valid, key)
	}
	allowListMu.Lock()
	defer allowListMu.Unlock()
	allowed, err := readAllowList(directory)
	if err != nil {
		return err
	}
	for _, key := range valid {
		allowed[key] = true
	}
	data, _ := json.Marshal(allowed)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, "allow-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(directory, allowListFile))
}

func clearAllowList(directory string) error {
	allowListMu.Lock()
	defer allowListMu.Unlock()
	err := os.Remove(filepath.Join(directory, allowListFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

type actionSegment struct {
	cwd    string
	action string
}

var benignEnvVars = map[string]bool{
	"GIT_TERMINAL_PROMPT": true,
	"PAGER":               true,
	"GIT_PAGER":           true,
	"GH_PROMPT_DISABLED":  true,
	"GH_PAGER":            true,
	"CI":                  true,
	"NO_COLOR":            true,
	"CLICOLOR":            true,
	"TERM":                true,
	"LANG":                true,
	"LC_ALL":              true,
}

func actionSegments(command string) []actionSegment {
	rawSegs := splitCommandChain(command)
	var out []actionSegment
	cwd := ""
	for _, raw := range rawSegs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if hasComplexShellOps(trimmed) {
			out = append(out, actionSegment{cwd: cwd, action: normalizeWhitespace(trimmed)})
			continue
		}
		words, ok := splitShellWords(trimmed)
		if !ok || len(words) == 0 {
			out = append(out, actionSegment{cwd: cwd, action: normalizeWhitespace(trimmed)})
			continue
		}
		if isBoilerplateSegment(words) {
			continue
		}
		if words[0] == "cd" && len(words) == 2 && !strings.HasPrefix(words[1], "-") {
			cwd = filepath.Clean(words[1])
			continue
		}
		if isReadOnlyTestSegment(words) {
			continue
		}
		segCwd, norm := normalizeActionWords(cwd, words)
		if norm != "" {
			out = append(out, actionSegment{cwd: segCwd, action: norm})
		}
	}
	return out
}

// splitCommandChain splits a shell command on top-level `&&`, `;`, and newlines,
// preserving quotes and subshells intact.
func splitCommandChain(s string) []string {
	var parts []string
	start := 0
	inSingle, inDouble := false, false
	parenDepth := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\\':
			if i+1 < len(s) {
				i++
			}
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case ';', '\n':
			if parenDepth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		case '&':
			if parenDepth == 0 && i+1 < len(s) && s[i+1] == '&' {
				parts = append(parts, s[start:i])
				i++
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

// hasComplexShellOps reports whether a segment uses pipes, OR-chains,
// backgrounding, or redirections outside quotes.
func hasComplexShellOps(s string) bool {
	inSingle, inDouble := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if inDouble {
			if c == '\\' && i+1 < len(s) {
				i++
				continue
			}
			if c == '"' {
				inDouble = false
			}
			continue
		}
		switch c {
		case '\\':
			if i+1 < len(s) {
				i++
			}
		case '\'':
			inSingle = true
		case '"':
			inDouble = true
		case '|', '&', '>', '<':
			return true
		}
	}
	return false
}

func splitShellWords(s string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	inWord := false
	flush := func() {
		if inWord {
			words = append(words, cur.String())
			cur.Reset()
			inWord = false
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case ' ', '\t':
			flush()
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			cur.WriteString(s[i+1 : i+1+end])
			i += end + 1
			inWord = true
		case '"':
			i++
			closed := false
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					cur.WriteByte(s[i+1])
					i += 2
					continue
				}
				if s[i] == '"' {
					closed = true
					break
				}
				cur.WriteByte(s[i])
				i++
			}
			if !closed {
				return nil, false
			}
			inWord = true
		case '\\':
			if i+1 < len(s) {
				cur.WriteByte(s[i+1])
				i++
			}
			inWord = true
		default:
			cur.WriteByte(c)
			inWord = true
		}
	}
	flush()
	return words, true
}

func normalizeWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func isBoilerplateSegment(words []string) bool {
	switch words[0] {
	case "true", ":":
		return len(words) == 1
	case "set":
		for _, arg := range words[1:] {
			if arg == "-o" || arg == "pipefail" || arg == "errexit" || arg == "nounset" {
				continue
			}
			if strings.HasPrefix(arg, "-") && len(arg) > 1 && strings.Trim(arg[1:], "euo") == "" {
				continue
			}
			return false
		}
		return len(words) > 1
	}
	return false
}

func isReadOnlyTestSegment(words []string) bool {
	if words[0] != "test" && words[0] != "[" {
		return false
	}
	for _, w := range words[1:] {
		if strings.Contains(w, "`") {
			return false
		}
		for rest := w; ; {
			idx := strings.Index(rest, "$(")
			if idx < 0 {
				break
			}
			rest = rest[idx+2:]
			end := strings.IndexByte(rest, ')')
			if end < 0 {
				return false
			}
			inner := strings.TrimSpace(rest[:end])
			if !isReadOnlyGitQuery(inner) {
				return false
			}
			rest = rest[end+1:]
		}
	}
	return true
}

func isReadOnlyGitQuery(s string) bool {
	fields := strings.Fields(s)
	if len(fields) < 2 || fields[0] != "git" {
		return false
	}
	i := 1
	for i < len(fields)-1 && fields[i] == "-C" {
		i += 2
	}
	if i >= len(fields) {
		return false
	}
	switch fields[i] {
	case "rev-parse", "remote", "branch", "status", "symbolic-ref", "show-ref":
		return true
	}
	return false
}

func normalizeActionWords(cwd string, words []string) (string, string) {
	// Strip benign non-interactive env prefixes like GIT_TERMINAL_PROMPT=0.
	i := 0
	for i < len(words) {
		k, _, ok := strings.Cut(words[i], "=")
		if !ok || !benignEnvVars[k] {
			break
		}
		i++
	}
	words = words[i:]
	if len(words) == 0 {
		return cwd, ""
	}
	if words[0] == "env" {
		j := 1
		for j < len(words) {
			k, _, ok := strings.Cut(words[j], "=")
			if !ok || !benignEnvVars[k] {
				break
			}
			j++
		}
		if j < len(words) && j > 1 {
			words = words[j:]
		}
	}
	// Normalize `git -C <dir> ...` into cwd=<dir> + `git ...`.
	if words[0] == "git" && len(words) >= 3 && words[1] == "-C" {
		dir := words[2]
		if !filepath.IsAbs(dir) && cwd != "" {
			dir = filepath.Join(cwd, dir)
		}
		cwd = filepath.Clean(dir)
		words = append([]string{"git"}, words[3:]...)
	}
	// Normalize `git push <remote> refs/heads/<b1>:refs/heads/<b1>` -> `git push <remote> <b1>`.
	if words[0] == "git" && len(words) >= 4 && words[1] == "push" {
		out := make([]string, len(words))
		copy(out, words)
		for k := 2; k < len(out); k++ {
			if src, dst, ok := strings.Cut(out[k], ":"); ok && src == dst && strings.HasPrefix(src, "refs/heads/") {
				out[k] = strings.TrimPrefix(src, "refs/heads/")
			}
		}
		words = out
	}
	return cwd, strings.Join(words, " ")
}
