package sandbox

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// Guards for docs/invariants/README.md (INV-P1, INV-P2, INV-P3).

var presetSpellings = []string{"", PresetAsk, PresetAuto, PresetFull, "ask-for-approval", "approve-for-me", "full-access", "danger-full-access", ModeReadOnly, ModeWorkspace, " ASK ", "Full"}

// checkPreset asserts INV-P1 for one input: NormalizePreset lands on one of
// the three presets, is idempotent, and PolicyForPreset derives the
// compatibility fields from it alone (Full access and only Full access is
// unconfined, networked and never asks).
func checkPreset(t *testing.T, preset string) {
	t.Helper()
	normal := NormalizePreset(preset)
	if normal != PresetAsk && normal != PresetAuto && normal != PresetFull {
		t.Fatalf("INV-P1: NormalizePreset(%q) = %q", preset, normal)
	}
	if again := NormalizePreset(normal); again != normal {
		t.Fatalf("INV-P1: NormalizePreset not idempotent on %q: %q then %q", preset, normal, again)
	}
	roots := []string{"/work"}
	policy := PolicyForPreset(preset, roots)
	if !reflect.DeepEqual(policy, PolicyForPreset(normal, roots)) {
		t.Fatalf("INV-P1: %q and its normal form %q give different policies", preset, normal)
	}
	full := normal == PresetFull
	if (policy.Approval == "never") != full || (policy.Mode == ModeFull) != full || policy.Network != full {
		t.Fatalf("INV-P1: preset %q (%s) has policy %+v", preset, normal, policy)
	}
	if !full && policy.Approval != normal {
		t.Fatalf("INV-P1: preset %q asks with approval %q", preset, policy.Approval)
	}
}

func TestPresetSpellingsMapToThreePresets(t *testing.T) {
	for _, preset := range presetSpellings {
		if !ValidPreset(preset) {
			t.Fatalf("INV-P1: settings.set refuses the documented spelling %q", preset)
		}
		checkPreset(t, preset)
	}
	for preset, want := range map[string]string{ModeReadOnly: PresetAsk, ModeWorkspace: PresetAuto, "danger-full-access": PresetFull} {
		if got := NormalizePreset(preset); got != want {
			t.Fatalf("INV-P1: legacy sandbox_mode %q maps to %q, want %q", preset, got, want)
		}
	}
}

func FuzzPresetMapping(f *testing.F) {
	for _, preset := range presetSpellings {
		f.Add(preset)
	}
	f.Add("plan")
	f.Fuzz(func(t *testing.T, preset string) { checkPreset(t, preset) })
}

// INV-P2: ShellQuote makes one POSIX word that the shell reads back as s.
func FuzzShellQuote(f *testing.F) {
	for _, s := range []string{"", "plain", "it's", "'", `'\''`, "a b\tc\nd", "$(rm -rf /)", "`id`", `\`, "\"q\"", "€ ☃"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if strings.ContainsRune(s, 0) {
			return
		}
		out, err := exec.Command("/bin/sh", "-c", "printf '%s' "+ShellQuote(s)).Output()
		if err != nil || string(out) != s {
			t.Fatalf("INV-P2: sh read ShellQuote(%q) back as %q (%v)", s, out, err)
		}
	})
}

// INV-P3: the form EscalationHint tells an agent to send,
// fennec-escalate --reason "<why>" -- ShellQuote(command), parses back to the
// command and the reason it carried. This guards commands with an even
// number of single quotes; an odd number is the open counterexample
// TestReproEscalationHintKeepsOddQuotedCommandQuoted.
func FuzzParseEscalationOfHintForm(f *testing.F) {
	for _, c := range []string{"touch /tmp/x", "echo 'hi'", "git push origin main && echo done", "printf '%s\\n' \"a b\""} {
		f.Add(c, "needs network")
	}
	f.Fuzz(func(t *testing.T, command, reason string) {
		command = strings.TrimSpace(command)
		reason = strings.Join(strings.Fields(reason), " ")
		if command == "" || reason == "" || len(reason) > 512 || strings.ContainsAny(command+reason, "\x00\n\r") || strings.Count(command, "'")%2 == 1 {
			return
		}
		inner, gotReason, ok := ParseEscalation(EscalateCommand + " --reason " + ShellQuote(reason) + " -- " + ShellQuote(command))
		if !ok || inner != command || gotReason != reason {
			t.Fatalf("INV-P3: hint form of %q (reason %q) parsed as %q, %q, %v", command, reason, inner, gotReason, ok)
		}
	})
}
