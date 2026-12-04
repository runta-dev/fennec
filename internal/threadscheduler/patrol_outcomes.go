package threadscheduler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"

	"fennec/internal/board"
)

// FEN-442: what the patrol's findings led to. When the owner agent acts on
// a finding (a nudge, a retry), the ledger keeps an outcome with what was
// observable then: the gap, the command still running in the session (a
// tool call with no result), the thread. The patrol's next passes judge it
// from what the session shows after the action, not only from what the
// agent says:
//
//   - negative: it interrupted progress. A command was still running when
//     it was found, or the agent answered that it was running something;
//   - positive: it really was stuck. Nothing was running and the session
//     only moved again after the action, or the agent said it was stuck;
//   - unclear: neither after outcomeWait; kept, but no change should rest
//     on it.

// outcomeWait is how long an outcome may stay unjudged before it is
// unclear.
var outcomeWait = time.Hour

// PendingTool is the newest tool call in a Claude Code log's tail that has
// no result yet, i.e. a command still running: its name and what it runs
// (a Bash command, a file), and when it was called. Questions to the
// person are not commands.
func PendingTool(tail []byte) (string, time.Time) {
	type call struct {
		text string
		at   time.Time
	}
	calls := map[string]call{}
	var order []string
	for _, line := range bytes.Split(tail, []byte("\n")) {
		hasUse, hasResult := bytes.Contains(line, []byte(`"tool_use"`)), bytes.Contains(line, []byte(`"tool_result"`))
		if !hasUse && !hasResult {
			continue
		}
		var entry struct {
			Timestamp time.Time `json:"timestamp"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil {
			continue
		}
		var parts []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			ToolUseID string          `json:"tool_use_id"`
		}
		if json.Unmarshal(entry.Message.Content, &parts) != nil {
			continue
		}
		for _, p := range parts {
			switch p.Type {
			case "tool_use":
				if p.Name == "AskUserQuestion" || p.ID == "" {
					continue
				}
				calls[p.ID] = call{text: toolText(p.Name, p.Input), at: entry.Timestamp}
				order = append(order, p.ID)
			case "tool_result":
				delete(calls, p.ToolUseID)
			}
		}
	}
	for i := len(order) - 1; i >= 0; i-- {
		if c, ok := calls[order[i]]; ok {
			return c.text, c.at
		}
	}
	return "", time.Time{}
}

func toolText(name string, input json.RawMessage) string {
	var in struct {
		Command     string `json:"command"`
		Description string `json:"description"`
		FilePath    string `json:"file_path"`
		Prompt      string `json:"prompt"`
	}
	json.Unmarshal(input, &in)
	what := in.Command
	if what == "" {
		what = in.FilePath
	}
	if what == "" {
		what = in.Description
	}
	if what == "" {
		what = in.Prompt
	}
	if what == "" {
		return name
	}
	return name + ": " + clip(strings.Join(strings.Fields(what), " "), 200)
}

// SessionAfter is what a session's log shows after t: the agent's first
// words (its answer to a nudge) and whether it did anything at all.
func SessionAfter(tail []byte, t time.Time) (reply string, moved bool) {
	for _, line := range bytes.Split(tail, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"assistant"`)) {
			continue
		}
		var entry struct {
			Type      string    `json:"type"`
			Timestamp time.Time `json:"timestamp"`
			Message   struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.Type != "assistant" || !entry.Timestamp.After(t) {
			continue
		}
		moved = true
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(entry.Message.Content, &parts) == nil {
			for _, p := range parts {
				if p.Type == "text" && strings.TrimSpace(p.Text) != "" && reply == "" {
					reply = strings.TrimSpace(p.Text)
				}
			}
		}
		if reply != "" {
			return reply, true
		}
	}
	return reply, moved
}

// Evidence is what can be seen of a thread after an action on a finding.
type Evidence struct {
	// Reply is the agent's first words after the action ("" for none).
	Reply string
	// Moved: the session did something after the action.
	Moved bool
	// Running is the command running now ("" for none).
	Running string
	// Seen: the session's log could be read (else only time decides).
	Seen bool
}

var (
	// The agent says it was busy with something.
	busyWords = regexp.MustCompile(`(?i)\b(still running|was running|is running|in progress|waiting (for|on) (the )?(build|test|tests|compile|benchmark|profil\w*|command|run)|(build|test|tests|benchmark|profile|sampling|compile)\w* (is|are|was|were) (still )?(running|going)|long[- ]running)\b|还在(跑|运行|编译|测试|等)|正在(跑|运行|编译|构建|测试|采样)|在等(构建|编译|测试)`)
	// The agent says it was stuck, or the nudge made it notice.
	stuckWords = regexp.MustCompile(`(?i)\b(i was stuck|was stuck|got stuck|i('m| am) stuck|blocked on|hung|it hung|frozen|lost track|forgot to|sorry|my mistake|didn't notice|resuming|picking (it|this) back up)\b|卡住|卡在|忘了|没注意|抱歉|继续推进`)
)

// JudgeOutcome judges an action from what came after it; done is false
// while it is too early to tell.
func JudgeOutcome(o board.WatcherOutcome, ev Evidence, now time.Time) (verdict, why string, done bool) {
	reply := clip(strings.Join(strings.Fields(ev.Reply), " "), 160)
	switch {
	case ev.Reply != "" && busyWords.MatchString(ev.Reply) && !stuckWords.MatchString(ev.Reply):
		return board.OutcomeNegative, "the agent answered it was busy: " + reply, true
	case ev.Reply != "" && stuckWords.MatchString(ev.Reply) && !busyWords.MatchString(ev.Reply):
		return board.OutcomePositive, "the agent said it was stuck: " + reply, true
	case o.Running != "" && (ev.Moved || ev.Running != "" || now.Sub(o.At) >= outcomeWait):
		why := "a command was still running when it was nudged: " + o.Running
		if ev.Running != "" && ev.Running == o.Running {
			why += " (and kept running after)"
		}
		return board.OutcomeNegative, why, true
	case o.Running == "" && ev.Seen && ev.Moved && o.Kind == "stuck":
		why := fmt.Sprintf("nothing was running after %d min of silence; the session moved again only after the nudge", o.Gap)
		if reply != "" {
			why += ": " + reply
		}
		return board.OutcomePositive, why, true
	case o.Kind == "gone" && o.Verb == "retry":
		return board.OutcomePositive, "its process was gone; the retry restarted it", true
	case now.Sub(o.At) >= outcomeWait:
		return board.OutcomeUnclear, fmt.Sprintf("nothing telling within %s", minutes(outcomeWait)), true
	}
	return "", "", false
}

// JudgeOutcomes judges the project's pending outcomes of the patrol's
// findings from the threads' sessions now.
func (p Patrol) JudgeOutcomes(proj board.Project, list []board.Summary, sessions []Session) {
	f, err := p.Store.WatcherLogic(p.Project)
	if err != nil {
		return
	}
	pending := f.PendingOutcomes()
	if len(pending) == 0 {
		return
	}
	now := p.now()
	byNumber := map[int]board.Summary{}
	for _, s := range list {
		byNumber[s.Number] = s
	}
	byID := map[string]Session{}
	for _, s := range sessions {
		if old, ok := byID[s.ID]; ok && old.State == "live" && s.State != "live" {
			continue
		}
		byID[s.ID] = s
	}
	for _, o := range pending {
		if o.Watcher != PatrolName {
			continue
		}
		var ev Evidence
		if r, ok := byNumber[o.Number]; ok && p.Log != nil {
			if s, listed := byID[r.ExecutionSession()]; listed && s.State == "live" {
				if _, tail, err := p.Log.Tail(s.Address, s.ID, patrolTailBytes); err == nil {
					ev.Seen = true
					ev.Reply, ev.Moved = SessionAfter(tail, o.At)
					var started time.Time
					if n := len(r.Runs); n > 0 {
						started = r.Runs[n-1].Started
					}
					ev.Running, _, _, _ = p.runningCommand(s, started, tail)
				}
			}
			// What the agent wrote to the thread after it counts as its answer.
			if ev.Reply == "" {
				for _, m := range r.Messages {
					if m.Agent != "" && m.At.After(o.At) {
						ev.Reply, ev.Moved = m.Body, true
						break
					}
				}
			}
		}
		verdict, why, done := JudgeOutcome(o, ev, now)
		if !done {
			continue
		}
		if _, err := p.Store.JudgeWatcherOutcome(p.Project, o.ID, verdict, why, ev.Reply); err != nil {
			log.Printf("board patrol %s: outcome %d: %v", p.Project, o.ID, err)
		}
	}
}
