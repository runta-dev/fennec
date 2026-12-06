package owner

import (
	"math/rand"
	"slices"
	"testing"
	"time"

	"fennec/internal/board"
	"fennec/internal/proptest"
)

func dispatchPickProject(r *rand.Rand) (board.Project, *Usage, map[string]board.AgentLoad, map[string]bool) {
	names := []string{"claude", "codex", "cursor", "grok", "kimi", "zcode", "pi", "agy"}
	r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
	p := board.Project{Name: "Pick", Agents: names[:1+r.Intn(len(names))]}
	if r.Intn(4) == 0 {
		p.Dispatch, p.Agent = board.DispatchSingle, p.Agents[0]
	}
	loads := map[string]board.AgentLoad{}
	tight := map[string]bool{}
	u := &Usage{}
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, agent := range names {
		loads[agent] = board.AgentLoad{Running: r.Intn(4), LastStarted: base.Add(time.Duration(r.Intn(5)) * time.Hour)}
		provider, metered := agentProvider[agent]
		if !metered || r.Intn(3) == 0 {
			continue
		}
		used := proptest.Pick(r, 10.0, 90.0)
		tight[agent] = used == 90
		u.Providers = append(u.Providers, UsageProvider{Provider: provider, Windows: []UsageWindow{{Name: "week", Used: used}}})
	}
	if r.Intn(4) == 0 {
		u, tight = nil, map[string]bool{}
	}
	return p, u, loads, tight
}

// An agent the owner agent names explicitly always takes the thread, whatever
// the project's dispatch setting, loads or subscriptions.
func TestPropertyPickAgentHonorsAnExplicitAgent(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		p, u, loads, _ := dispatchPickProject(r)
		asked := proptest.Pick(r, "claude", "codex", "cursor", "grok", "kimi", "zcode", "pi", "agy", "opencode")
		if got := pickAgent(p, asked, u, time.Now(), loads); got != asked {
			t.Fatalf("asked for %s in %+v, got %s", asked, p, got)
		}
	})
}

// Without an explicit agent, a multi-agent project gives the thread to a pool
// agent with the fewest running threads among those whose subscription is not
// tight, or among the whole pool when every one is tight.
func TestPropertyPickAgentSharesByRunningThreads(t *testing.T) {
	proptest.Run(t, 500, func(t *testing.T, r *rand.Rand) {
		p, u, loads, tight := dispatchPickProject(r)
		got := pickAgent(p, proptest.Pick(r, "", "someone"), u, time.Now(), loads)
		if p.Dispatch == board.DispatchSingle {
			if got != p.Agent {
				t.Fatalf("single project %s gave %s", p.Agent, got)
			}
			return
		}
		eligible := slices.DeleteFunc(slices.Clone(p.Agents), func(agent string) bool { return tight[agent] })
		if len(eligible) == 0 {
			eligible = p.Agents
		}
		if !slices.Contains(eligible, got) {
			t.Fatalf("%s is not among the eligible agents %v of the pool %v", got, eligible, p.Agents)
		}
		for _, agent := range eligible {
			if loads[agent].Running < loads[got].Running {
				t.Fatalf("%s runs %d threads but %s runs %d (pool %v, loads %v, tight %v)", got, loads[got].Running, agent, loads[agent].Running, p.Agents, loads, tight)
			}
		}
	})
}
