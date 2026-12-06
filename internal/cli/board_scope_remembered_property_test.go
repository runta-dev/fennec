package cli

import (
	"math/rand"
	"os"
	"strings"
	"testing"

	"fennec/internal/account"
	"fennec/internal/proptest"
)

// Across restarts, the window board before verification is the scope the
// same credential last verified to, while replication only ever sees a
// verified scope and other credentials see the unscoped board.
func TestPropertyBoardScopeRememberedPerCredential(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		ctx := t.Context()
		lastToken, lastScope := "", ""
		for step, steps := 0, 2+r.Intn(6); step < steps; step++ {
			final := step == steps-1 && lastToken != ""
			token := proptest.Pick(r, "", "token-a", "token-b", "token-c")
			if final {
				token = lastToken
			}
			manager := account.New(ctx, &tokenCredentials{token: token}, "https://runta.example")
			_ = manager.Restore(ctx)
			s := &daemonServices{home: home, account: manager}
			_, _, epoch, signedIn := manager.Session()
			verify := signedIn && !final && r.Intn(2) == 0
			if verify {
				s.epoch, s.user, s.config.RuntimeID = epoch, proptest.Pick(r, "owner", "other"), proptest.Pick(r, "machine-a", "machine-b")
			} else if signedIn && r.Intn(2) == 0 {
				s.user, s.config.RuntimeID = "owner", "machine-a"
				s.epoch = epoch + 1
			}
			window, replication := s.localBoard().Namespace, s.verifiedBoard().Namespace
			if verify {
				if replication == "local" || window != replication {
					t.Fatalf("step %d token %q verified: window board %q, replication board %q", step, token, window, replication)
				}
				lastToken, lastScope = token, replication
				continue
			}
			wantWindow := "local"
			if token != "" && token == lastToken {
				wantWindow = lastScope
			}
			if window != wantWindow || replication != "local" {
				t.Fatalf("step %d token %q unverified: window board %q, want %q; replication board %q", step, token, window, wantWindow, replication)
			}
		}
		if data, err := os.ReadFile(boardScopePath(home)); err == nil && strings.Contains(string(data), "token-") {
			t.Fatalf("board-scope.json keeps the credential: %s", data)
		}
	})
}
