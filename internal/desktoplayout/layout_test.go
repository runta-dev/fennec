package desktoplayout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func fixture() []Tab {
	return []Tab{{"local-a", "t1", "one"}, {"local-b", "local:t2", "one"}, {"cloud-c", "cloud:t1", "two"}}
}
func move(t *testing.T, s *Store, tabs []Tab, rev uint64, op, tab, target, before string) State {
	t.Helper()
	out, e := s.Apply(Input{Tabs: tabs, Revision: rev, Operation: op, Tab: tab, Target: target, Before: before})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func TestMergeReorderDetachRestore(t *testing.T) {
	home := t.TempDir()
	s := New(home)
	tabs := fixture()
	out := move(t, s, tabs, 0, "move", "cloud:t1", "one", "local:t2")
	if len(out.Groups) != 1 || !reflect.DeepEqual(out.Groups[0].Tabs, []string{"t1", "cloud:t1", "local:t2"}) {
		t.Fatal(out)
	}
	out = move(t, s, tabs, out.Revision, "move", "t1", "one", "")
	if !reflect.DeepEqual(out.Groups[0].Tabs, []string{"cloud:t1", "local:t2", "t1"}) {
		t.Fatal(out)
	}
	out = move(t, s, tabs, out.Revision, "detach", "cloud:t1", "", "")
	if len(out.Groups) != 2 || out.Groups[1].Active != "cloud:t1" {
		t.Fatal(out)
	}
	restored, e := New(home).Apply(Input{Tabs: tabs})
	if e != nil || !reflect.DeepEqual(out, restored) {
		t.Fatal(out, restored, e)
	}
}
func TestDisconnectedMembersAndStaleRevision(t *testing.T) {
	s := New(t.TempDir())
	tabs := fixture()
	out := move(t, s, tabs, 0, "move", "cloud:t1", "one", "")
	out = move(t, s, tabs[:2], out.Revision, "detach", "local:t2", "", "")
	out = move(t, s, tabs, out.Revision, "", "", "", "")
	if !reflect.DeepEqual(out.Groups[0].Tabs, []string{"t1", "cloud:t1"}) {
		t.Fatal(out)
	}
	if _, e := s.Apply(Input{Tabs: tabs, Operation: "move", Tab: "t1", Target: out.Groups[1].ID, Revision: 0}); e == nil {
		t.Fatal("stale mutation accepted")
	}
}
func TestMissingFirstTabAndCollidingAddresses(t *testing.T) {
	s := New(t.TempDir())
	tabs := fixture()
	out := move(t, s, tabs, 0, "move", "cloud:t1", "one", "")
	out = move(t, s, tabs[1:], out.Revision, "", "", "", "")
	if len(out.Groups) != 1 || out.Groups[0].Active != "cloud:t1" {
		t.Fatal(out)
	}
	replacement := append([]Tab{}, tabs...)
	replacement[0].ID = "new-local-a"
	replacement[0].Group = "new-one"
	out = move(t, s, replacement, out.Revision, "", "", "", "")
	if len(out.Groups) != 2 {
		t.Fatal("replacement inherited old placement", out)
	}
}
func TestInvalidDropDoesNotWrite(t *testing.T) {
	home := t.TempDir()
	s := New(home)
	if _, e := s.Apply(Input{Tabs: fixture(), Operation: "move", Tab: "t1", Target: "missing"}); e == nil {
		t.Fatal("invalid target accepted")
	}
	if _, e := os.Stat(filepath.Join(home, ".config/fennec/desktop-layout.json")); !os.IsNotExist(e) {
		t.Fatal(e)
	}
}
func TestSavedLayoutStoresIdentitiesNotTransportKeys(t *testing.T) {
	home := t.TempDir()
	s := New(home)
	move(t, s, fixture(), 0, "activate", "local:t2", "", "")
	b, e := os.ReadFile(filepath.Join(home, ".config/fennec/desktop-layout.json"))
	if e != nil {
		t.Fatal(e)
	}
	var saved State
	if json.Unmarshal(b, &saved) != nil || saved.Groups[0].Active != "local-b" {
		t.Fatal(string(b))
	}
}

func TestRepeatedDetachHasUniqueGroups(t *testing.T) {
	s := New(t.TempDir())
	tabs := fixture()
	out := move(t, s, tabs, 0, "detach", "local:t2", "", "")
	old := out.Groups[len(out.Groups)-1].ID
	out = move(t, s, tabs, out.Revision, "move", "t1", old, "")
	out = move(t, s, tabs, out.Revision, "detach", "local:t2", "", "")
	seen := map[string]bool{}
	for _, g := range out.Groups {
		if seen[g.ID] {
			t.Fatal("duplicate group", out)
		}
		seen[g.ID] = true
	}
}

func TestOfflineGroupKeepsOrderAndActiveTab(t *testing.T) {
	s := New(t.TempDir())
	tabs := fixture()
	out := move(t, s, tabs, 0, "activate", "cloud:t1", "", "")
	out = move(t, s, tabs[:2], out.Revision, "activate", "local:t2", "", "")
	out = move(t, s, tabs, out.Revision, "", "", "", "")
	if len(out.Groups) != 2 || out.Groups[1].Active != "cloud:t1" {
		t.Fatal(out)
	}
}

func TestReorderSavesSidebarOrderAndKeepsOfflineRowsInPlace(t *testing.T) {
	home := t.TempDir()
	s := New(home)
	tabs := []Tab{{"a", "t1", "one"}, {"b", "cloud:t2", "two"}, {"c", "cloud:t3", "three"}, {"d", "cloud:t4", "four"}}
	order := func(tabs []Tab, rev uint64, keys ...string) State {
		t.Helper()
		out, e := s.Apply(Input{Tabs: tabs, Revision: rev, Operation: "reorder", Tab: keys[0], Order: keys})
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	if out, e := s.Apply(Input{Tabs: tabs}); e != nil || out.Order == nil || len(out.Order) != 0 {
		t.Fatal("an unplaced sidebar has an empty order, not null", out, e)
	}
	out := order(tabs, 0, "cloud:t3", "t1", "cloud:t2", "cloud:t4")
	if !reflect.DeepEqual(out.Order, []string{"three", "one", "two", "four"}) || len(out.Groups) != 4 {
		t.Fatal(out)
	}
	// The cloud computer is offline: only the Mac's row and a new one show.
	// The offline rows keep their places around the row they followed.
	local := []Tab{tabs[0], {"e", "t5", "five"}}
	out = order(local, out.Revision, "t5", "t1", "gone")
	if !reflect.DeepEqual(out.Order, []string{"three", "five", "one", "two", "four"}) {
		t.Fatal(out)
	}
	restored, e := New(home).Apply(Input{Tabs: tabs})
	if e != nil || !reflect.DeepEqual(restored.Order, out.Order) {
		t.Fatal(restored, e)
	}
	// The same order again writes nothing, and a tab move keeps the order.
	same := order(tabs, restored.Revision, "cloud:t3", "t1", "cloud:t2", "cloud:t4")
	if same.Revision != restored.Revision {
		t.Fatal("unchanged order was saved again", same)
	}
	moved := move(t, s, tabs, same.Revision, "move", "cloud:t4", "two", "")
	if !reflect.DeepEqual(moved.Order, out.Order) {
		t.Fatal(moved)
	}
	if _, e := s.Apply(Input{Tabs: tabs, Operation: "reorder", Order: []string{"t1"}, Revision: 0}); e == nil {
		t.Fatal("stale reorder accepted")
	}
}
