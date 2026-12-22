// Package toolpath builds the PATH that Fennec gives cloud sessions and the
// services that start them.
//
// Fennec's own directories (Node.js, agent CLIs, fennec-server, user binaries) come first so
// its pinned tools win. The inherited PATH follows, then the standard language
// toolchain directories. The toolchain directories come last so a system tool
// that is already on PATH is never shadowed, and they are listed even when
// they do not exist yet, so a toolchain installed later is found without
// restarting anything.
package toolpath

import (
	"path/filepath"
	"strings"
)

// RemoteServer is a quoted shell word for clients that can connect before
// the cloud computer has been upgraded. Select the executable before running
// it so a failed operation is never replayed under the other name.
const RemoteServer = `"$HOME/.local/fennec/bin/$(if [ -x "$HOME/.local/fennec/bin/fennec-server" ]; then echo fennec-server; else echo fennec-terminal; fi)"`

// ShellExport is the PATH assignment for POSIX shell scripts that run with
// HOME set. It has the same order as Join. Fennec's directories come first
// and the toolchain directories last. An empty PATH adds no empty entry,
// which a shell reads as the current directory.
const ShellExport = `export PATH="$HOME/.local/fennec/node/bin:$HOME/.local/fennec/agents/bin:$HOME/.local/fennec/bin:$HOME/.local/bin:${PATH:+$PATH:}/usr/local/go/bin:$HOME/go/bin:$HOME/.cargo/bin"`

// FennecDirs lists Fennec's own binary directories in lookup order.
// The bin directory makes fennec-server available by name in cloud sessions.
func FennecDirs(home string) []string {
	return []string{
		filepath.Join(home, ".local/fennec/node/bin"),
		filepath.Join(home, ".local/fennec/agents/bin"),
		filepath.Join(home, ".local/fennec/bin"),
		filepath.Join(home, ".local/bin"),
	}
}

// ToolchainDirs lists where Go and Rust toolchains install their binaries.
// /usr/local/go/bin is the official Go tarball location; go and gofmt live
// there and are not on Debian's default PATH.
func ToolchainDirs(home string) []string {
	return []string{
		"/usr/local/go/bin",
		filepath.Join(home, "go/bin"),
		filepath.Join(home, ".cargo/bin"),
	}
}

// Join returns current with Fennec's directories prepended and the toolchain
// directories appended. A directory already present in current is kept where
// it is, so repeated calls do not grow the value.
func Join(home, current string) string {
	var parts []string
	seen := map[string]bool{}
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		parts = append(parts, dir)
	}
	for _, dir := range FennecDirs(home) {
		add(dir)
	}
	for _, dir := range strings.Split(current, ":") {
		add(dir)
	}
	for _, dir := range ToolchainDirs(home) {
		add(dir)
	}
	return strings.Join(parts, ":")
}
