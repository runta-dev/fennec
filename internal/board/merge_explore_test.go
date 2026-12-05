package board

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
)

// Bounded exploration of request lifecycle merges (docs/invariants/README.md,
// INV-B7 and INV-B8). A base request is built on the cloud and replicated to
// a Mac; then each replica applies one lifecycle operation while apart, the
// Mac first writing pad unrelated project edits so the two Lamport clocks
// line up differently, and the two exchange. Every merged request is checked
// against invariants the lifecycle code assumes but the field-level merge
// does not enforce.

type lifecycleOp struct {
	name string
	run  func(s Store, project string, n int) error
}

func lifecycleOps() []lifecycleOp {
	session := func(s Store, project string, n int) string {
		r, _ := s.Request(project, n)
		return r.Session
	}
	ignore := func(_ Request, err error) error { return err }
	return []lifecycleOp{
		{"live", func(s Store, p string, n int) error {
			return ignore(s.Reconcile(p, n, session(s, p, n), "live"))
		}},
		{"stall", func(s Store, p string, n int) error { return ignore(s.Stall(p, n, session(s, p, n))) }},
		{"ask", func(s Store, p string, n int) error { return ignore(s.Ask(p, n, session(s, p, n))) }},
		{"complete", func(s Store, p string, n int) error {
			return ignore(s.Complete(p, n, session(s, p, n), "claude", "finished", ""))
		}},
		{"retry", func(s Store, p string, n int) error { return ignore(s.Retry(p, n)) }},
		{"followup", func(s Store, p string, n int) error { return ignore(s.FollowUp(p, n, "me", "and also", nil)) }},
		{"resolve", func(s Store, p string, n int) error { return ignore(s.Change(p, n, Resolved)) }},
		{"stop-retry", func(s Store, p string, n int) error { return ignore(s.Stop(p, n, "me", StopRetry)) }},
		{"finished", func(s Store, p string, n int) error {
			return ignore(s.Reconcile(p, n, session(s, p, n), "finished"))
		}},
	}
}

func lifecyclePair(r Request) string {
	state := "-"
	if len(r.Runs) > 0 {
		state = r.Runs[len(r.Runs)-1].State
	}
	return r.Status + "/" + state
}

func newLifecycleRequest(t *testing.T, s Store) (string, int) {
	t.Helper()
	p, err := s.CreateProject(Project{Name: "Merge", Workers: []Worker{{Agent: "claude", On: true}}})
	if err != nil {
		t.Fatal(err)
	}
	r, err := s.CreateRequest(p.ID, "me", "Merge", "Do it")
	if err != nil {
		t.Fatal(err)
	}
	return p.ID, r.Number
}

// localLifecyclePairs is every (status, last run state) one replica reaches
// within depth operations of a new request.
func localLifecyclePairs(t *testing.T, depth int) map[string]bool {
	ops := lifecycleOps()
	pairs := map[string]bool{}
	var walk func(prefix []int)
	walk = func(prefix []int) {
		s := testStore(t)
		s.Role = "cloud"
		p, n := newLifecycleRequest(t, s)
		for _, i := range prefix {
			_ = ops[i].run(s, p, n)
		}
		r, err := s.Request(p, n)
		if err != nil {
			t.Fatal(err)
		}
		pairs[lifecyclePair(r)] = true
		if len(prefix) == depth {
			return
		}
		for i := range ops {
			walk(append(append([]int{}, prefix...), i))
		}
	}
	walk(nil)
	return pairs
}

type mergeViolation struct {
	base, mac, cloud string
	pad              int
	kind, detail     string
}

func exploreLifecycleMerges(t *testing.T, bases [][]int, maxPad int, reachable map[string]bool) []mergeViolation {
	ops := lifecycleOps()
	var found []mergeViolation
	for _, base := range bases {
		for a := range ops {
			for b := range ops {
				for pad := 0; pad <= maxPad; pad++ {
					cloud := testStore(t)
					cloud.Role = "cloud"
					mac := testStore(t)
					mac.Role = "local"
					p, n := newLifecycleRequest(t, cloud)
					for _, i := range base {
						_ = ops[i].run(cloud, p, n)
					}
					exchange(t, mac, cloud)
					for i := 0; i < pad; i++ {
						if _, err := mac.UpdateProject(p, json.RawMessage(fmt.Sprintf(`{"description":"pad %d"}`, i))); err != nil {
							t.Fatal(err)
						}
					}
					_ = ops[a].run(mac, p, n)
					_ = ops[b].run(cloud, p, n)
					exchange(t, mac, cloud)
					exchange(t, cloud, mac)
					names := make([]string, len(base))
					for i, op := range base {
						names[i] = ops[op].name
					}
					report := func(kind, detail string) {
						found = append(found, mergeViolation{strings.Join(names, ","), ops[a].name, ops[b].name, pad, kind, detail})
					}
					onMac, err1 := mac.Request(p, n)
					onCloud, err2 := cloud.Request(p, n)
					if err1 != nil || err2 != nil {
						t.Fatal(err1, err2)
					}
					if lifecyclePair(onMac) != lifecyclePair(onCloud) || onMac.Session != onCloud.Session || len(onMac.Runs) != len(onCloud.Runs) {
						report("diverged", lifecyclePair(onMac)+" vs "+lifecyclePair(onCloud))
					}
					if len(onCloud.Runs) > 0 && onCloud.Session != onCloud.Runs[len(onCloud.Runs)-1].ID {
						report("fence", fmt.Sprintf("Session %.8s is not the last run %.8s", onCloud.Session, onCloud.Runs[len(onCloud.Runs)-1].ID))
					}
					if !reachable[lifecyclePair(onCloud)] {
						report("pair", lifecyclePair(onCloud))
					}
				}
			}
		}
	}
	return found
}

// TestLifecycleMergeExploration enumerates every base of up to one operation,
// every pair of concurrent operations and pads 0..4 against what one replica
// reaches within four operations; it takes a few minutes,
// so it runs from scripts/check-invariants.sh (FENNEC_INVARIANT_EXPLORE=1).
// It reports the shortest violation of each kind found and fails if any.
func TestLifecycleMergeExploration(t *testing.T) {
	if os.Getenv("FENNEC_INVARIANT_EXPLORE") != "1" {
		t.Skip("set FENNEC_INVARIANT_EXPLORE=1 (scripts/check-invariants.sh explore)")
	}
	reachable := localLifecyclePairs(t, 4)
	bases := [][]int{nil}
	for i := range lifecycleOps() {
		bases = append(bases, []int{i})
	}
	found := exploreLifecycleMerges(t, bases, 4, reachable)
	byKind := map[string][]mergeViolation{}
	for _, v := range found {
		byKind[v.kind] = append(byKind[v.kind], v)
	}
	kinds := make([]string, 0, len(byKind))
	for kind := range byKind {
		kinds = append(kinds, kind)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		list := byKind[kind]
		sort.SliceStable(list, func(i, j int) bool {
			return len(list[i].base) < len(list[j].base) || len(list[i].base) == len(list[j].base) && list[i].pad < list[j].pad
		})
		v := list[0]
		distinct := map[string]bool{}
		for _, w := range list {
			distinct[w.detail] = true
		}
		if kind == "pair" {
			t.Logf("merged pairs no single replica reaches: %v", keys(distinct))
		}
		t.Errorf("%s: %d cases; shortest: base [%s], Mac %s, cloud %s, pad %d: %s", kind, len(list), v.base, v.mac, v.cloud, v.pad, v.detail)
	}
	t.Logf("single-replica pairs (depth 4): %v", keys(reachable))
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
