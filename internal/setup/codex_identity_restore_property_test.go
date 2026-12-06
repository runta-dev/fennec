package setup

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fennec/internal/proptest"
)

// Codex identity restoration switches only when exactly one switchable account
// is on, never picks an access-token-only account, and a refused switch never
// leaks the account name or a credential into the error.
func TestPropertyCodexIdentityRestoreSkipsAccessOnlyAccounts(t *testing.T) {
	proptest.Run(t, 200, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		accessOnly := map[string]bool{}
		var switchable []string
		var entries []map[string]any
		for i := 0; i < r.Intn(5); i++ {
			user := strings.ToLower(proptest.Word(r, 8)) + string(rune('a'+i)) + "@example.com"
			entry := map[string]any{"agent": proptest.Pick(r, "codex", "codex", "claude"), "on": r.Intn(4) != 0, "auth": "chatgpt", "user": user}
			if r.Intn(2) == 0 {
				entry["accessOnly"] = true
				accessOnly[user] = true
			}
			if r.Intn(6) == 0 {
				entry["hidden"] = true
			}
			entries = append(entries, entry)
			if entry["agent"] == "codex" && entry["on"] == true && entry["hidden"] == nil && !accessOnly[user] {
				switchable = append(switchable, user)
			}
		}
		data, _ := json.Marshal(entries)
		path := filepath.Join(home, ".config/magpie/logins.json")
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		token := "sk-" + strings.Repeat(proptest.Word(r, 8), 6)
		var switched []string
		err := restoreLocalCodexIdentity(context.Background(), home, func(_ context.Context, args ...string) ([]byte, error) {
			user := args[len(args)-1]
			switched = append(switched, user)
			if accessOnly[user] {
				return []byte("magpie: " + user + " is kept access token only (access_token=" + token + "); Codex would renew its sign-in\n"), errors.New("exit status 1")
			}
			if err := os.MkdirAll(filepath.Join(home, ".codex"), 0700); err != nil {
				return nil, err
			}
			return nil, os.WriteFile(filepath.Join(home, ".codex/auth.json"), []byte("{}"), 0600)
		})
		for _, user := range switched {
			if accessOnly[user] {
				t.Fatalf("switched to access-token-only account %s (entries %v)", user, entries)
			}
		}
		if err != nil {
			if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "@example.com") {
				t.Fatalf("error leaks the account: %v", err)
			}
			t.Fatalf("restoration failed: %v (entries %v)", err, entries)
		}
		if len(switchable) == 1 && (len(switched) != 1 || switched[0] != switchable[0]) {
			t.Fatalf("switched %v, want %v", switched, switchable)
		}
		if len(switchable) != 1 && len(switched) != 0 {
			t.Fatalf("switched %v among ambiguous %v", switched, switchable)
		}
	})
}
