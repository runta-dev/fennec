package board

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

const NeedsFollowupBase = 20 * time.Minute

type NeedsFollowup struct {
	Since       time.Time `json:"since"`
	LastWake    time.Time `json:"last_wake,omitempty"`
	LastMention time.Time `json:"last_mention,omitempty"`
	Attempts    int       `json:"attempts,omitempty"`
}

func (f NeedsFollowup) interval() time.Duration {
	return min(NeedsFollowupBase*time.Duration(1<<min(f.Attempts, 7)), 24*time.Hour)
}

func (f NeedsFollowup) due(now time.Time) bool {
	anchor := f.Since
	if f.LastWake.After(anchor) {
		anchor = f.LastWake
	}
	if f.LastMention.After(anchor) {
		anchor = f.LastMention
	}
	return !now.Before(anchor.Add(f.interval()))
}

func (f NeedsFollowup) requested(channel MainChannel) bool {
	through := channel.Handled
	if channel.InFlight != nil {
		through = *channel.InFlight
	}
	for _, message := range channel.Messages {
		if message.ID > through && message.Wake != nil && message.Wake.Kind == "needs-you" && message.At.Equal(f.LastWake) {
			return true
		}
	}
	return false
}

func (c *MainChannel) trackNeedsMentions() {
	if len(c.NeedsFollowups) == 0 {
		return
	}
	for _, message := range c.Messages {
		if !message.Agent || message.System || message.Quiet || message.Notice != "" {
			continue
		}
		// FEN-545: a decision message asks about its thread.
		if p := message.Proposal; p != nil && p.Decision != nil {
			if state, exists := c.NeedsFollowups[p.Decision.Ref]; exists && message.At.After(state.LastMention) && !message.At.Before(state.Since) {
				state.LastMention = message.At
				c.NeedsFollowups[p.Decision.Ref] = state
			}
		}
		// FEN-536: this runs on every owner wake and channel write; the
		// regexp over every agent message took most of the 10 ms wake
		// budget. A message that names a tracked request contains its
		// reference, so the rest are skipped without changing the result.
		if !mentionsAny(message.Body, c.NeedsFollowups) {
			continue
		}
		for _, ref := range needsReference.FindAllString(message.Body, -1) {
			state, exists := c.NeedsFollowups[ref]
			if exists && message.At.After(state.LastMention) && !message.At.Before(state.Since) {
				state.LastMention = message.At
				c.NeedsFollowups[ref] = state
			}
		}
	}
}

func mentionsAny(body string, refs map[string]NeedsFollowup) bool {
	for ref := range refs {
		if strings.Contains(body, ref) {
			return true
		}
	}
	return false
}

var needsReference = regexp.MustCompile(`\b[A-Za-z][A-Za-z0-9_-]*-[0-9]+\b`)

func needsSince(request Request) time.Time {
	if request.Question != nil && !request.Question.At.IsZero() {
		return request.Question.At
	}
	if len(request.Runs) > 0 {
		if finished := request.Runs[len(request.Runs)-1].Finished; finished != nil {
			return *finished
		}
	}
	return request.Updated
}

func (s Store) needsRequests(project string) (Project, []Request, error) {
	proj, err := s.Project(project)
	if err != nil {
		return proj, nil, err
	}
	list, err := s.sharedRequests(project)
	if err != nil {
		return proj, nil, err
	}
	var requests []Request
	for _, summary := range list {
		if summary.Status != NeedsYou {
			continue
		}
		request, err := s.Request(project, summary.Number)
		if err != nil {
			return proj, nil, err
		}
		if request.Status == NeedsYou {
			requests = append(requests, request)
		}
	}
	return proj, requests, nil
}

func needsStates(proj Project, requests []Request, channel *MainChannel) {
	states := make(map[string]NeedsFollowup, len(requests))
	for _, request := range requests {
		ref := fmt.Sprintf("%s-%d", proj.Key, request.Number)
		state := channel.NeedsFollowups[ref]
		since := needsSince(request)
		if !state.Since.Equal(since) {
			state = NeedsFollowup{Since: since}
		}
		states[ref] = state
	}
	channel.NeedsFollowups = states
	channel.trackNeedsMentions()
}

// NeedsYouContext is the prompt section on the project's needs-you
// requests, read with the channel as it is now.
func (s Store) NeedsYouContext(project string, now time.Time) (string, error) {
	return s.needsYouContext(project, nil, now)
}

// NeedsYouContextIn is NeedsYouContext with the channel the caller has
// already read (FEN-536): the owner's wake builds its prompt from one read,
// and reading the channel again cost a second decode of the whole file.
func (s Store) NeedsYouContextIn(project string, channel MainChannel, now time.Time) (string, error) {
	return s.needsYouContext(project, &channel, now)
}

func (s Store) needsYouContext(project string, read *MainChannel, now time.Time) (string, error) {
	proj, requests, err := s.needsRequests(project)
	if err != nil || len(requests) == 0 {
		return "", err
	}
	var channel MainChannel
	if read != nil {
		channel = *read
	} else if channel, err = s.Main(project); err != nil {
		return "", err
	}
	needsStates(proj, requests, &channel)
	var text strings.Builder
	text.WriteString("\n# Needs you: take responsibility for progress\n\nDo not wait for the person to discover these requests. First use TASTE and existing authorization to decide and act with thread answer or follow_up. If the goal is achieved and only a login or other separable tail remains, finish the achieved work and split the remainder. Ask the person only for something only they can supply (credentials, product decisions, spending, external publication). Put each to the person with thread action=ask (or form kind=task for manual steps): its own short message, the exact decision and your recommendation in one or two sentences, never inside a summary or another post. Do not resend unanswered questions when the person has not replied; if new evidence changes what you need to ask, calling thread action=ask or form for the same thread edits the existing pending message in place silently. When the person answers here, route the answer to the corresponding thread with answer or follow_up; never invent consent.\n")
	for _, request := range requests {
		ref := fmt.Sprintf("%s-%d", proj.Key, request.Number)
		state := channel.NeedsFollowups[ref]
		mention := "not yet mentioned in the channel"
		if !state.LastMention.IsZero() {
			mention = LocalTime(state.LastMention, proj.Location(), "2006-01-02 15:04")
		}
		fmt.Fprintf(&text, "\n## %s · %s\nWaiting: %s; last channel mention: %s; follow-up due: %t\n", ref, request.Title, max(time.Duration(0), now.Sub(state.Since)).Round(time.Minute), mention, state.due(now) || state.requested(channel))
		if request.Question != nil {
			fmt.Fprintf(&text, "Question: %s\n", request.Question.Text)
			for _, item := range request.Question.Items {
				fmt.Fprintf(&text, "%s\n", item.Question)
				for _, option := range item.Options {
					fmt.Fprintf(&text, "- %s: %s\n", option.Label, option.Description)
				}
			}
			if request.Answer != nil {
				text.WriteString("An answer is already recorded: check delivery and recovery; do not ask the person again.\n")
			}
		}
		if request.Ask != nil {
			fmt.Fprintf(&text, "Your last ask (decision message #%d): %s\n", request.Ask.Message, request.Ask.Text)
		}
		if message, ok := LastAgentMessage(request); ok {
			body := truncateNeedsBody(message.Body, 800)
			fmt.Fprintf(&text, "Agent's question / recommendation:\n%s\n", body)
		}
	}
	return text.String(), nil
}

func truncateNeedsBody(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return strings.TrimRight(string(r[:maxRunes]), " \t\n") + "\n… (truncated; thread_read has the full message)"
}

// hasPendingAsk reports whether thread number already has an unanswered
// pending decision or form message in channel (FEN-688).
func hasPendingAsk(channel MainChannel, request Request) bool {
	lastAgent, hasLast := LastAgentMessage(request)
	for i := len(channel.Messages) - 1; i >= 0; i-- {
		m := channel.Messages[i]
		pending := false
		if m.Proposal != nil && m.Proposal.Decision != nil && m.Proposal.Decision.Number == request.Number && m.Proposal.State == ProposalPending {
			pending = true
		} else if m.Form != nil && m.Form.Number == request.Number && m.Form.State == "pending" {
			pending = true
		}
		if !pending {
			continue
		}
		askedAt := m.At
		if m.EditedAt != nil && m.EditedAt.After(askedAt) {
			askedAt = *m.EditedAt
		}
		if !hasLast || !lastAgent.At.After(askedAt) {
			return true
		}
	}
	return false
}

func (s Store) FollowUpNeedsYou(project, ingestion string, now time.Time) (bool, error) {
	proj, requests, err := s.needsRequests(project)
	if err != nil {
		return false, err
	}
	fired := false
	_, err = s.changeMain(project, func(channel *MainChannel) error {
		needsStates(proj, requests, channel)
		if channel.Working || channel.InFlight != nil || len(channel.MainPending()) > 0 {
			return nil
		}
		var due []string
		for _, request := range requests {
			if request.Question != nil && request.Answer != nil {
				continue
			}
			// FEN-688: never resend an unanswered ask while the pending message
			// is still waiting and nothing new arrived from the thread's agent.
			if hasPendingAsk(*channel, request) {
				continue
			}
			ref := fmt.Sprintf("%s-%d", proj.Key, request.Number)
			state := channel.NeedsFollowups[ref]
			if !state.due(now) {
				continue
			}
			due = append(due, ref)
			state.LastWake = now
			state.Attempts++
			channel.NeedsFollowups[ref] = state
		}
		if len(due) == 0 {
			return nil
		}
		wake := OwnerWake{Ingestion: ingestion, Kind: "needs-you", Finding: "Follow up on unanswered requests", Count: len(due)}
		channel.Messages = append(channel.Messages, MainMessage{ID: channel.Next, Author: MainEventAuthor, System: true, Quiet: true, Wake: &wake, At: now,
			Body: "Needs-you follow-up is due for: " + strings.Join(due, ", ") + ". Review all current needs-you requests supplied in this turn. Resolve what you can yourself; ask each remaining human question once with thread action=ask or form (do not repeat already-pending asks)."})
		channel.Next++
		fired = true
		return nil
	})
	if err == nil && fired {
		err = s.LedgerFired(project, ingestion)
	}
	return fired, err
}
