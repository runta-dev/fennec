package launcher

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// An entry linked into a self-updating versions/ store is never wrapped, and
// one wrapped by an earlier Fennec is handed back at the newest installed
// executable version, whichever way it is removed.
func TestPropertyVersionStoreEntriesFollowTheNewestVersion(t *testing.T) {
	type propertyVersion struct {
		name       string
		parts      [3]int
		executable bool
	}
	proptest.Run(t, 60, func(t *testing.T, r *rand.Rand) {
		home := t.TempDir()
		agent, rest := proptest.Pick(r, "claude", "cursor"), ""
		store := filepath.Join(home, ".local/share/claude/versions")
		if agent == "cursor" {
			store, rest = filepath.Join(home, ".local/share/cursor-agent/versions"), "cursor-agent"
		}
		seen := map[[3]int]bool{}
		var versions []propertyVersion
		for len(versions) < 1+r.Intn(6) {
			parts := [3]int{r.Intn(3), r.Intn(4), r.Intn(400)}
			if seen[parts] {
				continue
			}
			seen[parts] = true
			name := fmt.Sprintf("%d.%d.%d", parts[0], parts[1], parts[2])
			if agent == "cursor" {
				name = fmt.Sprintf("%d.%d.%d-%s", 2026+parts[0], 1+parts[1], 1+parts[2], proptest.Word(r, 7))
			}
			versions = append(versions, propertyVersion{name: name, parts: parts, executable: len(versions) == 0 || r.Intn(5) != 0})
		}
		path := func(v propertyVersion) string { return filepath.Join(store, v.name, rest) }
		for _, v := range versions {
			mode := os.FileMode(0755)
			if !v.executable {
				mode = 0644
			}
			if err := os.MkdirAll(filepath.Dir(path(v)), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path(v), []byte(agent+" "+v.name), mode); err != nil {
				t.Fatal(err)
			}
		}
		linked := versions[0]
		newest := linked
		for _, v := range versions {
			if v.executable && slices.Compare(v.parts[:], newest.parts[:]) > 0 {
				newest = v
			}
		}
		entry := filepath.Join(home, ".local/bin", agent)
		daemon := filepath.Join(home, "fen")
		os.MkdirAll(filepath.Dir(entry), 0755)
		os.WriteFile(daemon, []byte("#!/bin/sh\n"), 0755)
		target := path(linked)
		mode := proptest.Pick(r, "install", "uninstall", "reconcile")
		if mode == "install" {
			if err := os.Symlink(target, entry); err != nil {
				t.Fatal(err)
			}
			if err := InstallEntry(entry, daemon, agent); !errors.Is(err, ErrSelfUpdatingEntry) {
				t.Fatalf("install over %s: %v", target, err)
			}
			if link, _ := os.Readlink(entry); link != target {
				t.Fatalf("install changed the entry to %q", link)
			}
		} else {
			wrapper := entryScript(daemon, agent, target)
			if err := writeEntryRecord(entry, entryRecord{Link: target, Target: target, Wrapper: wrapper}); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry, []byte(wrapper), 0755); err != nil {
				t.Fatal(err)
			}
			var err error
			if mode == "uninstall" {
				err = UninstallEntry(entry)
			} else if err = ReconcileEntry(entry, daemon, agent); errors.Is(err, ErrSelfUpdatingEntry) {
				err = nil
			}
			if err != nil {
				t.Fatalf("%s: %v", mode, err)
			}
			if link, _ := os.Readlink(entry); link != path(newest) {
				t.Fatalf("%s of %s with versions %+v restored %q, want %q", mode, linked.name, versions, link, path(newest))
			}
		}
		if _, err := os.Lstat(entry + ".fennec-original.json"); !os.IsNotExist(err) {
			t.Fatalf("%s left an entry record", mode)
		}
	})
}
