package launcher

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// ShellTargets names the user's real shell configuration: the login shell
// from the account record and ZDOTDIR and XDG_CONFIG_HOME as that login shell
// sets them, never the daemon's own environment.
type ShellTargets struct {
	Home       string
	Shell      string
	ZDotDir    string
	XDGConfig  string
	Dispatcher string
	// Agents is the enabled agents, which alone get a shell function. Nil
	// means every supported agent (development tools and tests).
	Agents map[string]bool
}

func (t ShellTargets) agents() map[string]bool {
	if t.Agents == nil {
		return Supported
	}
	return t.Agents
}

// ShellReport is the result of one installation: files written, and files
// left alone with the reason. A skipped file is a coverage gap to report, not
// an error: the cloud handoff never depends on it.
type ShellReport struct {
	Shell   string            `json:"shell"`
	Written []string          `json:"written,omitempty"`
	Skipped map[string]string `json:"skipped,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// SupportedShell reports whether Fennec integrates with the given login shell.
func SupportedShell(shell string) bool {
	switch filepath.Base(shell) {
	case "zsh", "bash", "fish":
		return true
	}
	return false
}

// PlannedShellFiles returns the shell startup files Fennec targets for t, in
// the exact order InstallShellTargets updates them.
func PlannedShellFiles(t ShellTargets) []string {
	if !filepath.IsAbs(t.Home) {
		return nil
	}
	switch filepath.Base(t.Shell) {
	case "zsh":
		dir := t.Home
		if filepath.IsAbs(t.ZDotDir) {
			dir = t.ZDotDir
		}
		return []string{filepath.Join(dir, ".zshrc")}
	case "bash":
		profile := filepath.Join(t.Home, ".bash_profile")
		for _, candidate := range []string{".bash_profile", ".bash_login", ".profile"} {
			if _, err := os.Stat(filepath.Join(t.Home, candidate)); err == nil {
				profile = filepath.Join(t.Home, candidate)
				break
			}
		}
		return []string{filepath.Join(t.Home, ".bashrc"), profile}
	case "fish":
		return []string{fishConfigPath(t)}
	}
	return nil
}

// ShellSourceBlock returns the marked block Fennec appends to zsh/bash startup
// files to source initPath.
func ShellSourceBlock(initPath string) string {
	quote := "'" + strings.ReplaceAll(initPath, "'", "'\"'\"'") + "'"
	return "# >>> Fennec CLI integration >>>\n[ ! -r " + quote + " ] || . " + quote + "\n# <<< Fennec CLI integration <<<"
}

// InstallShellTargets writes Fennec's initializer and one guarded source
// line in each interactive startup file the shell reads.
func InstallShellTargets(t ShellTargets) ShellReport {
	report := ShellReport{Shell: filepath.Base(t.Shell), Skipped: map[string]string{}}
	if !filepath.IsAbs(t.Home) {
		report.Error = "absolute home required"
		return report
	}
	name := filepath.Base(t.Shell)
	directory := filepath.Join(t.Home, ".local/share/fennec")
	shims := filepath.Join(directory, "shims")
	if name == "fish" {
		path := fishConfigPath(t)
		if reason := ShellFileUnwritableIn(t.Home, path); reason != "" {
			report.Skipped[path] = reason
			return report
		}
		if err := installFishTargets(t, shims); err != nil {
			report.Error = err.Error()
		} else {
			report.Written = append(report.Written, path)
		}
		return report
	}
	if name != "zsh" && name != "bash" {
		report.Error = "unsupported login shell " + name
		return report
	}
	script, err := ShellIntegrationFor(name, shims, t.Dispatcher, t.agents())
	if err != nil {
		report.Error = err.Error()
		return report
	}
	if err = os.MkdirAll(directory, 0700); err != nil {
		report.Error = err.Error()
		return report
	}
	initPath := filepath.Join(directory, "shell-init.sh")
	if err = writeAtomic(initPath, []byte(script), 0600); err != nil {
		report.Error = err.Error()
		return report
	}
	created := []string{}
	for _, file := range PlannedShellFiles(t) {
		if reason := ShellFileUnwritableIn(t.Home, file); reason != "" {
			report.Skipped[file] = reason
			continue
		}
		if _, err := os.Lstat(file); os.IsNotExist(err) {
			created = append(created, file)
		}
		if err := appendShellSource(file, initPath); err != nil {
			report.Skipped[file] = err.Error()
			continue
		}
		report.Written = append(report.Written, file)
	}
	_ = recordShellFiles(t.Home, report.Written)
	_ = recordCreatedShellFiles(t.Home, created)
	return report
}

func createdShellFilesPath(home string) string {
	return filepath.Join(home, ".local/share/fennec/shell-created.json")
}

func createdShellFiles(home string) []string {
	data, err := os.ReadFile(createdShellFilesPath(home))
	if err != nil || len(data) > 65536 {
		return nil
	}
	var list []string
	_ = json.Unmarshal(data, &list)
	return list
}

func recordCreatedShellFiles(home string, added []string) error {
	if len(added) == 0 {
		return nil
	}
	seen := map[string]bool{}
	list := []string{}
	for _, item := range append(createdShellFiles(home), added...) {
		if filepath.IsAbs(item) && !seen[item] {
			seen[item] = true
			list = append(list, item)
		}
	}
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return writeAtomic(createdShellFilesPath(home), data, 0600)
}

// RemoveCreatedEmptyShellFiles removes the startup files Fennec created for
// its block once removing the block left them empty: the user had none.
func RemoveCreatedEmptyShellFiles(home string) {
	for _, path := range createdShellFiles(home) {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Size() == 0 {
			_ = os.Remove(path)
		}
	}
	_ = os.Remove(createdShellFilesPath(home))
}

// ShellFileUnwritable is why Fennec must not edit path, or "" when it may: a
// file another tool owns (a link into the Nix store), one of another user,
// one that is read-only, or a directory that can't be written.
func ShellFileUnwritable(path string) string {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
			if _, statErr := os.Stat(dir); statErr == nil {
				if syscall.Access(dir, 2) != nil {
					return "directory_read_only"
				}
				return ""
			}
			if filepath.Dir(dir) == dir {
				return "directory_read_only"
			}
		}
	}
	if err != nil {
		return "unreadable"
	}
	resolved := path
	if info.Mode()&os.ModeSymlink != 0 {
		if resolved, err = filepath.EvalSymlinks(path); err != nil {
			return "broken_link"
		}
		if strings.Contains(resolved, "/nix/store/") {
			return "managed_by_nix"
		}
		if info, err = os.Stat(resolved); err != nil {
			return "unreadable"
		}
	}
	if !info.Mode().IsRegular() {
		return "not_a_regular_file"
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && int(stat.Uid) != os.Getuid() {
		return "owned_by_another_user"
	}
	if info.Mode().Perm()&0222 == 0 || syscall.Access(resolved, 2) != nil {
		return "read_only"
	}
	return ""
}

// ShellFileUnwritableIn returns why Fennec must not edit path, including
// chezmoi-managed dotfiles under home, or "" when Fennec may write it.
func ShellFileUnwritableIn(home, path string) string {
	if reason := ShellFileUnwritable(path); reason != "" {
		return reason
	}
	if chezmoiManaged(home, path) {
		return "managed_by_chezmoi"
	}
	return ""
}

func chezmoiManaged(home, path string) bool {
	root := filepath.Join(home, ".local/share/chezmoi")
	if info, err := os.Stat(root); !filepath.IsAbs(home) || !filepath.IsAbs(path) || err != nil || !info.IsDir() {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(home), filepath.Clean(path))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return chezmoiMatch(root, strings.Split(filepath.ToSlash(rel), "/"))
}

func chezmoiMatch(dir string, parts []string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil || len(parts) == 0 {
		return false
	}
	want, last := parts[0], len(parts) == 1
	if strings.HasPrefix(want, ".") {
		want = "dot_" + want[1:]
	}
	prefixes := []string{"private_", "readonly_", "empty_", "executable_", "encrypted_", "create_", "modify_", "symlink_", "exact_", "literal_"}
	suffixes := []string{".tmpl", ".age", ".asc", ".literal"}
	for _, entry := range entries {
		name := entry.Name()
		for i := 0; i < len(prefixes); i++ {
			if trimmed, ok := strings.CutPrefix(name, prefixes[i]); ok {
				name, i = trimmed, -1
			}
		}
		for i := 0; last && i < len(suffixes); i++ {
			if trimmed, ok := strings.CutSuffix(name, suffixes[i]); ok {
				name, i = trimmed, -1
			}
		}
		if name == want && (last || entry.IsDir() && chezmoiMatch(filepath.Join(dir, entry.Name()), parts[1:])) {
			return true
		}
	}
	return false
}

func fishConfigPath(t ShellTargets) string {
	config := t.XDGConfig
	if !filepath.IsAbs(config) {
		config = filepath.Join(t.Home, ".config")
	}
	return filepath.Join(config, "fish", "conf.d", "fennec.fish")
}

func installFishTargets(t ShellTargets, shims string) error {
	path := fishConfigPath(t)
	if reason := ShellFileUnwritable(path); reason != "" && reason != "directory_read_only" {
		return fmt.Errorf("%s", reason)
	}
	script, err := ShellIntegrationFor("fish", shims, t.Dispatcher, t.agents())
	if err != nil {
		return err
	}
	if data, err := os.ReadFile(path); err == nil && !strings.HasPrefix(string(data), "# Fennec CLI integration\n") {
		return fmt.Errorf("refusing to replace unmanaged fish configuration")
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err = writeAtomic(path, []byte(script), 0600); err != nil {
		return err
	}
	return recordShellFiles(t.Home, []string{path})
}
