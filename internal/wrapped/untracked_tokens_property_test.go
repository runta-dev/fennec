package wrapped

import (
	"math/rand"
	"slices"
	"sort"
	"testing"

	"fennec/internal/proptest"
)

// The tokens card marks exactly the agents whose local records cannot supply
// tokens as not tracked, counts every other agent with tokens, and calls the
// total a lower bound only when some agent is not tracked.
func TestPropertyTokensCardUntrackedFollowsCoverage(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		rep := Report{Agents: map[string]Stats{}}
		var wantUntracked, wantCounted []string
		var total int64
		for _, agent := range Agents {
			s := Stats{Sessions: r.Intn(4)}
			switch r.Intn(4) {
			case 0:
				continue
			case 1:
				s.Unavailable = []string{"tokens"}
				wantUntracked = append(wantUntracked, agent)
			case 2:
				n := 1 + r.Int63n(5e8)
				s.Tokens = &Tokens{Total: n, Input: n / 2, Output: n - n/2}
				total += n
				wantCounted = append(wantCounted, agent)
			}
			rep.Agents[agent] = s
		}
		if total == 0 {
			return
		}
		rep.Total.Tokens = &Tokens{Total: total}
		card, ok := tokensCard(rep)
		if !ok {
			t.Fatal("no tokens card with tokens counted")
		}
		var untracked, counted []string
		for _, row := range card.Vars["rows"].([]map[string]any) {
			if row["untracked"] == true {
				untracked = append(untracked, row["agent"].(string))
			} else {
				counted = append(counted, row["agent"].(string))
			}
		}
		sort.Strings(untracked)
		sort.Strings(counted)
		sort.Strings(wantUntracked)
		sort.Strings(wantCounted)
		if !slices.Equal(untracked, wantUntracked) || !slices.Equal(counted, wantCounted) {
			t.Fatalf("untracked %v counted %v, want %v and %v (%+v)", untracked, counted, wantUntracked, wantCounted, rep.Agents)
		}
		if atLeast := card.Vars["at_least"].(bool); atLeast != (len(wantUntracked) > 0) {
			t.Fatalf("at least %v with untracked agents %v", atLeast, wantUntracked)
		}
	})
}
