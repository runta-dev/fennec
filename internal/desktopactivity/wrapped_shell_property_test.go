package desktopactivity

import (
	"math/rand"
	"testing"

	"fennec/internal/proptest"
)

// A shell started through a wrapper such as env, sudo or nice resolves to the
// same shell program as the shell started directly.
func TestPropertyWrappedShellResolvesAsShell(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		shell := proptest.Pick(r, "zsh", "bash", "fish", "sh", "dash", "ksh", "tcsh", "nu", "pwsh")
		argv := []string{proptest.Pick(r, "", "/usr/bin/") + proptest.Pick(r, "env", "sudo", "nice", "time")}
		for range r.Intn(4) {
			argv = append(argv, proptest.Pick(r, "-i", "-n", "--", "-E", "X_"+proptest.Word(r, 6)+"=1"))
		}
		shellArgv := []string{proptest.Pick(r, "", "/bin/", "/opt/homebrew/bin/") + shell}
		for range r.Intn(3) {
			shellArgv = append(shellArgv, proptest.Pick(r, "-l", "-i", "--login"))
		}
		argv = append(argv, shellArgv...)
		got, direct := Resolve("", argv), Resolve("", shellArgv)
		if got.Key != "shell" || !got.Shell || got.Name != shell || got != direct {
			t.Fatalf("%q resolved to %+v, %q to %+v", argv, got, shellArgv, direct)
		}
	})
}
