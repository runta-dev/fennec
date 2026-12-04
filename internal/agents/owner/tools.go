// Package owner answers the projects' main channels (FEN-291; one per
// project since FEN-298). A channel is not an agent session: every message the person posts (or burst of them)
// starts a fresh owner agent run, a goroutine of the thread service that
// calls the model through Magpie, and only Magpie (FEN-314). Its tools are
// `post`, its message in the channel, `thread`, which files a Fennec thread,
// changes a thread's status or sends a follow-up to the agent working on a
// thread, the read-only thread lookup tools (FEN-350) and the read-only
// history tools. Messages the person posts while
// it works interrupt it and are handed to it.
package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"fennec/internal/board"
)

// Tools is what the owner agent can do; Author is the person it acts for:
// threads it files and follow-ups it sends are theirs. Project is the one
// the agent owns (FEN-298): it posts in that project's channel and acts
// on that project's threads only.
type Tools struct {
	traces  *runTraces
	Store   Board
	Author  string
	Project string
	// Given are the IDs of the person's channel messages handed to this run
	// so far: a thread it files keeps them as its origin, the person's own
	// words (FEN-330), unless it names others in request_messages.
	Given *[]int
	// Seen is the id of the newest channel message handed to this run; a
	// post passes it on, so the channel stops showing the agent working
	// once it has answered everything it was given (FEN-346).
	Seen *int
	// Reviews are the review events handed to this run (FEN-338): a
	// post's Mark done can only be for these threads.
	Reviews *Reviews
	// Findings are the ingestion findings this run was woken for, by thread
	// number (FEN-334): what it does about those threads is recorded in the
	// Ingestions feed.
	Findings map[int]board.OwnerWake
	// Watchers are the ingestions whose findings woke this run, while
	// nothing else (the person, a finished thread) did: its posts are
	// tagged with them (FEN-410). Empty once anything else is handed over.
	Watchers *[]string
	// Wakes are every watcher wake handed to this run (even when mixed with
	// thread events or messages), so Work progress can record its actions.
	Wakes *[]board.OwnerWake
	// Ingestions is the supervisor, for the ingestion tool; nil outside the
	// thread service.
	Ingestions IngestionControl
	// Credit records which watchers' wakes this run did something about,
	// for the watcher ledger (FEN-442); nil records nothing.
	Credit *Credit
	// Model is the model the run is on (FEN-485): its posts record it.
	Model *string
	// Usage reads the subscriptions' room (Runner.Usage), for the agent of
	// a thread it files (dispatch.go, FEN-491); nil leaves it as asked.
	Usage func() *Usage
	// postRefused is set by the post tool when any requested Mark done button
	// was refused (FEN-938), so direct.go checks a boolean instead of parsing
	// postAnswer's English text.
	postRefused *bool
	// DiscordReply sends a reply to a Discord channel, thread, or DM (FEN-554).
	DiscordReply DiscordReplyFunc
	// DiscordWebSend sends a Discord message as the logged-in web user (FEN-554).
	DiscordWebSend DiscordWebSendFunc
	// Outbound drafts and sends approved messages to outside people (FEN-715).
	Outbound *Outbound
	// NotionReply posts a comment to a Notion page or discussion thread (FEN-714).
	NotionReply NotionReplyFunc
}

// Reviews tracks the "→ review" events handed to one run and which of
// them a post already reports.
type Reviews struct {
	Events []board.MainMessage
	// Person: the run was also given a message from the person, so a post
	// covers review events only when it names them.
	Person  bool
	claimed map[int]bool
}

// Add records messages handed to the run.
func (r *Reviews) Add(messages []board.MainMessage) {
	for _, m := range messages {
		if board.IsReviewEvent(m) {
			r.Events = append(r.Events, m)
		} else if !m.Agent && !m.System {
			r.Person = true
		}
	}
}

// claim picks the review events a post reports: those of refs (thread
// references, e.g. FEN-12), or with refs nil, all not yet reported when
// the run was started for events only. A thread no longer in review gets
// no button, unless it is done (FEN-412: the person may accept it before
// the post is made; it is stored and shows "✓ Done"). It returns the
// thread numbers, the event ids and what it refused, for the tool's answer.
func (t Tools) claim(refs []string) (numbers, events []int, refused []string) {
	r := t.Reviews
	if r == nil {
		return nil, nil, refs
	}
	if r.claimed == nil {
		r.claimed = map[int]bool{}
	}
	key := ""
	if p, err := t.Store.Project(t.Project); err == nil {
		key = p.Key
	}
	inReview := func(n int) bool { return t.acceptable(n) }
	// The newest event of each thread.
	newest := map[int]board.MainMessage{}
	var order []int
	for _, e := range r.Events {
		if _, ok := newest[e.Event.Number]; !ok {
			order = append(order, e.Event.Number)
		}
		newest[e.Event.Number] = e
	}
	take := func(n int) bool {
		e, ok := newest[n]
		if !ok || !inReview(n) || slices.Contains(numbers, n) {
			return false
		}
		r.claimed[n] = true
		numbers = append(numbers, n)
		events = append(events, e.ID)
		return true
	}
	if refs == nil {
		if !r.Person {
			for _, n := range order {
				if !r.claimed[n] {
					take(n)
				}
			}
		}
		return
	}
	for _, ref := range refs {
		n, ok := refNumber(ref, key)
		if !ok || !take(n) {
			refused = append(refused, ref)
		}
	}
	return
}

// acceptable reports whether thread n of this project can be stored as a
// post's review: in review now, or already done (FEN-412: a list that
// names a thread the person accepted earlier keeps its item, shown as
// "✓ Done", instead of dropping it). A thread back at work is refused.
func (t Tools) acceptable(n int) bool {
	q, err := t.Store.Request(t.Project, n)
	return err == nil && (q.Status == board.Review || q.Status == board.Resolved)
}

// isDone reports whether thread n of this project is done.
func (t Tools) isDone(n int) bool {
	q, err := t.Store.Request(t.Project, n)
	return err == nil && q.Status == board.Resolved
}

// claimItem accepts a review-list item's thread: any thread of this
// project in review now or already done (a list asks the person to accept
// each item, events or not). It returns the number (0 if refused) and the
// thread's review event handed to this run, if one was.
func (t Tools) claimItem(ref string) (number, event int, ok bool) {
	key := ""
	if p, err := t.Store.Project(t.Project); err == nil {
		key = p.Key
	}
	n, ok := refNumber(ref, key)
	if !ok {
		return 0, 0, false
	}
	if !t.acceptable(n) {
		return 0, 0, false
	}
	if r := t.Reviews; r != nil {
		if r.claimed == nil {
			r.claimed = map[int]bool{}
		}
		r.claimed[n] = true
		for _, e := range r.Events {
			if e.Event.Number == n {
				event = e.ID
			}
		}
	}
	return n, event, true
}

// doneRefs names the threads of numbers that are done already.
func (t Tools) doneRefs(numbers []int) []string {
	key := ""
	if p, err := t.Store.Project(t.Project); err == nil {
		key = p.Key
	}
	var out []string
	for _, n := range numbers {
		if t.isDone(n) {
			if key == "" {
				out = append(out, fmt.Sprintf("#%d", n))
			} else {
				out = append(out, fmt.Sprintf("%s-%d", key, n))
			}
		}
	}
	return out
}

// postAnswer is the post tool's answer: which threads show "✓ Done"
// instead of a button (FEN-412: so the agent doesn't take a missing
// button for a fault), and which got nothing.
func postAnswer(m board.MainMessage, done, refused []string) string {
	out := "Posted to the channel."
	if m.EditedAt != nil {
		out = fmt.Sprintf("Edited message #%d in place.", m.ID)
	}
	if len(done) > 0 {
		out += fmt.Sprintf(" %s already done: shown as \"✓ Done\" where its Mark done would be; nothing for the person to do.", strings.Join(done, ", "))
	}
	if len(refused) > 0 {
		out += fmt.Sprintf(" No Mark done for %s: not a thread of this project in review or done (review also needs its review event to have been given to you).", strings.Join(refused, ", "))
	}
	return out
}

func parseReplaceTarget(raw json.RawMessage) (id int, reviewList bool, err error) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0, false, nil
	}
	var num int
	if json.Unmarshal(raw, &num) == nil {
		if num <= 0 {
			return 0, false, errors.New("replace message id must be positive")
		}
		return num, false, nil
	}
	var str string
	if json.Unmarshal(raw, &str) != nil {
		return 0, false, errors.New("replace must be \"review_list\" or a message id")
	}
	str = strings.TrimSpace(str)
	if str == "" {
		return 0, false, nil
	}
	if str == "review_list" || str == "latest_review_list" {
		return 0, true, nil
	}
	str = strings.TrimPrefix(str, "#")
	num, convErr := strconv.Atoi(str)
	if convErr != nil || num <= 0 {
		return 0, false, errors.New("replace must be \"review_list\" or a message id")
	}
	return num, false, nil
}

// refNumber reads "FEN-12" (or "#12", "12") as 12.
func refNumber(ref, key string) (int, bool) {
	ref = strings.TrimSpace(ref)
	if key != "" && len(ref) > len(key)+1 && strings.EqualFold(ref[:len(key)+1], key+"-") {
		ref = ref[len(key)+1:]
	}
	ref = strings.TrimPrefix(ref, "#")
	n, err := strconv.Atoi(ref)
	return n, err == nil && n > 0
}

// personIDs lists the IDs of the person's messages among messages.
func personIDs(messages []board.MainMessage) []int {
	var out []int
	for _, m := range messages {
		if !m.Agent && !m.System {
			out = append(out, m.ID)
		}
	}
	return out
}

var toolList = []map[string]any{
	{
		"name":        "form",
		"description": "Ask the person using an inline form. Use kind decision for approval, task for an action they must do (done/cannot), form for fields. Fields have id, label, kind (single/multi/text), required, options [{id,label}], other, format (email/url/number). Stepwise shows one field at a time. Optional number routes the response to a thread. Responses wake you as structured JSON. Do not request passwords, credentials or payment details.",
		"inputSchema": map[string]any{
			"type": "object", "required": []string{"question", "form"}, "additionalProperties": false,
			"properties": map[string]any{
				"question": map[string]any{"type": "string"},
				"previews": previewSchema(),
				"form": map[string]any{"type": "object", "required": []string{"kind"}, "properties": map[string]any{
					"entry":  actionEntrySchema(),
					"kind":   map[string]any{"type": "string", "enum": []string{"form", "decision", "task"}},
					"number": map[string]any{"type": "integer"}, "stepwise": map[string]any{"type": "boolean"},
					"question_id": map[string]any{"type": "string", "description": "For a thread waiting on a native question, use its exact question ID. Fields must preserve its question order, labels and option order, with required=true; a permission question needs kind=decision. Omitted IDs are captured from the current question."},
					"fields": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"id", "label", "kind"}, "properties": map[string]any{
						"id": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"},
						"kind":     map[string]any{"type": "string", "enum": []string{"single", "multi", "text"}},
						"required": map[string]any{"type": "boolean"}, "other": map[string]any{"type": "boolean"},
						"format":  map[string]any{"type": "string", "enum": []string{"email", "url", "number"}},
						"options": map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": []string{"id", "label"}, "properties": map[string]any{"id": map[string]any{"type": "string"}, "label": map[string]any{"type": "string"}}}},
					}}},
				}},
			},
		},
	},
	{
		"name":        "finish",
		"description": "End this turn explicitly, without another model call. Put last in the same batch as final actions once no further results need inspection. Human messages must already be answered with post. Any tool error or refused review button cancels finish so you can recover. Do not use with lookups whose results you still need.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
	},
	{
		"name":        "post",
		"description": "Post a message to the project's channel. This is the only way the person sees anything you say: your plain text output is never shown. Use Markdown; keep it short.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string", "description": "The message, in the person's language."},
				"review": map[string]any{"type": "array", "items": map[string]any{"type": "string"},
					"description": "Threads (e.g. FEN-12) that went to review which this message reports, so the person can accept them: each gets a Mark done button under the message (\"✓ Done\" once it is done, also when it already is). Only threads whose review event you were given; never a thread you merely mention. Default: when you were started for thread events only and give no items, all review events no earlier post covered; [] for none."},
				"items": map[string]any{"type": "array",
					"description": "A list of threads, one item per thread, shown after text, each with its own button right after the item. For human review checklists (action=\"review\", default), each item gets Mark done (or \"✓ Done\" once done). For the daily summary of self-accepted threads, put the 2–3 sentence user-facing summary in text and pass the covered threads here with action=\"reopen\" (clients collapse them behind \"View all N items\" with one-click Reopen when expanded).",
					"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"ref", "text"},
						"properties": map[string]any{
							"ref":    map[string]any{"type": "string", "description": "The thread, e.g. FEN-12."},
							"text":   map[string]any{"type": "string", "description": "The item, Markdown: for action=\"review\", the thread and its title, background, what was done, and how to verify it; for action=\"reopen\" (daily self-accepted summary), only a single short result line with the thread ref and outcome — no background, no verification steps."},
							"action": map[string]any{"type": "string", "enum": []string{"review", "reopen"}, "description": "Button action: \"review\" (default, Mark done) or \"reopen\" (one-click Reopen for self-accepted threads in the daily summary)."},
						}}},
				"after":       map[string]any{"type": "string", "description": "Text after the items, if any."},
				"replace":     map[string]any{"description": "Edit an existing message in place instead of posting a new one. Pass \"review_list\" to update the active review checklist in place, or a message ID (e.g. 42 or \"#42\")."},
				"images":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional ids of images or files to show with it: from the channel (including files a routine wake delivered, such as a Discord message's attachments), or from a thread's original request."},
				"attachments": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional ids of files or images to show with it: from the channel, or from a thread's original request."},
				"previews":    previewSchema(),
				"notify":      map[string]any{"type": "boolean", "description": "Play a notification sound when this message arrives (default false, silent). Set true ONLY when a genuinely new item needs the person to decide, review/accept work, supply missing credentials/input, or when answering a message the person just sent; keep false (silent) for routine progress, daily summaries, in-place edits without new items, and agenda updates."},
			},
			"required":             []string{},
			"additionalProperties": false,
		},
	},
	{
		"name": "thread",
		"description": "Act on this project's Fennec threads (requests) for the person. action=create files a new thread in the project, and an agent starts working on it (needs title, body; optional agent, and model with it). " +
			"action=status changes a thread's status (needs ref and status: done = mark it done, stopping its session first if it is still running; stop = stop a running thread's session without closing it (it then needs the person); reopen = reopen a done thread; retry = start it again at once, stopping a running session first). " +
			"action=follow_up sends a message to the agent working on a thread, as the person's reply (needs ref and text); a thread awaiting review or done goes back to work. " +
			"action=answer answers the question or permission prompt a thread's agent is waiting on in its session, for the person (needs ref; answers: one entry per question, an option label or free text; for a permission prompt allow, plus text when denying). " +
			"action=ask puts a decision or manual action request only the person can handle about a needs-you thread to them, as its own short channel message with semantic buttons (needs ref and question; kind = \"approve\" for Approve / Disagree [default], or \"action\" for I did it / Not now when asking the person to perform a step themselves; approve = the follow-up the primary button sends the thread, or, when its agent waits on a question in its session, answers / allow as for answer). The primary button sends that answer to the thread for them, so they type nothing; the secondary button sends nothing and tells you. One ask per thread; it replaces your earlier unanswered ask about it. Never put such a question inside a summary or another post.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":   map[string]any{"type": "string", "enum": []string{"create", "status", "follow_up", "answer", "ask"}},
				"kind":     map[string]any{"type": "string", "enum": []string{"approve", "action"}, "description": "ask: button semantics (default \"approve\"). Use \"approve\" (Approve / Disagree) when asking the person to approve a plan, choice, recommendation, or permission. Use \"action\" (I did it / Not now) when asking the person to perform a manual step themselves (sign in, open a link, change a setting, switch Wi-Fi, configure a dashboard) and confirm once done."},
				"entry":    actionEntrySchema(),
				"question": map[string]any{"type": "string", "description": "ask: the message the person sees, in their language: one or two sentences with the exact decision/recommendation or manual step, at most 300 characters, no headings or lists (the details stay in the thread). Don't name the buttons."},
				"approve":  map[string]any{"type": "string", "description": "ask: the follow-up the primary button (Approve or I did it) sends to the thread's agent as the person's reply, complete enough to act on (e.g. \"Approved: go ahead with the four-routine plan you proposed.\" or \"Done: renamed the device and disabled key expiry.\"). For a question waiting in the agent's session give answers / allow instead (approve then only adds words)."},
				"answers":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "answer, ask: per question of the agent's question, in order: the chosen option's label (several labels joined with \" + \" for a multi-select), or the person's own words."},
				"allow":    map[string]any{"type": "boolean", "description": "answer, ask, permission prompt: true allows it, false denies it."},
				"title":    map[string]any{"type": "string", "description": "create: a short title, in the language the person wrote in."},
				"request_messages": map[string]any{"type": "array", "items": map[string]any{"type": "integer"},
					"description": "create: ids (the #N after the person's name) of the person's channel messages this thread comes from; the thread keeps their exact words and images to show the person. Default: the person's messages you were started for. Name them when only some of those messages are about this thread, or when the request was made earlier."},
				"body":        map[string]any{"type": "string", "description": "create: the request for the working agent, complete enough to act on without the main channel."},
				"agent":       map[string]any{"type": "string", "description": "create: explicit agent to take it (claude, codex, ...), overriding project defaults and load balancing. Set when the person named one or when recovering from an unavailable agent; empty lets the project's setting pick."},
				"model":       map[string]any{"type": "string", "description": "create: the model the agent runs, only with agent (claude, codex and kimi take one; e.g. codex gpt-6.2-sol, kimi kimi-code/k3). Set when the person named one, or to give a simple task a cheaper model and a hard one a stronger model. Empty uses the agent's default. A model the agent doesn't have is refused with the list it has; never retry with a different model than the one meant without saying so."},
				"ref":         map[string]any{"type": "string", "description": "status, follow_up, answer, ask: the thread, e.g. FEN-12."},
				"status":      map[string]any{"type": "string", "enum": []string{"done", "stop", "reopen", "retry"}},
				"text":        map[string]any{"type": "string", "description": "follow_up: the message for the thread's agent. answer: what to do instead of a denied permission."},
				"images":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "create, follow_up: ids of images or files the person posted in the channel, to give the thread's agent."},
				"attachments": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "create, follow_up: ids of files or images the person posted in the channel or a routine wake delivered (such as a Discord message's attachments), to give the thread's agent."},
				"previews":    previewSchema(),
			},
			"required":             []string{"action"},
			"additionalProperties": false,
		},
	},
	{
		"name": "activity",
		"description": "Maintain the project's Wakeups Activity timeline so the person can see what you recently handled. " +
			"action=add records one concise plain-language entry in the person's language (needs summary; optional threads like [\"FEN-926\"] and messages like [4205]). " +
			"action=edit updates a recent entry by id. action=remove deletes an entry by id. action=list lists recent entries with their ids.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":    map[string]any{"type": "string", "enum": []string{"add", "edit", "remove", "list"}},
				"id":        map[string]any{"type": "string", "description": "edit, remove: the activity entry id (e.g. a-1)."},
				"summary":   map[string]any{"type": "string", "description": "add, edit: short plain-language line in the person's language saying what was done or handled."},
				"detail":    map[string]any{"type": "string", "description": "Optional short description shown in an embedded card for highlighted events."},
				"kind":      map[string]any{"type": "string", "enum": []string{"highlight", "accepted", "filed", "answered", "fix", "decision", "update"}, "description": "Optional category used for timeline icon and routine aggregation."},
				"highlight": map[string]any{"type": "boolean", "description": "Set true for important single events worth an embedded card (decisions raised, key fixes, findings, requests answered)."},
				"threads":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional clickable thread refs (e.g. [\"FEN-926\"])."},
				"messages":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Optional channel message numbers (#N)."},
			},
			"required":             []string{"action"},
			"additionalProperties": false,
		},
	},
}

// Call runs one tool and returns its text result.
func (t Tools) Call(name string, raw json.RawMessage) (string, error) {
	switch name {
	case "secret_use":
		var input struct {
			Message          int
			Field, Reference string
		}
		if json.Unmarshal(raw, &input) != nil {
			return "", errors.New("invalid arguments")
		}
		status, err := t.Store.UseFormSecret(t.Project, input.Message, input.Field, input.Reference, 0, "")
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("One-time operation completed with HTTP status %d. The reference is consumed.", status), nil
	case "form":
		var input struct {
			Question string
			Form     board.MessageForm
			Previews []board.PreviewReference
		}
		if json.Unmarshal(raw, &input) != nil {
			return "", errors.New("invalid arguments")
		}
		input.Form.Previews = append(input.Form.Previews, input.Previews...)
		message, err := t.Store.PostForm(t.Project, input.Question, input.Form)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Posted form message #%d. Its structured response will wake you. Never request secrets in ordinary text fields.", message.ID), nil
	case "finish":
		var parameters map[string]any
		if json.Unmarshal(raw, &parameters) != nil || parameters == nil || len(parameters) != 0 {
			return "", errors.New("finish takes an empty object")
		}
		return "Finished.", nil
	case "post":
		if t.postRefused != nil {
			*t.postRefused = false
		}
		var in struct {
			Text, After string
			Review      []string
			Items       []struct{ Ref, Text, Action string }
			Replace     json.RawMessage
			Images      []string
			Attachments []string
			Previews    []board.PreviewReference
			Notify      bool
		}
		if json.Unmarshal(raw, &in) != nil {
			return "", errors.New("invalid arguments")
		}
		replaceID, replaceReviewList, err := parseReplaceTarget(in.Replace)
		if err != nil {
			return "", err
		}
		hasItems := false
		for _, it := range in.Items {
			hasItems = hasItems || strings.TrimSpace(it.Text) != ""
		}
		if strings.TrimSpace(in.Text) == "" && !hasItems {
			return "", errors.New("post needs text")
		}
		// An explicit [] means none; a missing review is nil. A list of
		// items names its threads itself: nothing else by default.
		var probe struct{ Review *[]string }
		json.Unmarshal(raw, &probe)
		refs := in.Review
		if (probe.Review != nil || len(in.Items) > 0) && refs == nil {
			refs = []string{}
		}
		var images []board.Attachment
		seen := map[string]bool{}
		for _, id := range append(append([]string(nil), in.Attachments...), in.Images...) {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			a, err := t.image(id)
			if err != nil {
				return "", err
			}
			seen[id] = true
			images = append(images, a)
		}
		if len(images) > board.MaxAttachments {
			return "", fmt.Errorf("at most %d attachments", board.MaxAttachments)
		}
		numbers, events, refused := t.claim(refs)
		reply := board.MainReply{Text: in.Text, After: in.After, Reviews: numbers, ReplyTo: events, Notify: in.Notify, Replace: replaceID, ReplaceReviewList: replaceReviewList, Previews: in.Previews}
		if t.Model != nil {
			reply.Model = *t.Model
		}
		if t.Seen != nil {
			reply.Seen = *t.Seen
		}
		if t.Watchers != nil && len(*t.Watchers) > 0 {
			reply.Watchers = slices.Clone(*t.Watchers)
		}
		allReopen := len(in.Items) > 0
		for _, it := range in.Items {
			reopen := strings.EqualFold(strings.TrimSpace(it.Action), "reopen")
			if !reopen {
				allReopen = false
			}
			n, event, ok := t.claimItem(it.Ref)
			if !ok {
				refused = append(refused, it.Ref)
			} else if event > 0 && !slices.Contains(reply.ReplyTo, event) {
				reply.ReplyTo = append(reply.ReplyTo, event)
			}
			reply.Items = append(reply.Items, board.MainReplyItem{Number: n, Text: it.Text, Reopen: reopen})
		}
		reply.Traces = t.traces.snapshot()
		persistStarted := time.Now()
		m, err := t.Store.PostMainReply(t.Project, reply)
		t.traces.record("owner_reply_persisted", persistStarted, err)
		if err != nil {
			return "", err
		}
		if len(images) > 0 {
			if err := t.Store.AttachMain(t.Project, m.ID, images); err != nil {
				return "", err
			}
		}
		var doneRefs []string
		if !allReopen {
			doneRefs = t.doneRefs(m.Reviews)
		}
		if t.postRefused != nil {
			*t.postRefused = len(refused) > 0
		}
		return postAnswer(m, doneRefs, refused), nil
	case "ingestion":
		return t.ingestion(raw)
	case "watcher":
		return t.watcher(raw)
	case "demand":
		return t.demand(raw)
	case "agenda":
		return t.agenda(raw)
	case "knowledge":
		return t.knowledge(raw)
	case "activity":
		return t.activity(raw)
	case "discord_reply":
		return t.discordReply(raw)
	case "notion_reply":
		return t.notionReply(raw)
	case "outbound":
		return t.outbound(raw)
	case "thread":
		var in struct {
			Action, Title, Body, Agent, Model, Ref, Status, Text string
			Kind, Question, Approve                              string
			Entry                                                *board.ActionEntry
			// Project is not in the schema; an agent that still names
			// another project is told it can't file there.
			Project                      string
			Images, Attachments, Answers []string
			Previews                     []board.PreviewReference
			Allow                        *bool
			RequestMessages              []int `json:"request_messages"`
		}
		if json.Unmarshal(raw, &in) != nil {
			return "", errors.New("invalid arguments")
		}
		if in.Action == "answer" {
			return t.answer(in.Ref, in.Answers, in.Allow, in.Text)
		}
		if in.Action == "ask" {
			return t.ask(in.Ref, in.Kind, in.Question, in.Approve, in.Answers, in.Allow, in.Entry, in.Previews...)
		}
		if name := strings.TrimSpace(in.Project); name != "" {
			if p, err := t.Store.Project(t.Project); err != nil || (name != p.ID && !strings.EqualFold(name, p.Key) && !strings.EqualFold(name, p.Name)) {
				return "", fmt.Errorf("you can only act on this project's threads; %q has its own owner agent", name)
			}
		}
		var images []board.Attachment
		seen := map[string]bool{}
		for _, id := range append(append([]string(nil), in.Attachments...), in.Images...) {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			a, err := t.Store.MainAttachment(t.Project, id)
			if err != nil {
				return "", fmt.Errorf("no attachment %q in the channel", id)
			}
			seen[id] = true
			images = append(images, a)
		}
		if len(images) > board.MaxAttachments {
			return "", fmt.Errorf("at most %d attachments", board.MaxAttachments)
		}
		var origin *board.Origin
		if in.Action == "create" {
			ids := in.RequestMessages
			if len(ids) == 0 && t.Given != nil {
				ids = *t.Given
			}
			if len(ids) > 0 {
				o, err := t.Store.MainOrigin(t.Project, ids)
				if err != nil {
					if len(in.RequestMessages) > 0 {
						return "", fmt.Errorf("request_messages: %w", err)
					}
				} else {
					origin = o
				}
			}
		}
		if in.Action == "create" {
			return t.create(in.Title, in.Body, strings.TrimSpace(in.Agent), strings.TrimSpace(in.Model), images, origin)
		}
		if strings.TrimSpace(in.Model) != "" {
			return "", errors.New("model applies only to action=create")
		}
		return t.thread(in.Action, in.Title, in.Body, in.Agent, in.Ref, in.Status, in.Text, images, origin)
	}
	return "", fmt.Errorf("unknown tool %q", name)
}

// create files a thread (action=create); model, with its agent, is what
// that agent runs (FEN-743).
func (t Tools) create(title, body, agent, model string, images []board.Attachment, origin *board.Origin) (string, error) {
	p, err := t.Store.Project(t.Project)
	if err != nil {
		return "", fmt.Errorf("no project %q", t.Project)
	}
	title, body = strings.TrimSpace(title), strings.TrimSpace(body)
	if title == "" || body == "" {
		return "", errors.New("create needs a title and a body")
	}
	if agent != "" && !board.Agents[agent] {
		return "", fmt.Errorf("unknown agent %q", agent)
	}
	if model != "" && agent == "" {
		return "", errors.New("model needs agent: name the agent that should run it")
	}
	var usage *Usage
	if t.Usage != nil {
		usage = t.Usage()
	}
	r, err := t.Store.CreateRequestDispatched(p.ID, t.Author, title, body, images, origin, board.Choice{Agent: agent, Model: model}, func(current board.Project, loads map[string]board.AgentLoad) string {
		return pickAgent(current, agent, usage, time.Now(), loads)
	})
	var refused *board.ChoiceError
	if errors.As(err, &refused) {
		return "", fmt.Errorf("could not file the thread: %s", refused.Reason)
	}
	if err != nil {
		return "", fmt.Errorf("could not file the thread: %w", err)
	}
	ref := fmt.Sprintf("%s-%d", p.Key, r.Number)
	if t.inAgendaWake() {
		t.recordAgendaAction(ref, r.Number, "create", "filed", oneLine(r.Title, 160), ref+" started: "+oneLine(r.Title, 120))
	}
	// #570: a thread filed while acting on triggers alone is the
	// trigger's, not the person's: closed without their acceptance.
	if t.Watchers != nil && len(*t.Watchers) > 0 {
		if err := t.Store.SetRequestTrigger(p.ID, r.Number, (*t.Watchers)[0]); err == nil {
			return fmt.Sprintf("Filed %s-%d %q in %s%s; it is %s. Opened by the trigger %s: when it is finished, mark it done yourself.", p.Key, r.Number, r.Title, p.Name, takenBy(r), r.Status, (*t.Watchers)[0]), nil
		}
	}
	return fmt.Sprintf("Filed %s-%d %q in %s%s; it is %s.", p.Key, r.Number, r.Title, p.Name, takenBy(r), r.Status), nil
}

func (t Tools) thread(action, title, body, agent, ref, status, text string, images []board.Attachment, origin *board.Origin) (string, error) {
	switch action {
	case "create":
		return t.create(title, body, agent, "", images, origin)
	case "status":
		p, n, err := t.find(ref)
		if err != nil {
			return "", err
		}
		r, err := t.Store.Request(p.ID, n)
		if err != nil {
			return "", err
		}
		// FEN-615: a running thread is stopped first (its session ends even
		// mid-turn), never refused for running and never shown as failed.
		running := r.Running()
		prevStatus := r.Status
		switch status {
		case "done":
			r, err = t.Store.Stop(p.ID, n, t.Author, board.StopDone)
		case "stop":
			r, err = t.Store.Stop(p.ID, n, t.Author, board.StopOnly)
		case "reopen":
			if r.Status != board.Resolved {
				return fmt.Sprintf("%s-%d is already open (%s).", p.Key, n, statusName(r.Status)), nil
			}
			r, err = t.Store.Change(p.ID, n, board.NeedsYou)
		case "retry":
			if running {
				r, err = t.Store.Stop(p.ID, n, t.Author, board.StopRetry)
			} else {
				r, err = t.Store.Retry(p.ID, n)
			}
		default:
			return "", errors.New("status is done, stop, reopen or retry")
		}
		if errors.Is(err, board.ErrConflict) {
			if status == "stop" {
				return "", fmt.Errorf("%s-%d is %s, not running; nothing to stop", p.Key, n, statusName(r.Status))
			}
			return "", fmt.Errorf("%s-%d is %s; %s does not apply to it", p.Key, n, statusName(r.Status), status)
		}
		if err != nil {
			return "", err
		}
		verb := map[string]string{"done": "marked done", "stop": "stopped", "reopen": "reopened", "retry": "retried"}[status]
		if running && status == "done" {
			verb = "stopped and marked done"
		}
		ref := fmt.Sprintf("%s-%d", p.Key, n)
		t.noteAction(n, ref, verb, status, "")
		if r.Trigger != "" && status == "done" {
			// #572: a trigger's thread closes in its activity, not the channel.
			t.Store.AddIngestionEvent(p.ID, board.IngestionEvent{Ingestion: r.Trigger, Kind: board.IngestionAction, Ref: ref, Number: n,
				Text: ref + " done: " + oneLine(r.Title, 120), Code: "closed", Verb: "done", Detail: oneLine(r.Title, 160)})
		} else if status == "done" && prevStatus == board.Review && (t.Given == nil || len(*t.Given) == 0) {
			// FEN-688: record self-accepted threads for the daily summary (with one-click Reopen).
			t.Store.AddIngestionEvent(p.ID, board.IngestionEvent{Ingestion: board.AgendaName, Kind: board.IngestionAction, Ref: ref, Number: n,
				Text: ref + " self-accepted: " + oneLine(r.Title, 120), Code: "self_accepted", Verb: "done", Detail: oneLine(r.Title, 160)})
		}
		if _, isFinding := t.Findings[n]; !isFinding && t.inAgendaWake() {
			switch status {
			case "done":
				if r.Trigger != board.AgendaName && r.Trigger != board.DemandReviewName {
					t.recordAgendaAction(ref, n, "done", "closed", oneLine(r.Title, 160), ref+" done: "+oneLine(r.Title, 120))
				}
			case "stop", "retry", "reopen":
				t.recordAgendaAction(ref, n, status, "", oneLine(r.Title, 160), ref+" "+verb+": "+oneLine(r.Title, 120))
			}
		}
		switch {
		case running && status == "retry":
			return fmt.Sprintf("Stopping %s-%d's run; a new run starts as soon as its session has ended.", p.Key, n), nil
		case running:
			return fmt.Sprintf("%s-%d is now %s; its session is being stopped.", p.Key, n, statusName(r.Status)), nil
		}
		return fmt.Sprintf("%s-%d is now %s.", p.Key, n, statusName(r.Status)), nil
	case "follow_up":
		p, n, err := t.find(ref)
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(text) == "" {
			return "", errors.New("follow_up needs text")
		}
		r, err := t.Store.FollowUp(p.ID, n, t.Author, strings.TrimSpace(text), images)
		if err != nil {
			return "", err
		}
		ref := fmt.Sprintf("%s-%d", p.Key, n)
		t.noteAction(n, ref, "follow-up sent: "+oneLine(text, 120), "follow_up", oneLine(text, 300))
		if _, isFinding := t.Findings[n]; !isFinding && t.inAgendaWake() {
			t.recordAgendaAction(ref, n, "follow_up", "", oneLine(text, 300), ref+" follow-up: "+oneLine(text, 120))
		}
		return fmt.Sprintf("Sent to %s-%d (%s).", p.Key, n, r.Status), nil
	}
	return "", errors.New("action is create, status, follow_up, answer or ask")
}

// answer answers the question a thread's agent waits on in its session
// (FEN-312): option labels become picks, anything else is the typed answer.
// The scheduler types it into the session, as a person's answer would be.
func (t Tools) answer(ref string, answers []string, allow *bool, text string) (string, error) {
	p, n, err := t.find(ref)
	if err != nil {
		return "", err
	}
	r, err := t.Store.Request(p.ID, n)
	if err != nil {
		return "", err
	}
	q := r.Question
	if !r.Asking() || !q.Answerable() {
		return "", fmt.Errorf("%s-%d is not waiting on a question in its session (it is %s); use follow_up", p.Key, n, r.Status)
	}
	a, err := t.sessionAnswer(q, answers, allow, text)
	if err != nil {
		return "", err
	}
	if _, err := t.Store.Answer(p.ID, n, a); err != nil {
		if errors.Is(err, board.ErrInvalid) {
			return "", errors.New("that answer doesn't fit the question: give an option label or words for every question")
		}
		if errors.Is(err, board.ErrConflict) {
			return "", fmt.Errorf("%s-%d's question changed or was already answered", p.Key, n)
		}
		return "", err
	}
	t.noteAction(n, fmt.Sprintf("%s-%d", p.Key, n), "answered its prompt", "answer", "")
	return fmt.Sprintf("Answered %s-%d; it goes into the agent's session.", p.Key, n), nil
}

// sessionAnswer is the answer to q given as option labels or words.
func (t Tools) sessionAnswer(q *board.Question, answers []string, allow *bool, text string) (board.Answer, error) {
	a := board.Answer{Question: q.ID, Author: t.Author}
	if q.Kind == "permission" {
		if allow == nil {
			return a, errors.New("answer to a permission prompt needs allow")
		}
		a.Allow, a.Text = allow, strings.TrimSpace(text)
		return a, nil
	}
	if len(answers) == 0 {
		return a, errors.New("answer needs answers, one per question")
	}
	var typed []string
	for i, item := range q.Items {
		if i >= len(answers) {
			break
		}
		picks, free := pickOptions(item, answers[i])
		a.Picks = append(a.Picks, picks)
		if free != "" {
			typed = append(typed, free)
		}
	}
	if len(q.Items) == 0 {
		typed = answers
	}
	a.Text = strings.Join(typed, "\n")
	return a, nil
}

// ask posts a decision message about a needs-you thread (FEN-545, FEN-571):
// the person confirms with one click, which sends the prepared answer.
func (t Tools) ask(ref, kind, question, approve string, answers []string, allow *bool, entry *board.ActionEntry, previews ...board.PreviewReference) (string, error) {
	p, n, err := t.find(ref)
	if err != nil {
		return "", err
	}
	r, err := t.Store.Request(p.ID, n)
	if err != nil {
		return "", err
	}
	if r.Status != board.NeedsYou {
		return "", fmt.Errorf("%s-%d is %s, not waiting on the person; ask only about a needs-you thread (post a plain message otherwise)", p.Key, n, r.Status)
	}
	d := board.Decision{Kind: strings.TrimSpace(kind), Reply: strings.TrimSpace(approve), Entry: entry, Previews: previews}
	if q := r.Question; r.Asking() && q.Answerable() && r.Answer == nil {
		if len(answers) > 0 || allow != nil {
			a, err := t.sessionAnswer(q, answers, allow, approve)
			if err != nil {
				return "", err
			}
			d.Answer, d.Reply = &a, ""
		} else if d.Reply == "" {
			return "", fmt.Errorf("%s-%d's agent waits on a question in its session: give answers (option labels or words, one per question) or allow, as for answer", p.Key, n)
		}
	}
	seen := 0
	if t.Seen != nil {
		seen = *t.Seen
	}
	m, err := t.Store.PostDecision(p.ID, n, question, d, seen)
	if err != nil {
		return "", err
	}
	t.noteAction(n, fmt.Sprintf("%s-%d", p.Key, n), "asked the person: "+oneLine(question, 120), "ask", oneLine(question, 300))
	if m.Proposal != nil && m.Proposal.Decision != nil && m.Proposal.Decision.IsAction() {
		return fmt.Sprintf("Posted action request #%d for %s-%d with I did it / Not now. Clicking \"I did it\" sends your follow-up to the thread; you hear back if they click \"Not now\". Don't repeat the request in a post.", m.ID, p.Key, n), nil
	}
	return fmt.Sprintf("Posted decision message #%d for %s-%d with Approve / Disagree. Approve sends your answer to the thread; you hear back only if they disagree. Don't repeat the question in a post.", m.ID, p.Key, n), nil
}

// pickOptions maps an answer to option indexes when it names options (one,
// or several joined with " + " for a multi-select); otherwise it is free text.
func pickOptions(item board.QuestionItem, answer string) ([]int, string) {
	answer = strings.TrimSpace(answer)
	parts := []string{answer}
	if item.MultiSelect {
		parts = strings.Split(answer, " + ")
	}
	var picks []int
	for _, part := range parts {
		found := -1
		for k, o := range item.Options {
			if sameLabel(part, o.Label) {
				found = k
				break
			}
		}
		if found < 0 {
			return nil, answer
		}
		picks = append(picks, found)
	}
	return picks, ""
}

// find resolves a reference to one of the project's threads; another
// project's threads belong to its own owner agent.
func (t Tools) find(ref string) (board.Project, int, error) {
	// FEN-553: this project's own threads first, whatever other projects
	// share its key.
	p, n, err := t.Store.FindIn(t.Project, strings.TrimSpace(ref))
	if err != nil {
		return p, n, fmt.Errorf("no thread %q", ref)
	}
	if p.ID != t.Project {
		return p, n, fmt.Errorf("%s is in project %s, which has its own owner agent; ask there", strings.TrimSpace(ref), p.Name)
	}
	return p, n, nil
}

// sameLabel compares an answer with an option label, ignoring case and a
// trailing note in parentheses ("1 (Recommended)" matches "1").
func sameLabel(answer, label string) bool {
	answer, label = strings.TrimSpace(answer), strings.TrimSpace(label)
	if strings.EqualFold(answer, label) {
		return true
	}
	if i := strings.LastIndex(label, " ("); i > 0 && strings.HasSuffix(label, ")") {
		return strings.EqualFold(answer, strings.TrimSpace(label[:i]))
	}
	return false
}

// image finds an image the agent may show: one posted in the channel, or
// one on a message or the origin of this project's threads.
func (t Tools) image(id string) (board.Attachment, error) {
	if a, err := t.Store.MainAttachment(t.Project, id); err == nil {
		return a, nil
	}
	if list, err := t.Store.Requests(t.Project); err == nil {
		for _, s := range list {
			r, err := t.Store.Request(t.Project, s.Number)
			if err != nil {
				continue
			}
			all := []board.Attachment{}
			if r.Origin != nil {
				all = append(all, r.Origin.Attachments...)
			}
			for _, m := range r.Messages {
				all = append(all, m.Attachments...)
			}
			for _, a := range all {
				if a.ID == id && t.Store.HasAttachment(a) {
					return a, nil
				}
			}
		}
	}
	return board.Attachment{}, fmt.Errorf("no image %q in the channel or this project's threads", id)
}

// takenBy names the agent a filed thread went to, for the tool's answer.
func takenBy(r board.Request) string {
	if r.Agent == "" {
		return ""
	}
	if r.Model != "" {
		return " for " + r.Agent + " on " + r.Model
	}
	return " for " + r.Agent
}
