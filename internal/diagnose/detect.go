package diagnose

import (
	"fmt"
	"strings"

	"fennec/internal/wrapped"
)

// Flag is one suspicious turn: which session, which of the person's
// messages (0-based turn index), and which pain. No content.
type Flag struct {
	Agent   string `json:"agent"`
	Session string `json:"session"`
	Turn    int    `json:"turn"`
	Pain    string `json:"pain"`
}

// Detector flags turns for one pain from metadata alone. Adding a pain's
// turn-level evidence means adding one Detector to Detectors.
type Detector struct {
	Pain string
	// Turns returns the turn indexes to flag in session i of st.order.
	Turns func(st *state, i int, m wrapped.SessionMeta) []int
}

// Detectors run in this order; each session's flags follow it.
var Detectors = []Detector{
	{PainStalled, func(st *state, _ int, m wrapped.SessionMeta) []int {
		// The first message after a pause of wrapped.LongGap or more.
		var out []int
		for k, msg := range m.Messages {
			if k > 0 && msg.At-max(m.Messages[k-1].At, m.Messages[k-1].AgentDone) >= wrapped.LongGap.Milliseconds() {
				out = append(out, msg.Index)
			}
		}
		return out
	}},
	{PainBabysitting, func(st *state, _ int, m wrapped.SessionMeta) []int {
		// A turn whose next (not steering) message came within
		// wrapped.QuickReturn of the agent finishing.
		var out []int
		for k, msg := range m.Messages {
			if k+1 < len(m.Messages) && !m.Messages[k+1].Steer && msg.AgentDone > 0 && msg.NextAt >= msg.AgentDone &&
				msg.NextAt-msg.AgentDone <= wrapped.QuickReturn.Milliseconds() {
				out = append(out, msg.Index)
			}
		}
		return out
	}},
	{PainOffline, func(st *state, i int, m wrapped.SessionMeta) []int {
		// The last message of a session cut mid-turn before going offline.
		if st.cutOffline[i] && len(m.Messages) > 0 {
			return []int{m.Messages[len(m.Messages)-1].Index}
		}
		return nil
	}},
	{PainReexplain, func(st *state, i int, m wrapped.SessionMeta) []int {
		// The long opening of a session that continues a folder.
		if st.continuation[i] && st.longOpening(m) {
			return []int{0}
		}
		return nil
	}},
}

func (st *state) detect() []Flag {
	var out []Flag
	for i, t := range st.order {
		if t.m.ID == "" {
			continue
		}
		for _, d := range Detectors {
			for _, turn := range d.Turns(st, i, t.m) {
				out = append(out, Flag{t.m.Agent, t.m.ID, turn, d.Pain})
			}
		}
	}
	return out
}

// MaxPromptTurns caps the turns listed in the agent prompt. They are taken
// newest first, in turn across pains, so every pain gets a share.
const MaxPromptTurns = 60

func promptFlags(flags []Flag) []Flag {
	by := map[string][]Flag{}
	for _, f := range flags {
		by[f.Pain] = append(by[f.Pain], f)
	}
	var out []Flag
	for len(out) < MaxPromptTurns {
		added := false
		for _, d := range Detectors {
			list := by[d.Pain]
			if len(list) == 0 || len(out) == MaxPromptTurns {
				continue
			}
			out = append(out, list[len(list)-1])
			by[d.Pain] = list[:len(list)-1]
			added = true
		}
		if !added {
			break
		}
	}
	return out
}

// AgentPrompt is a prompt for the person's own local agent (Claude Code,
// Codex or Cursor) that reads the flagged turns on this computer and
// answers with a block fen diagnose --paste accepts.
func AgentPrompt(r Result) string {
	var b strings.Builder
	b.WriteString(`You are helping me understand my own habits with coding agents. Work only on this computer; do not send anything anywhere.

Below is a list of turns in my local agent logs that a metadata-only check flagged. Each line is: agent, session ID, turn index, and the pattern it matched. The turn index is the 0-based position of my message among my messages in that session, in time order. Find each session in my local logs:
- claude: ~/.claude/projects/*/<session>.jsonl
- codex: ~/.codex/sessions/**/ or ~/.codex/archived_sessions/, the rollout file whose session_meta id is <session>
- cursor: Cursor's globalStorage state.vscdb (open it read-only), table cursorDiskKV, keys bubbleId:<session>:*
- pi, kimi, agy: their session folders under ~/.pi, ~/.kimi-code or ~/.gemini/antigravity-cli
Read only the flagged message and the agent's reply around it. Skip a session you cannot find.

Task: look for things I repeatedly do myself that an agent or a rules file could do or remember for me. Group them into categories you discover from the turns; there are no predefined categories. Ignore one-offs.

Answer with ONLY this block and nothing else, 1 to 8 categories, most frequent first:

BEGIN FEN-DIAGNOSE v1
category: <2 to 5 lowercase words naming what I keep doing>
count: <how many flagged turns show it, a whole number>
example: <one short paraphrase in your own words, at most 25 words; never quote me>
rule: <one line I could add to my rules file so the agent handles it>

category: ...
END FEN-DIAGNOSE

Rules for the block: no verbatim quotes, no quotation marks or backticks, no file paths, URLs, names of people, companies or repositories, and no secrets or keys. Keep each value on one line.

Flagged turns:
`)
	for _, f := range promptFlags(r.flags) {
		fmt.Fprintf(&b, "%s %s turn %d %s\n", f.Agent, f.Session, f.Turn, f.Pain)
	}
	if len(r.flags) == 0 {
		b.WriteString("(none)\n")
	}
	return b.String()
}
