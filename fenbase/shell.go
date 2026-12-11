package fenbase

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// The central machine's shell (FEN-1235). Harnesses use their own Bash/Shell
// tool, but the sandbox only contains a subset of commands: ssh and scp to
// reach machines, fenbase to manage them, and common file tools for the
// workspace. Everything else (compilers, interpreters, package managers,
// tests) is absent, and bash's command_not_found_handle tells the agent to
// run it on a machine over SSH. The boundary is the mount namespace: the
// allowlisted binaries are bound read-only at /usr/bin/<name>, the workspace,
// session home and /tmp are mounted noexec, and execveat is refused, so a
// program the agent writes cannot run either.

// ShellTools are the commands harnesses can run on the central machine. Tools
// missing on the host are skipped.
var ShellTools = []string{
	"bash", "sh", "ssh", "scp", "sftp",
	"cat", "ls", "head", "tail", "less", "grep", "egrep", "fgrep", "rg", "find", "sed", "awk",
	"sort", "uniq", "wc", "cut", "tr", "paste", "comm", "nl", "column", "diff", "cmp", "patch",
	"cp", "mv", "rm", "mkdir", "rmdir", "touch", "ln", "chmod", "stat", "file", "du", "tree",
	"basename", "dirname", "realpath", "readlink", "mktemp", "tee", "xargs",
	"tar", "gzip", "gunzip", "zcat", "base64", "sha256sum", "md5sum", "od", "xxd", "jq",
	"echo", "printf", "true", "false", "test", "pwd", "env", "which", "date", "sleep", "id", "uname",
}

// The sandbox paths of the shell's fixed parts.
const (
	shellRC          = "/etc/fenbase/bashrc"
	sandboxAgentSock = "/run/fenbase/ssh-agent.sock"
	sandboxFenbase   = "/usr/bin/fenbase"
)

// MachineGuidance is the text each harness receives (system prompt where the
// harness accepts one, MCP server instructions otherwise).
const MachineGuidance = `Fenbase: this central machine runs your agent loop and holds the workspace (your working directory, read and write it with your own file tools). Your shell here is limited to ssh, scp, fenbase and file tools (cat, ls, grep, find, sed, awk, ...); builds, tests, interpreters and package managers are not available. Run that work on a machine over SSH:
  fenbase machine ls            # machines you can use; they are the Host entries in ~/.ssh/config
  ssh <machine> '<command>'     # run a command there
  fenbase machine new <name>    # get a Runta cloud computer (ready in about 15 seconds); then ssh <name> '...'
  fenbase machine renew <name> [minutes]; fenbase machine rm <name>   # extend or release it when done
Each machine has its own filesystem: copy files with scp or fetch them there (for example git clone); nothing comes back into the workspace unless you copy it.`

// shellTool finds an allowlisted command on the host and returns the file to
// bind (symlinks resolved, so /usr/bin/awk binds mawk or gawk).
func shellTool(name string) string {
	for _, directory := range []string{"/usr/bin", "/bin", "/usr/local/bin"} {
		path, err := filepath.EvalSymlinks(filepath.Join(directory, name))
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Mode()&0111 != 0 {
			return path
		}
	}
	return ""
}

// guidanceScript is sourced by every bash the harness starts (BASH_ENV for
// non-interactive shells, /etc/bash.bashrc and /etc/profile otherwise).
func guidanceScript(tools []string) string {
	return fmt.Sprintf(`command_not_found_handle() {
	printf '%%s\n' "fenbase: $1: not available on this central machine. Only ssh, scp, fenbase and file tools run here (%s)." "Run builds, tests, interpreters and package managers on a machine: ssh <machine> '<command>'. Your machines: fenbase machine ls (the Host entries in ~/.ssh/config). A new Runta cloud computer: fenbase machine new <name>." >&2
	return 127
}
`, strings.Join(tools, " "))
}

// centralShell adds the shell subset to a sandbox profile: system libraries
// read-only, the allowlisted tools at /usr/bin, the fenbase CLI, a passwd
// entry ssh needs, the guidance hook and the session's ssh-agent socket.
func centralShell(profile *sandboxProfile, home, agentSocket string) {
	if profile.Binds == nil {
		profile.Binds = map[string]string{}
	}
	if profile.Files == nil {
		profile.Files = map[string]string{}
	}
	if profile.Links == nil {
		profile.Links = map[string]string{}
	}
	for _, path := range []string{"/usr/lib", "/usr/lib64", "/usr/share", "/usr/local/share/ca-certificates", "/lib", "/lib64", "/etc/ssl", "/etc/ld.so.cache", "/etc/localtime", "/dev/null", "/dev/zero", "/dev/urandom", "/dev/random"} {
		info, err := os.Lstat(path)
		switch {
		case err != nil:
		case info.Mode()&os.ModeSymlink != 0:
			if target, err := os.Readlink(path); err == nil && !filepath.IsAbs(target) && filepath.Dir(path) == "/" {
				profile.Links[path] = target
			} else if resolved, err := filepath.EvalSymlinks(path); err == nil {
				profile.Binds[path] = resolved
			}
		default:
			profile.ReadOnly = append(profile.ReadOnly, path)
		}
	}
	profile.Links["/bin"] = "usr/bin"
	available := []string{}
	for _, name := range ShellTools {
		if path := shellTool(name); path != "" {
			profile.Binds["/usr/bin/"+name] = path
			available = append(available, name)
		}
	}
	if executable, err := os.Executable(); err == nil {
		profile.Binds[sandboxFenbase] = executable
	}
	if agentSocket != "" {
		profile.Binds[sandboxAgentSock] = agentSocket
		profile.Environment = append(profile.Environment, "SSH_AUTH_SOCK="+sandboxAgentSock)
	}
	script := guidanceScript(available)
	profile.Files[shellRC] = script
	profile.Files["/etc/bash.bashrc"] = script
	profile.Files["/etc/profile"] = script
	profile.Files["/etc/passwd"] = "root:x:0:0:agent:" + home + ":/bin/bash\n"
	profile.Files["/etc/group"] = "root:x:0:\n"
	environment := []string{}
	for _, entry := range profile.Environment {
		if !strings.HasPrefix(entry, "PATH=") && !strings.HasPrefix(entry, "SHELL=") && !strings.HasPrefix(entry, "BASH_ENV=") {
			environment = append(environment, entry)
		}
	}
	profile.Environment = append(environment, "PATH=/usr/bin:/bin", "SHELL=/bin/bash", "BASH_ENV="+shellRC)
}
