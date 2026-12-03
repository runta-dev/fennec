package render

import (
	"os/exec"
	"os/user"
	"runtime"
	"strings"
)

// Runner runs a command and returns its standard output.
type Runner func(name string, args ...string) (string, error)

func execRunner(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	return string(out), err
}

// DisplayName is the local prefills for the cover name field: git config
// user.name, then on macOS the account's full name (id -F, then dscl
// RealName), then the operating system's full name for the user. It is
// only ever put into the local index.html (and, when ask is opted in, into
// AskPromptFor), never into the JSON report.
func DisplayName() string {
	current := ""
	if u, err := user.Current(); err == nil {
		current = u.Name
		if current == "" {
			current = u.Username
		}
	}
	return displayName(execRunner, runtime.GOOS, userName(), current)
}

func userName() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

func displayName(run Runner, goos, username, current string) string {
	try := func(name string, args ...string) string {
		out, err := run(name, args...)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	if name := try("git", "config", "user.name"); name != "" {
		return name
	}
	if goos == "darwin" {
		if name := try("id", "-F"); name != "" {
			return name
		}
		if username != "" {
			// "RealName: Ke Fan" or "RealName:\n Ke Fan".
			out := try("dscl", ".", "-read", "/Users/"+username, "RealName")
			if name := strings.TrimSpace(strings.TrimPrefix(out, "RealName:")); name != "" && !strings.Contains(name, "\n") {
				return name
			}
		}
	}
	return strings.TrimSpace(current)
}
