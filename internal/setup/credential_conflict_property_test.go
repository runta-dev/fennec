package setup

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fennec/internal/proptest"
)

// However the cloud's Magpie edits its own providers.json between syncs, every
// Mac sync is applied: the cloud's edited copy is kept and the Mac's accounts
// still arrive.
func TestPropertyCredentialSyncSurvivesBothSidesChangingProviders(t *testing.T) {
	proptest.Run(t, 25, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		root := filepath.Join(home, ".config/magpie")
		now := time.Now().Unix()
		account := func(id string) map[string]any {
			claims, _ := json.Marshal(map[string]any{"iss": "test", "sub": "user", "iat": now, "exp": now + 3600, "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": id}})
			return map[string]any{"agent": "codex", "id": id, "user": id, "auth": map[string]any{"tokens": map[string]string{"access_token": "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(claims) + ".fake"}}}
		}
		cloudEdit := ""
		for round := 0; round < 2+r.Intn(4); round++ {
			var logins []map[string]any
			for i := 0; i < 1+r.Intn(3); i++ {
				logins = append(logins, account(fmt.Sprintf("acct-%d-%d", round, i)))
			}
			providers, _ := json.Marshal(map[string]string{"p": fmt.Sprintf("mac-%d-%s", round, proptest.Word(r, 6))})
			loginData, _ := json.Marshal(logins)
			payload, _ := json.Marshal(map[string]string{
				"providers.json": base64.StdEncoding.EncodeToString(providers),
				"logins.json":    base64.StdEncoding.EncodeToString(loginData),
			})
			if _, err := ReceiveCredentials(home, bytes.NewReader(payload)); err != nil {
				t.Fatalf("round %d (cloud edit %q): %v", round, cloudEdit, err)
			}
			current, _ := os.ReadFile(filepath.Join(root, "providers.json"))
			if cloudEdit != "" && string(current) != cloudEdit {
				t.Fatalf("round %d replaced the cloud's providers %s with %s", round, cloudEdit, current)
			}
			var merged []map[string]any
			data, _ := os.ReadFile(filepath.Join(root, "logins.json"))
			if err := json.Unmarshal(data, &merged); err != nil {
				t.Fatal(err)
			}
			ids := map[any]bool{}
			for _, entry := range merged {
				ids[entry["id"]] = true
			}
			for _, entry := range logins {
				if !ids[entry["id"]] {
					t.Fatalf("round %d lost account %v: %s", round, entry["id"], data)
				}
			}
			if r.Intn(2) == 0 {
				cloudEdit = fmt.Sprintf(`{"p":"cloud-%d-%s"}`, round, proptest.Word(r, 6))
				if err := os.WriteFile(filepath.Join(root, "providers.json"), []byte(cloudEdit), 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
}
