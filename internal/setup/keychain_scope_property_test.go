package setup

import (
	"math/rand"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
	"golang.org/x/text/unicode/norm"
)

// A custom Claude configuration directory names the same Keychain service in
// composed and decomposed Unicode form, and the Keychain account is the user
// name only when it is a plain account name.
func TestPropertyClaudeKeychainItemIsScopedToItsAccount(t *testing.T) {
	proptest.Run(t, 300, func(t *testing.T, r *rand.Rand) {
		var b strings.Builder
		for b.Len() == 0 || norm.NFD.String(b.String()) == b.String() {
			b.WriteString(proptest.Pick(r, proptest.Word(r, 6), proptest.Multibyte(r), " "))
		}
		dir := filepath.Join("/Users", proptest.Word(r, 8), norm.NFC.String(b.String()))
		source := NativeSource{Env: func(key string) string {
			if key == "CLAUDE_CONFIG_DIR" {
				return dir
			}
			return ""
		}}
		composed, decomposed := claudeKeychainService(source, dir), claudeKeychainService(source, norm.NFD.String(dir))
		if composed != decomposed || !strings.HasPrefix(composed, "Claude Code-credentials-") {
			t.Fatalf("dir %q: composed service %q, decomposed %q", dir, composed, decomposed)
		}
		name := proptest.Word(r, 6) + proptest.Pick(r, "", ".", "_", "-") + proptest.Word(r, 6)
		want := name
		if r.Intn(2) == 0 {
			cut := r.Intn(len(name) + 1)
			name = name[:cut] + proptest.Pick(r, " ", "@", "/", ":", "+", proptest.Multibyte(r)) + name[cut:]
			want = "claude-code-user"
		}
		if got := nativeKeychainAccount(name); got != want {
			t.Fatalf("user %q: account %q, want %q", name, got, want)
		}
	})
}
