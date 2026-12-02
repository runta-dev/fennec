package wrapped

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// AskTempDirPrefix is the os.MkdirTemp prefix used as the empty working
	// directory when asking a local agent via "fen wrapped --ask-agent".
	AskTempDirPrefix = "fen-wrapped-ask-"

	// AskPromptMarker prefixes every prompt sent by "fen wrapped --ask-agent"
	// so collectors without a plaintext working directory can exclude the
	// ask's own session reliably.
	AskPromptMarker = "[fen-wrapped-ask]"

	// AskRecentWindow is the recency cutoff used by RankAskCandidates.
	AskRecentWindow = 30 * 24 * time.Hour

	// MaxAskAgents caps both how many local agents are asked and how many
	// agent quotes appear on the card.
	MaxAskAgents = 3

	// MaxAgentQuoteRunes bounds an agent's reply on the card.
	MaxAgentQuoteRunes = 220
)

// AgentQuote is one short reply returned by a local agent for --ask-agent.
type AgentQuote struct {
	Agent string `json:"agent"`
	Line  string `json:"line"`
}

func lastUsedTime(s Stats) time.Time {
	if !s.LastUsed.IsZero() {
		return s.LastUsed.UTC()
	}
	if s.LastDate != "" {
		if t, err := time.Parse(time.DateOnly, s.LastDate); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func totalTokensOf(s Stats) int64 {
	if s.Tokens == nil {
		return 0
	}
	return s.Tokens.Total
}

// RankAskCandidates ranks agents that have local usage (Sessions > 0) for
// "fen wrapped --ask-agent":
//  1. Agents last used within AskRecentWindow of now come before older ones.
//  2. Higher session count first.
//  3. Higher total token count first.
//  4. More recent last-used time first.
//  5. Agent ID ascending for determinism.
func RankAskCandidates(agents map[string]Stats, now time.Time) []string {
	var ranked []string
	for id, s := range agents {
		if s.Sessions <= 0 {
			continue
		}
		ranked = append(ranked, id)
	}
	cutoff := now.Add(-AskRecentWindow)
	isRecent := func(s Stats) bool {
		t := lastUsedTime(s)
		return !t.IsZero() && !t.Before(cutoff)
	}
	sort.Slice(ranked, func(i, j int) bool {
		ai, aj := ranked[i], ranked[j]
		si, sj := agents[ai], agents[aj]
		ri, rj := isRecent(si), isRecent(sj)
		if ri != rj {
			return ri
		}
		if si.Sessions != sj.Sessions {
			return si.Sessions > sj.Sessions
		}
		ti, tj := totalTokensOf(si), totalTokensOf(sj)
		if ti != tj {
			return ti > tj
		}
		li, lj := lastUsedTime(si), lastUsedTime(sj)
		if !li.Equal(lj) {
			return li.After(lj)
		}
		return ai < aj
	})
	return ranked
}

// AskAgentArgs returns the read-only non-interactive print-mode arguments for
// agent (passed after "local-agent <agent>"), or ok=false when the agent has
// no verified safe read-only print mode or CLI binary.
func AskAgentArgs(agent, prompt string) ([]string, bool) {
	switch agent {
	case "codex":
		return []string{"exec", "--skip-git-repo-check", "--sandbox", "read-only", prompt}, true
	case "claude":
		return []string{"-p", "--tools", "", "--no-session-persistence", "--", prompt}, true
	case "pi":
		return []string{"--print", "--no-session", "--no-tools", "--no-extensions", "--no-mcp", prompt}, true
	case "cursor":
		return []string{"-p", "--mode", "ask", "--output-format", "text", "--trust", prompt}, true
	default:
		// grokbot is a desktop app (no CLI binary); grok, kimi and agy have no
		// verified read-only tool-free print mode here.
		return nil, false
	}
}

// BuildAskPrompt builds a stats-only prompt for agent from r. It uses only
// counts, durations, title, and agent totals already computed locally; it
// never includes transcript content, file paths, project names, or secrets.
func BuildAskPrompt(r Report, agent string) string {
	name := AgentNames[agent]
	if name == "" {
		name = agent
	}
	var b strings.Builder
	b.WriteString(AskPromptMarker)
	b.WriteByte('\n')
	fmt.Fprintf(&b, "You are %s, writing 1 short quote for a user's %d Agents Wrapped card.\n", name, r.Year)
	b.WriteString("Use only the stats below. Do not run tools or read files.\n")
	b.WriteString("Reply with 1 short, warm, specific sentence (at most 120 characters, plain text, 1 line, no quotes or markdown).\n")
	b.WriteString(`Rules: say "agent" (never "AI"), never say "favorite", use digits for numbers, and do not invent stats.` + "\n\n")
	fmt.Fprintf(&b, "Stats for %d:\n", r.Year)
	if r.Persona.Title != "" {
		fmt.Fprintf(&b, "- Title: %s\n", r.Persona.Title)
	}
	fmt.Fprintf(&b, "- Total: %s sessions across %s active days, %s messages, %s words\n",
		grouped(r.Total.Sessions), grouped(r.Total.ActiveDays), grouped(r.Total.MessagesFromMe), grouped(r.Total.WordsFromMe))
	var timing []string
	if r.Total.TotalRunMinutes > 0 {
		timing = append(timing, formatFocusDuration(r.Total.TotalRunMinutes)+" total run time")
	}
	if r.Total.LongestFocusMinutes > 0 {
		timing = append(timing, formatFocusDuration(r.Total.LongestFocusMinutes)+" longest focus")
	}
	if r.Total.LongestBackAndForth > 0 {
		timing = append(timing, grouped(r.Total.LongestBackAndForth)+" turns longest thread")
	}
	if r.Total.BusiestWeekday != "" {
		slot := r.Total.BusiestWeekday + " at " + HourLabel(r.Total.BusiestHour)
		if r.Total.BusiestMonth != "" {
			slot += " in " + r.Total.BusiestMonth
		}
		timing = append(timing, "busiest "+slot)
	}
	if len(timing) > 0 {
		fmt.Fprintf(&b, "- Timing: %s\n", strings.Join(timing, ", "))
	}
	if r.Total.Tokens != nil && r.Total.Tokens.Total > 0 {
		fmt.Fprintf(&b, "- Tokens: %s total\n", Compact(r.Total.Tokens.Total))
	}
	top := topAgentsBySessions(r.Agents, MaxCrewRows)
	if len(top) > 0 {
		parts := make([]string, 0, len(top))
		for _, id := range top {
			s := r.Agents[id]
			label := AgentNames[id]
			if label == "" {
				label = id
			}
			parts = append(parts, fmt.Sprintf("%s (%s sessions, %s messages)", label, grouped(s.Sessions), grouped(s.MessagesFromMe)))
		}
		fmt.Fprintf(&b, "- Top agents: %s\n", strings.Join(parts, ", "))
	}
	if s, ok := r.Agents[agent]; ok && s.Sessions > 0 {
		own := []string{grouped(s.Sessions) + " sessions", grouped(s.MessagesFromMe) + " messages"}
		if s.TotalRunMinutes > 0 {
			own = append(own, formatFocusDuration(s.TotalRunMinutes)+" total run time")
		}
		fmt.Fprintf(&b, "- Your stats (%s): %s\n", name, strings.Join(own, ", "))
	}
	return b.String()
}

func topAgentsBySessions(agents map[string]Stats, limit int) []string {
	var ids []string
	for id, s := range agents {
		if s.Sessions > 0 {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		si, sj := agents[ids[i]], agents[ids[j]]
		if si.Sessions != sj.Sessions {
			return si.Sessions > sj.Sessions
		}
		if si.MessagesFromMe != sj.MessagesFromMe {
			return si.MessagesFromMe > sj.MessagesFromMe
		}
		return ids[i] < ids[j]
	})
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return ids
}

// CleanAgentQuote normalizes stdout from an agent ask into one clean quote
// line suitable for the card, or "" when the reply is empty.
func CleanAgentQuote(raw string) string {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ReplaceAll(raw, "\r", "\n")
	var para []string
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if len(para) > 0 {
				break
			}
			continue
		}
		para = append(para, trimmed)
	}
	text := strings.Join(strings.Fields(strings.Join(para, " ")), " ")
	for {
		before := text
		switch {
		case len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"':
			text = strings.TrimSpace(text[1 : len(text)-1])
		case len(text) >= 2 && text[0] == '\'' && text[len(text)-1] == '\'':
			text = strings.TrimSpace(text[1 : len(text)-1])
		case len(text) >= 2 && text[0] == '`' && text[len(text)-1] == '`':
			text = strings.TrimSpace(text[1 : len(text)-1])
		case strings.HasPrefix(text, "\u201c") && strings.HasSuffix(text, "\u201d"):
			text = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(text, "\u201c"), "\u201d"))
		}
		if text == before {
			break
		}
	}
	if text == "" {
		return ""
	}
	if utf8.RuneCountInString(text) <= MaxAgentQuoteRunes {
		return text
	}
	runes := []rune(text)
	cut := MaxAgentQuoteRunes - 3
	if cut < 1 {
		cut = 1
	}
	prefix := string(runes[:cut])
	if sp := strings.LastIndexByte(prefix, ' '); sp > cut/2 {
		prefix = prefix[:sp]
	}
	return strings.TrimRight(prefix, " ,;:-") + "..."
}

// ApplyAgentQuotes validates and stores up to MaxAskAgents replies and
// rebuilds the report's cards.
func (r *Report) ApplyAgentQuotes(quotes []AgentQuote) {
	r.AgentQuotes = nil
	seen := map[string]bool{}
	for _, q := range quotes {
		if len(r.AgentQuotes) >= MaxAskAgents {
			break
		}
		if !containsAgent(q.Agent) || seen[q.Agent] {
			continue
		}
		line := CleanAgentQuote(q.Line)
		if line == "" {
			continue
		}
		seen[q.Agent] = true
		r.AgentQuotes = append(r.AgentQuotes, AgentQuote{Agent: q.Agent, Line: line})
	}
	r.Cards = buildCards(*r)
}

func containsAgent(id string) bool {
	for _, a := range Agents {
		if a == id {
			return true
		}
	}
	return false
}

// isAskPath reports whether path contains a directory segment created for a
// Wrapped ask temporary directory (raw or URL-escaped).
func isAskPath(path string) bool {
	if path == "" {
		return false
	}
	check := func(s string) bool {
		for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '/' || r == '\\' }) {
			if strings.HasPrefix(part, AskTempDirPrefix) {
				return true
			}
		}
		return false
	}
	if check(path) {
		return true
	}
	if unescaped, err := url.PathUnescape(path); err == nil && unescaped != path && check(unescaped) {
		return true
	}
	return false
}

// isAskEncodedDir reports whether a flattened directory label (such as
// Claude's "-tmp-fen-wrapped-ask-..." or Pi's "--tmp-fen-wrapped-ask-...--")
// belongs to a Wrapped ask temporary directory.
func isAskEncodedDir(name string) bool {
	if name == "" {
		return false
	}
	if strings.HasPrefix(name, AskTempDirPrefix) || strings.Contains(name, "-"+AskTempDirPrefix) {
		return true
	}
	return isAskPath(name)
}

// isAskPrompt reports whether a user message starts with AskPromptMarker.
func isAskPrompt(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), AskPromptMarker)
}
