package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"fennec/internal/board"
)

// demandTool lets the owner agent post a proposal card for a new thread
// when human approval is required (direction, design, removal, spending,
// publishing). Approving files the thread; rejecting records the reason.
var demandTool = map[string]any{
	"name": "demand",
	"description": "Post a proposal card for a new thread when work needs the person's approval (direction, design, removal, spending, publishing). " +
		"action=propose posts a card with title, what and evidence: the person approves (the thread is filed) or rejects with one tap. " +
		"The card is the message: don't also describe it in a post.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"propose"}},
			"title":  map[string]any{"type": "string", "description": "propose: the thread's title, in the person's language, a few words. Never include OKR/KR labels or terms (such as [O1·KR1], O1·KR1, KR, OKR, or objective)."},
			"what":   map[string]any{"type": "string", "description": "propose: one sentence of what the thread does, in the person's language, decidable in five seconds on a phone. No internal terms or OKR/KR labels."},
			"evidence": map[string]any{"type": "array", "description": "propose: 1 to 3 threads or messages it comes from, each with a short quote or summary in the person's language.",
				"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"ref", "text"},
					"properties": map[string]any{
						"ref":  map[string]any{"type": "string", "description": "FEN-12, or #12 for a channel message."},
						"text": map[string]any{"type": "string"},
					}}},
		},
		"required":             []string{"action", "title", "what", "evidence"},
		"additionalProperties": false,
	},
}

func (t Tools) demand(raw json.RawMessage) (string, error) {
	var in struct {
		Action, Title, What string
		Evidence            []board.DemandEvidence
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	if in.Action != "propose" {
		return "", errors.New("action is propose")
	}
	idea := board.DemandIdea{Title: in.Title, Evidence: in.Evidence}
	for i := range idea.Evidence {
		if p, n, err := t.find(idea.Evidence[i].Ref); err == nil {
			idea.Evidence[i].Ref = fmt.Sprintf("%s-%d", p.Key, n)
		}
	}
	seen := 0
	if t.Seen != nil {
		seen = *t.Seen
	}
	m, err := t.Store.ProposeDemand(t.Project, idea, in.What, seen)
	if err != nil {
		return "", err
	}
	t.Credit.give(board.DemandReviewName)
	return fmt.Sprintf("Proposal card #%d posted. Approving files the thread; a rejection's reason goes to the project's taste. Don't repeat it in a post.", m.ID), nil
}

func init() {
	toolList = append(toolList, demandTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": demandTool["name"], "description": demandTool["description"], "parameters": demandTool["inputSchema"],
	}})
}

// digestEvery: the triggers' activity is summed up in the channel at most
// this often (#572).
const digestEvery = 20 * time.Hour

// triggerActivity is what triggers and self-acceptance did since: threads a
// fix trigger filed, trigger threads closed, and threads the owner agent
// self-accepted (FEN-688).
func (r Runner) triggerActivity(project string, since, now time.Time) []board.IngestionEvent {
	feed, err := r.Store.Ingestions(project)
	if err != nil {
		return nil
	}
	// No summary yet: everything (both kinds are new with #546 and #570).
	var out []board.IngestionEvent
	for _, e := range feed.Events {
		if e.At.After(since) && e.At.Before(now.Add(time.Second)) && (e.Code == "fix" || e.Code == "closed" || e.Code == "self_accepted") {
			out = append(out, e)
		}
	}
	return out
}

// digestSection hands the owner agent the triggers' and self-acceptance
// activity to sum up in the day's one summary message (FEN-688).
func digestSection(activity []board.IngestionEvent, loc *time.Location) string {
	var selfAccepted, triggers []board.IngestionEvent
	for _, e := range activity {
		if e.Code == "self_accepted" {
			selfAccepted = append(selfAccepted, e)
		} else {
			triggers = append(triggers, e)
		}
	}
	var b strings.Builder
	b.WriteString("\n## Daily summary (at most one message per day)\n\n")
	if len(selfAccepted) > 0 {
		b.WriteString("Threads you self-accepted since the last summary:\n")
		for _, e := range selfAccepted[max(0, len(selfAccepted)-20):] {
			fmt.Fprintf(&b, "- %s %s: %s\n", stamp(e.At, loc, "01-02 15:04"), e.Ref, oneLine(e.Text, 160))
		}
		b.WriteString("\n")
	}
	if len(triggers) > 0 {
		b.WriteString("Monitor/maintenance activity since the last summary (internal upkeep; omit unless it produced a user-visible outcome):\n")
		for _, e := range triggers[max(0, len(triggers)-20):] {
			fmt.Fprintf(&b, "- %s %s: %s\n", stamp(e.At, loc, "01-02 15:04"), e.Ingestion, oneLine(e.Text, 160))
		}
		b.WriteString("\n")
	}
	b.WriteString("This is the day's only summary: write ONE short silent message (notify=false) in the person's language with a 2–3 sentence plain-language summary in post.text grouping only outcomes the person cares about (requests they filed, visible feature or UX changes). Omit CI fixes, smoke tests, internal refactors, and monitor upkeep; if nothing user-facing is worth reporting, post nothing. Do not list every thread in post.text. To keep one-click Reopen available for the self-accepted threads covered, pass them in post.items with action=\"reopen\" (one short result line per thread, no background or verification steps); clients collapse that list by default behind \"View all N items\".\n")
	return b.String()
}

// onlyTriggerThreads reports whether the thread events among messages are
// all about threads a trigger opened (#570, #572).
func (r Runner) onlyTriggerThreads(project string, messages []board.MainMessage) bool {
	n := 0
	for _, m := range messages {
		if m.Event == nil {
			continue
		}
		req, err := r.Store.Request(project, m.Event.Number)
		if err != nil || req.Trigger == "" {
			return false
		}
		n++
	}
	return n > 0
}
