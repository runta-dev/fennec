package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The cloud's Magpie gateway (magpie serve) keeps the catalog it built for a
// minute unless the time or size of providers.json, settings.json or its
// catalog cache (~/.cache/magpie/models.json) moves. Neither logins.json nor
// an account's model list (~/.cache/magpie/models/<provider>.json, usually
// fetched by the panel process) is among them, so a sign-in imported behind
// its back offered no model for up to a minute (FEN-1264).
//
// A new cloud computer has no providers.json and no settings.json, and its
// account has no model list until the panel fetches one a moment after the
// import. Touching providers.json alone did nothing there: the first Confirm
// of a new user ran out of time with no model (FEN-1285).

// noticeMagpieWrites moves the gateway's stamp so its next request builds the
// catalog again. providers.json keeps its bytes; without one, the catalog
// cache moves by a millisecond, which keeps its age for the daily refresh.
func noticeMagpieWrites(home string) {
	providers := filepath.Join(home, ".config/magpie/providers.json")
	if info, err := os.Lstat(providers); err == nil && info.Mode().IsRegular() {
		now := time.Now()
		_ = os.Chtimes(providers, now, now)
		return
	}
	cache := filepath.Join(home, ".cache/magpie/models.json")
	if info, err := os.Lstat(cache); err == nil && info.Mode().IsRegular() {
		_ = os.Chtimes(cache, time.Time{}, info.ModTime().Add(time.Millisecond))
	}
}

var modelListsSeen struct {
	sync.Mutex
	marks map[string]string
}

// NoticeModelLists has the gateway build its catalog again when a sign-in or
// an account's model list changed since the last look. Callers that are
// waiting for a new sign-in's models call it before each catalog read.
func NoticeModelLists(home string) {
	mark := modelListsMark(home)
	modelListsSeen.Lock()
	seen, looked := modelListsSeen.marks[home]
	changed := !looked || seen != mark
	if changed {
		if modelListsSeen.marks == nil {
			modelListsSeen.marks = map[string]string{}
		}
		modelListsSeen.marks[home] = mark
	}
	modelListsSeen.Unlock()
	if changed {
		noticeMagpieWrites(home)
	}
}

// modelListsMark changes whenever a sign-in store, a fetched model list or an
// agent's own cloud sign-in is written, created or removed.
func modelListsMark(home string) string {
	mark := ""
	add := func(path string) {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			mark += fmt.Sprintf("%s:%d:%d;", filepath.Base(path), info.ModTime().UnixNano(), info.Size())
		}
	}
	add(filepath.Join(home, ".config/magpie/logins.json"))
	add(filepath.Join(home, ".config/magpie/plugin-auth.json"))
	lists := filepath.Join(home, ".cache/magpie/models")
	entries, _ := os.ReadDir(lists)
	for _, entry := range entries {
		add(filepath.Join(lists, entry.Name()))
	}
	// Magpie offers an agent's account only while the agent itself is signed
	// in on the cloud. That file arrives a moment after logins.json, and a
	// catalog built in between had no Codex model for about 30 s.
	native := filepath.Join(home, ".local/fennec/native")
	agents, _ := os.ReadDir(native)
	for _, agent := range agents {
		for _, name := range []string{"auth.json", ".credentials.json"} {
			path := filepath.Join(native, agent.Name(), name)
			if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
				mark += fmt.Sprintf("%s/%s:%d:%d;", agent.Name(), name, info.ModTime().UnixNano(), info.Size())
			}
		}
	}
	return mark
}
