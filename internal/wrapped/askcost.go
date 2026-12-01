package wrapped

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"fennec/internal/runtime"
)

// AskCost is what one vote is expected to cost, in tokens the CLI itself
// reports: Input includes Cached. Known is false when nothing measured
// exists; the cost is then shown as unknown, never guessed.
type AskCost struct {
	Agent  string `json:"agent"`
	Input  int64  `json:"input_tokens"`
	Cached int64  `json:"cached_input_tokens"`
	Output int64  `json:"output_tokens"`
	Total  int64  `json:"total_tokens"`
	Source string `json:"source"`
	Known  bool   `json:"known"`
}

// AskBaseline is one CLI's usage on a measured one-shot run. Most of a
// vote's cost is the CLI's own system prompt and tool definitions, which
// the measured run includes.
type AskBaseline struct {
	Input, Cached, Output int64
	PromptChars           int
	Source                string
}

// baselinePrompt is the prompt of the measured runs.
const baselinePrompt = "Reply with exactly one word: ok. Do not use any tools."

// AskBaselines are measured from real runs, one per CLI:
//
//	codex   codex-cli 0.172.0 on macOS, 2026-11-30, with askArgs and
//	        baselinePrompt: 20,238 input tokens (15,232 of them cached)
//	        and 5 output tokens, from its turn.completed usage.
//
// Claude Code and cursor-agent have no measured run yet (Claude Code was
// not installed where codex was measured, and cursor-agent was skipped
// rather than signed in), so without recorded usage their cost is unknown.
var AskBaselines = map[string]AskBaseline{
	"codex": {Input: 20238, Cached: 15232, Output: 5, PromptChars: len(baselinePrompt), Source: "measured codex-cli 0.172.0 run"},
}

// AskReplyTokens is the output allowance for one vote line (at most about
// a hundred characters), on top of the measured output.
const AskReplyTokens = 60

// EstimateAskCost prefers usage the CLI recorded for a past headless run
// on this computer, then the measured baseline. Either way the prompt's
// difference from the measured prompt is added at four characters a
// token, the only part not measured.
func EstimateAskCost(home, agent, prompt string) AskCost {
	b, ok := RecordedAskBaseline(home, agent)
	if !ok {
		b, ok = AskBaselines[agent]
	}
	if !ok {
		return AskCost{Agent: agent, Source: "no measured run"}
	}
	c := AskCost{Agent: agent, Input: b.Input + int64(len(prompt)-b.PromptChars)/4, Cached: b.Cached, Output: b.Output + AskReplyTokens, Source: b.Source, Known: true}
	c.Input = max(c.Input, c.Cached)
	c.Total = c.Input + c.Output
	return c
}

// RecordedAskBaseline reads the first request of the latest headless run
// a CLI recorded: a Codex rollout started by codex exec (originator
// codex_exec), or a Claude Code log from print mode (entrypoint sdk-cli).
// Only usage counts and the run's time are read. Runs fen starts are
// ephemeral and never recorded.
func RecordedAskBaseline(home, agent string) (AskBaseline, bool) {
	var best AskBaseline
	bestAt, found := int64(0), false
	consider := func(at int64, b AskBaseline) {
		if at > bestAt || !found {
			best, bestAt, found = b, at, true
		}
	}
	switch agent {
	case "codex":
		rolloutName := func(n string) bool {
			return strings.HasPrefix(n, "rollout-") && (strings.HasSuffix(n, ".jsonl") || strings.HasSuffix(n, ".jsonl.zst"))
		}
		for _, dir := range runtime.AgentHomes(home, "codex") {
			for _, root := range []string{"sessions", "archived_sessions"} {
				for _, file := range logFiles(filepath.Join(dir, root), rolloutName) {
					exec, done := false, false
					var at int64
					eachLine(file, func(line []byte, _ int64) {
						if done {
							return
						}
						var r struct {
							Type      string `json:"type"`
							Timestamp string `json:"timestamp"`
							Payload   struct {
								Type       string `json:"type"`
								Originator string `json:"originator"`
								Info       *struct {
									Last struct {
										Input  int64 `json:"input_tokens"`
										Cached int64 `json:"cached_input_tokens"`
										Output int64 `json:"output_tokens"`
									} `json:"last_token_usage"`
								} `json:"info"`
							} `json:"payload"`
						}
						if json.Unmarshal(line, &r) != nil {
							return
						}
						switch {
						case r.Type == "session_meta":
							exec, at = r.Payload.Originator == "codex_exec", timeMS(r.Timestamp)
							done = !exec
						case exec && r.Type == "event_msg" && r.Payload.Type == "token_count" && r.Payload.Info != nil && r.Payload.Info.Last.Input > 0:
							l := r.Payload.Info.Last
							consider(at, AskBaseline{l.Input, l.Cached, l.Output, -1, "recorded codex exec run"})
							done = true
						}
					})
				}
			}
		}
	case "claude":
		for _, file := range claudeFiles(home) {
			done := false
			eachLine(file, func(line []byte, _ int64) {
				if done {
					return
				}
				var r struct {
					Type       string `json:"type"`
					Entrypoint string `json:"entrypoint"`
					Timestamp  string `json:"timestamp"`
					Message    struct {
						Usage *struct {
							Input         int64 `json:"input_tokens"`
							Output        int64 `json:"output_tokens"`
							CacheCreation int64 `json:"cache_creation_input_tokens"`
							CacheRead     int64 `json:"cache_read_input_tokens"`
						} `json:"usage"`
					} `json:"message"`
				}
				if json.Unmarshal(line, &r) != nil {
					return
				}
				if r.Entrypoint != "" && r.Entrypoint != "sdk-cli" {
					done = true
					return
				}
				if u := r.Message.Usage; r.Type == "assistant" && r.Entrypoint == "sdk-cli" && u != nil {
					in := u.Input + u.CacheCreation + u.CacheRead
					consider(timeMS(r.Timestamp), AskBaseline{in, u.CacheRead, u.Output, -1, "recorded claude print run"})
					done = true
				}
			})
		}
	}
	if found && best.PromptChars < 0 {
		// The recorded prompt is unknown: count the new prompt in full.
		best.PromptChars = 0
	}
	return best, found
}
