package board

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

	mu    sync.Mutex
	sig   string // the files' signatures the stamp was taken at
	key   string
	names []string // what key is of (accountNames)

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
		a.names = accountNames(a.paths...)
		a.sig, a.key = sig, namesKey(a.names)
	}
	return a.key
}

// stampNames is stamp and the names it is of.
func (a *accountSet) stampNames() (string, []string) {
	if a == nil {
		return "", nil
	}
	key := a.stamp()
	a.mu.Lock()
	defer a.mu.Unlock()
	return key, a.names
}

// bump wakes the waiters as a change of the stamp does: a reading the
// board took again of the same accounts (FEN-472 #929).
func (a *accountSet) bump() {
	if a == nil {
		return
	}
	a.changed() // the watch, so gen is the one waiters hold
	a.mu.Lock()
	close(a.gen)
	a.gen = make(chan struct{})
	a.mu.Unlock()
}

// newProviders are the Magpie providers that gained an account or were
// switched on between two account lists (accountNames): the cards Magpie
// has to read before a reading can show them.
func newProviders(before, after []string) []string {
	had := map[string]bool{}
	for _, n := range before {
		had[n] = true
	}
	has := map[string]bool{}
	for _, n := range after {
		has[n] = true
	}
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, n := range after {
		if had[n] {
			continue
		}
		parts := strings.Split(n, "\x00")
		switch parts[0] {
		case "login":
			if len(parts) > 1 {
				add(strings.TrimPrefix(parts[1], "plugin:"))
			}
		case "plugin":
			if len(parts) > 1 {
				add(strings.SplitN(parts[1], "#", 2)[0])
			}
		}
	}
	for _, n := range before {
		parts := strings.Split(n, "\x00")
		switch {
		case parts[0] == "off" && !has[n] && len(parts) > 1:
			add(parts[1]) // switched on
		case parts[0] == "lapsed" && !has[n] && len(parts) > 1:
			add(strings.TrimPrefix(parts[1], "plugin:")) // signed in again
		}
	}
	return out
}

// accountsKey is the stamp of the accounts in the stores.
func accountsKey(paths ...string) string { return namesKey(accountNames(paths...)) }

// accountNames reads only the accounts' names, never their sign-ins.
func accountNames(paths ...string) []string {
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
			Lapsed string          `json:"lapsed"`
		}
		if json.Unmarshal(data, &ls) == nil {
			for _, l := range ls {
				if len(l.Hidden) > 0 && string(l.Hidden) != "false" && string(l.Hidden) != "null" && string(l.Hidden) != `""` {
					continue
				}
				names = append(names, "login\x00"+l.Agent+"\x00"+l.ID+"\x00"+l.User)
				if l.Lapsed != "" {
					// #929: an account marked signed out, or the mark gone,
					// is a change its card has to be read again for.
					names = append(names, "lapsed\x00"+l.Agent+"\x00"+l.ID)
				}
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
	return names
}

func namesKey(names []string) string {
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
