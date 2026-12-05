//go:build invariantrepro

package sandbox

import (
	"os/exec"
	"testing"
)

// INV-P3 counterexample (docs/invariants/README.md): quotedWord counts single
// quotes to decide whether the inner command is one quoted word, but
// ShellQuote closes, escapes and reopens the quoting around each embedded
// quote, adding three quote characters per quote, so
// a command with an odd number of quotes stays quoted and the shell then runs
// the whole command line as a single command name.
func TestReproEscalationHintKeepsOddQuotedCommandQuoted(t *testing.T) {
	command := `echo "it's done"`
	inner, _, ok := ParseEscalation(EscalateCommand + ` --reason "needs network" -- ` + ShellQuote(command))
	if !ok {
		t.Fatal("hint form not recognized as an escalation")
	}
	if inner != command {
		out, err := exec.Command("/bin/sh", "-c", inner).CombinedOutput()
		t.Fatalf("INV-P3 violated: the hint form of %q parsed as %q; running it prints %q (%v)", command, inner, out, err)
	}
}

// INV-P4 (design question): an unknown permission_mode on disk, from a newer
// client or a hand edit, does not fail closed to Ask for approval; it becomes
// Approve for me, where escalations go to the automatic reviewer.
func TestReproUnknownPermissionPresetIsNotAsk(t *testing.T) {
	for _, preset := range []string{"plan", "read-only-strict", "ask-every-time"} {
		if got := PolicyForPreset(preset, nil).Approval; got != PresetAsk {
			t.Fatalf("INV-P4 violated: permission_mode %q is enforced with approval %q, not %q", preset, got, PresetAsk)
		}
	}
}
