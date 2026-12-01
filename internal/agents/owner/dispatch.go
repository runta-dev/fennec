package owner

import (
	"slices"
	"strings"
	"time"

	"fennec/internal/board"
)

// Dispatch (FEN-491): which agent takes a thread the owner agent files.
// The project's setting (board.Project.Dispatch) decides:
//   - single: every thread goes to the project's one agent, whatever the
//     owner agent asked for;
//   - multiple (the default): among the agents the person chose (the
//     turned-on workers for projects from before #896), the one the owner
//     agent asked for unless its subscription is tight; else the one with
//     the most room, ties going by board.ProviderOrder (Codex, Claude, then
//     the rest; #800, shared with the Usages tab and the owner agent's own
//     model, FEN-485).
//
// The reading is the one the owner agent paces by (Runner.Usage, FEN-472);
// without one nothing changes: the asked agent, else the project's first
// turned-on worker (board.begin).

// agentProvider is the provider of an agent's subscription in Magpie's
// reading. Agents not listed have no subscription to read (they run on
// keys): their room is unknown, counted as normal.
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

// pickAgent is the agent for a thread the owner agent files in p, given
// the one it asked for ("" for none). With the person's chosen agents
// (Project.Agents, #896) it never leaves them, also when nothing can be
// read or every plan is tight; projects from before keep honouring an
// asked agent outside their turned-on workers. "" leaves it to the board.
func pickAgent(p board.Project, asked string, u *Usage, now time.Time) string {
	if fixed := p.FixedAgent(); fixed != "" {
		return fixed
	}
	pool := p.Pool()
	if len(pool) == 0 {
		return asked
	}
	allowed := asked != "" && (slices.Contains(pool, asked) || len(p.Agents) == 0)
	fallback := pool[0]
	if allowed {
		fallback = asked
	}
	if u == nil {
		return fallback
	}
	if allowed {
		if l, ok := agentLevel(u, asked, now); ok && l != QuotaTight {
			return asked
		}
	}
	best, bestLevel := "", ""
	for _, agent := range pool {
		l, ok := agentLevel(u, agent, now)
		if !ok {
			continue
		}
		if best == "" || levelRank[l] > levelRank[bestLevel] ||
			levelRank[l] == levelRank[bestLevel] && agentRank(agent) < agentRank(best) {
			best, bestLevel = agent, l
		}
	}
	if best == "" || (allowed && bestLevel == QuotaTight) {
		// Nothing readable, or everything tight: the asked agent if it may
		// go there, else the first chosen one.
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
