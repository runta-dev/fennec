package setup

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

// GitIdentity is the author and committer identity a cloud computer uses for
// commits when neither the checkout nor a git config file names one. A fresh
// runtime has none, so a bare `git commit` fails with "unable to auto-detect
// email address".
//
// Fennec never invents an identity. The source is the signed-in person's own
// global git configuration on the computer running Fennec (user.name and
// user.email). Fennec does not currently know a GitHub login for the account
// (the public profile has no such field), so a GitHub noreply address cannot
// be derived and is not guessed. Without a global identity there, nothing is
// written to the cloud computer.
type GitIdentity struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// Valid reports whether the identity is complete and safe to hand to git.
func (g GitIdentity) Valid() bool {
	return validIdentityField(g.Name, 256, true) && validIdentityField(g.Email, 320, false) &&
		strings.Contains(g.Email, "@") && !strings.ContainsAny(g.Name+g.Email, "<>")
}

func validIdentityField(value string, limit int, allowSpace bool) bool {
	if value == "" || value != strings.TrimSpace(value) || len(value) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) || (!allowSpace && unicode.IsSpace(r)) {
			return false
		}
	}
	return true
}

// LocalGitIdentity reads user.name and user.email from the global git
// configuration of home, including files it includes. It ignores the
// repository, the system configuration and GIT_CONFIG_* overrides, so the
// result depends only on that person's own settings. It returns the zero value
// unless both are set and valid.
func LocalGitIdentity(ctx context.Context, home string) GitIdentity {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	read := func(key string) string {
		command := exec.CommandContext(ctx, "git", "config", "--global", "--get", key)
		command.Dir = home
		command.Env = gitConfigEnvironment(home)
		out, err := command.Output()
		if err != nil {
			return ""
		}
		return strings.TrimRight(string(out), "\r\n")
	}
	identity := GitIdentity{Name: read("user.name"), Email: read("user.email")}
	if !identity.Valid() {
		return GitIdentity{}
	}
	return identity
}

func gitConfigEnvironment(home string) []string {
	var environment []string
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "HOME=") || strings.HasPrefix(entry, "GIT_CONFIG") {
			continue
		}
		environment = append(environment, entry)
	}
	return append(environment, "HOME="+home, "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
}

// GitIdentityScript returns a POSIX shell script that gives the runtime user a
// global git identity. It only fills what is missing: a name or email that git
// already resolves (global, system, or an include) is left alone, and a
// checkout's own configuration always wins over the global one. A missing git
// is not an error. The script holds no credentials.
func GitIdentityScript(identity GitIdentity) (string, error) {
	if !identity.Valid() {
		return "", fmt.Errorf("incomplete git identity")
	}
	return `set -eu
command -v git >/dev/null 2>&1 || exit 0
cd "$HOME"
if [ -z "$(git config --get user.name 2>/dev/null || true)" ]; then git config --global user.name ` + shellQuote(identity.Name) + `; fi
if [ -z "$(git config --get user.email 2>/dev/null || true)" ]; then git config --global user.email ` + shellQuote(identity.Email) + `; fi
`, nil
}
