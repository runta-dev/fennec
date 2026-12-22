package subscriptions

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"fennec/internal/proptest"
)

// Setting or clearing any login's sign-out mark changes the reading's account
// stamp, and Magpie is asked to read each provider whose mark cleared.
func TestPropertySignOutMarkChangesAccountStamp(t *testing.T) {
	type login struct {
		Agent  string `json:"agent"`
		ID     string `json:"id"`
		User   string `json:"user"`
		Lapsed string `json:"lapsed,omitempty"`
	}
	var mu sync.Mutex
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/magpie/quotas/refresh":
			mu.Lock()
			asked = append(asked, r.URL.Query().Get("provider"))
			mu.Unlock()
		case "/v1/magpie/quotas":
			w.Write([]byte(`{"data":[{"provider":"claude"},{"provider":"codex"},{"provider":"grok"}]}`))
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	logins, plugins := filepath.Join(dir, "logins.json"), filepath.Join(dir, "plugin-auth.json")
	write := func(list []login) {
		data, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		// A renamed file always has a new inode, so the store's signature
		// changes even when a rewrite keeps the size and the clock tick.
		if err := os.WriteFile(logins+".tmp", data, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(logins+".tmp", logins); err != nil {
			t.Fatal(err)
		}
	}
	proptest.Run(t, 50, func(t *testing.T, r *rand.Rand) {
		var list []login
		for i := 0; i < 1+r.Intn(4); i++ {
			entry := login{Agent: proptest.Pick(r, "claude", "codex", "plugin:grok"), ID: fmt.Sprintf("a%d", i), User: proptest.Word(r, 5)}
			if r.Intn(2) == 0 {
				entry.Lapsed = "signed out"
			}
			list = append(list, entry)
		}
		write(list)
		u := newUsageReader(srv.URL + "/v1/magpie/quotas")
		u.accounts = newAccountSet(logins, plugins)
		first := u.read(context.Background())
		changed := false
		var cleared []string
		for i := range list {
			if r.Intn(2) != 0 {
				continue
			}
			changed = true
			if list[i].Lapsed == "" {
				list[i].Lapsed = "signed out"
			} else {
				list[i].Lapsed = ""
				cleared = append(cleared, strings.TrimPrefix(list[i].Agent, "plugin:"))
			}
		}
		write(list)
		mu.Lock()
		asked = nil
		mu.Unlock()
		second := u.read(context.Background())
		if changed && second.Accounts == first.Accounts {
			t.Fatalf("sign-out marks changed but the stamp did not: %+v", list)
		}
		mu.Lock()
		defer mu.Unlock()
		for _, provider := range cleared {
			if !slices.Contains(asked, provider) {
				t.Fatalf("cleared mark for %s not read again: asked for %q", provider, asked)
			}
		}
	})
}
