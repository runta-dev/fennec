package launcher

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"fennec/internal/proptest"
)

// A version-store entry wrapped by an earlier Fennec is handed back at the
// newest installed executable version when removed.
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
		wrapper := "#!/bin/sh\n# Fennec managed entry v1\nexec '" + daemon + "' dispatch-entry '" + agent + "' '" + target + "' \"$@\"\n"
		record, err := json.Marshal(entryRecord{Link: target, Target: target, Wrapper: wrapper})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(entry+".fennec-original.json", record, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(entry, []byte(wrapper), 0755); err != nil {
			t.Fatal(err)
		}
		if err := UninstallEntry(entry); err != nil {
			t.Fatalf("uninstall: %v", err)
		}
		if link, _ := os.Readlink(entry); link != path(newest) {
			t.Fatalf("uninstall of %s with versions %+v restored %q, want %q", linked.name, versions, link, path(newest))
		}
		if _, err := os.Lstat(entry + ".fennec-original.json"); !os.IsNotExist(err) {
			t.Fatal("uninstall left an entry record")
		}
	})
}
