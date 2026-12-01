package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"fennec/internal/filewatch"
)

// FEN-472 (#839): an account added or removed in Magpie shows in Usages in
// seconds. The Mac's stores reach this computer's Magpie (~/.config/magpie)
// on every change (cli/magpie_credential_sync.go); here the set of accounts
// in them is watched (inotify, no timer while nothing changes), and a change
// of the set makes the next usage read ask Magpie to read every account
// again rather than answer from its minute-old copy, and wakes the clients
// waiting on it (GET /v1/usage/wait/{stamp}).

// accountSet is the accounts in Magpie's stores as one stamp: the agent and
// id of each signed-in account and each plugin sign-in's key. Magpie
// rewrites logins.json for its own bookkeeping ("seen", renewals); those
// rewrites keep the stamp.
type accountSet struct {
	paths []string

	mu  sync.Mutex
	sig string // the files' signatures the stamp was taken at
	key string

	watch sync.Once
	gen   chan struct{} // closed when the stamp changes
}

func magpieAccounts() *accountSet {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := filepath.Join(home, ".config/magpie")
	return newAccountSet(filepath.Join(dir, "logins.json"), filepath.Join(dir, "plugin-auth.json"), filepath.Join(dir, "providers.json"))
}

// newAccountSet watches the stores; providers is optional ("" in tests that
// don't need it): which providers are switched off (#866: Devin switched on).
func newAccountSet(logins, plugins string, providers ...string) *accountSet {
	paths := []string{logins, plugins}
	paths = append(paths, providers...)
	return &accountSet{paths: paths, gen: make(chan struct{})}
}

// stamp is the accounts' stamp now. Reading the stores happens only when
// a file's signature changed since the last look.
func (a *accountSet) stamp() string {
	if a == nil {
		return ""
	}
	sig := ""
	for _, p := range a.paths {
		sig += filewatch.Stat(p).String() + "|"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if sig != a.sig {
		a.sig, a.key = sig, accountsKey(a.paths...)
	}
	return a.key
}

// accountsKey reads only the accounts' names, never their sign-ins.
func accountsKey(paths ...string) string {
	logins, plugins := paths[0], paths[1]
	var names []string
	if len(paths) > 2 {
		if data, err := os.ReadFile(paths[2]); err == nil {
			var doc struct {
				Providers []struct {
					ID  string          `json:"id"`
					Off json.RawMessage `json:"off"`
				} `json:"providers"`
			}
			if json.Unmarshal(data, &doc) == nil {
				for _, p := range doc.Providers {
					if len(p.Off) > 0 && string(p.Off) != "false" && string(p.Off) != "null" {
						names = append(names, "off\x00"+p.ID)
					}
				}
			}
		}
	}
	if data, err := os.ReadFile(logins); err == nil {
		var ls []struct {
			Agent  string          `json:"agent"`
			ID     string          `json:"id"`
			User   string          `json:"user"`
			Hidden json.RawMessage `json:"hidden"`
		}
		if json.Unmarshal(data, &ls) == nil {
			for _, l := range ls {
				if len(l.Hidden) > 0 && string(l.Hidden) != "false" && string(l.Hidden) != "null" && string(l.Hidden) != `""` {
					continue
				}
				names = append(names, "login\x00"+l.Agent+"\x00"+l.ID+"\x00"+l.User)
			}
		}
	}
	if data, err := os.ReadFile(plugins); err == nil {
		var ps map[string]json.RawMessage
		if json.Unmarshal(data, &ps) == nil {
			for k := range ps {
				names = append(names, "plugin\x00"+k)
			}
		}
	}
	sort.Strings(names)
	sum := sha256.New()
	for _, n := range names {
		sum.Write([]byte(n + "\n"))
	}
	return hex.EncodeToString(sum.Sum(nil))[:16]
}

// changed is closed when the stamp next changes. The watch starts with the
// first caller and lives as long as the process; it sleeps in the kernel
// (a stat of the two files a minute is its safety net).
func (a *accountSet) changed() <-chan struct{} {
	a.watch.Do(func() {
		events := filewatch.Watch(context.Background(), a.paths, time.Minute)
		last := a.stamp()
		go func() {
			for range events {
				if now := a.stamp(); now != last {
					last = now
					a.mu.Lock()
					close(a.gen)
					a.gen = make(chan struct{})
					a.mu.Unlock()
				}
			}
		}()
	})
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.gen
}
