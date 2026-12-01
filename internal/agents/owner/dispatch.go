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
//   - multiple (the default): the agent the owner agent asked for, unless
//     its subscription is tight; else the project's turned-on agent with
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
// the one it asked for ("" for none). "" leaves it to the board (the
// project's first turned-on worker).
func pickAgent(p board.Project, asked string, u *Usage, now time.Time) string {
	if fixed := p.FixedAgent(); fixed != "" {
		return fixed
	}
	if u == nil {
		return asked
	}
	if asked != "" {
		if l, ok := agentLevel(u, asked, now); ok && l != QuotaTight {
			return asked
		}
	}
	best, bestLevel := "", ""
	seen := map[string]bool{}
	for _, w := range p.Workers {
		if !w.On || !board.Agents[w.Agent] || seen[w.Agent] {
			continue
		}
		seen[w.Agent] = true
		l, ok := agentLevel(u, w.Agent, now)
		if !ok {
			continue
		}
		if best == "" || levelRank[l] > levelRank[bestLevel] ||
			levelRank[l] == levelRank[bestLevel] && agentRank(w.Agent) < agentRank(best) {
			best, bestLevel = w.Agent, l
		}
	}
	if best == "" || (asked != "" && bestLevel == QuotaTight) {
		// Nothing readable, or everything tight: leave the choice as it was.
		return asked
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
