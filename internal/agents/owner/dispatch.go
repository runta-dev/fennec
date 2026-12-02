package owner

import (
	"strings"
	"time"

	"fennec/internal/board"
)

// Dispatch (FEN-491): which agent takes a thread the owner agent files.
// The project's setting (board.Project.Dispatch) decides:
//   - single: every thread goes to the project's one agent, whatever the
//     owner agent asked for;
//   - multiple (the default): among the chosen agents, the fewest running
//     threads across projects, excluding known tight subscriptions when
//     alternatives exist. Equal loads rotate by the oldest assignment,
//     then board.ProviderOrder for agents never assigned work.
//
// The reading is the one the owner agent paces by (Runner.Usage, FEN-472);
// unknown usage remains eligible and is never turned into a percentage.

// agentProvider is the provider of an agent's subscription in Magpie's
// reading. Agents not listed, including native agy, have unknown room.
var agentProvider = map[string]string{
	"claude": "claude",
	"codex":  "codex",
	"cursor": "cursor",
	"grok":   "grok",
	"kimi":   "kimi-code",
}

// agentLevel is an agent's room: its best readable account's level
// (Magpie spreads work over a provider's accounts). ok is false for an
// agent with a subscription that has no readable account (signed out):
// sending it work would fail.
func agentLevel(u *Usage, agent string, now time.Time) (level string, ok bool) {
	provider, metered := agentProvider[agent]
	if !metered {
		return QuotaUnknown, true
	}
	for _, p := range u.Providers {
		if !strings.EqualFold(p.Provider, provider) {
			continue
		}
		if l := providerLevel(p, now); l != "" && (level == "" || levelRank[l] > levelRank[level]) {
			level = l
		}
	}
	return level, level != ""
}

// pickAgent shares work within the project's pool. An owner suggestion
// cannot override balancing; single-agent projects retain their fixed agent.
func pickAgent(p board.Project, asked string, u *Usage, now time.Time, loads map[string]board.AgentLoad) string {
	if fixed := p.FixedAgent(); fixed != "" {
		return fixed
	}
	pool := p.Pool()
	if len(pool) == 0 {
		return asked
	}
	best, fallback := "", ""
	lessLoaded := func(agent, other string) bool {
		if other == "" {
			return true
		}
		left, right := loads[agent], loads[other]
		if left.Running != right.Running {
			return left.Running < right.Running
		}
		if !left.LastStarted.Equal(right.LastStarted) {
			return left.LastStarted.Before(right.LastStarted)
		}
		return agentRank(agent) < agentRank(other)
	}
	for _, agent := range pool {
		if lessLoaded(agent, fallback) {
			fallback = agent
		}
		if u != nil {
			if level, ok := agentLevel(u, agent, now); ok && level == QuotaTight {
				continue
			}
		}
		if lessLoaded(agent, best) {
			best = agent
		}
	}
	if best == "" {
		return fallback
	}
	return best
}

// agentRank is the agent's place in board.ProviderOrder.
func agentRank(agent string) int {
	if provider, ok := agentProvider[agent]; ok {
		return board.ProviderRank(provider)
	}
	return len(board.ProviderOrder)
}
