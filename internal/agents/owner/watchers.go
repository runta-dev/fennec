package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"fennec/internal/board"
)

// Watchers (FEN-441): the owner agent declares its own watchers. It never
// creates, changes what one watches or retires one by itself: the tool posts
// a proposal card in the channel that the person approves or rejects with
// one click. Only a low-risk watcher may be created directly, and only when
// the project's setting (or FENNEC_WATCHERS_AUTO=1) allows it; its card then
// reports it. Rejections come back from action=list and refuse a proposal
// like a rejected one.

var watcherTool = map[string]any{
	"name": "watcher",
	"description": "Your own watchers: cheap checks that run on a schedule without you and wake you when something you care about happens, so you can follow up on your own (the person sees them as watchers). " +
		"action=list shows this project's watchers (with how often each woke you), proposals waiting, and the proposals the person rejected with their reasons: read it before proposing. " +
		"action=create proposes a new watcher: it posts a proposal card in the channel with your why and expect, and the person approves or rejects it with one click; it starts only once approved. " +
		"action=update changes an active watcher: changing what it watches, how often, or when it wakes or retires posts a proposal card too; changing only title, what, icon, why, expect or wake.note applies at once. " +
		"action=retire proposes retiring an active watcher (needs name, why). " +
		"action=update with logic proposes a new version of how a built-in watcher judges what it sees (name=board-patrol; logic, why): a card the person approves; versions are kept, so going back is proposing an old version again (ingestion action=outcomes shows them). " +
		"action=reason saves the person's reason for rejecting a card (needs proposal: the card's message id, and text: their reason in their words), when they tell you why after rejecting it, e.g. in a reply quoting the card; it goes to the project's knowledge so the idea isn't proposed again. " +
		"The card is the message: don't also describe it in a reply.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":   map[string]any{"type": "string", "enum": []string{"list", "create", "update", "retire", "reason"}},
			"proposal": map[string]any{"type": "integer", "description": "reason: the rejected card's message id (#N)."},
			"text":     map[string]any{"type": "string", "description": "reason: the person's reason, in their words."},
			"name":     map[string]any{"type": "string", "description": "create, update, retire: the watcher's id, lowercase with dashes, e.g. fen-12-recheck."},
			"title":    map[string]any{"type": "string", "description": "create: a short name for people, in the person's language, e.g. \"Recheck FEN-12 tomorrow\"."},
			"what":     map[string]any{"type": "string", "description": "create: what it watches, one plain sentence in the person's language. The Watchers list shows it under the title."},
			"icon":     map[string]any{"type": "string", "description": "create (update to redraw): the watcher's icon, an SVG you draw for it, shown beside its title. " + iconRules},
			"watch": map[string]any{"type": "object", "additionalProperties": false,
				"description": "create: what it looks at. kind=thread (ref: a thread of this project) reads its status; kind=timer looks at nothing (each check is due, e.g. a later recheck); kind=command runs a shell command on the cloud computer whose last output line is a count of items (run; optional probe, dir).",
				"properties": map[string]any{
					"kind":  map[string]any{"type": "string", "enum": []string{"thread", "timer", "command"}},
					"ref":   map[string]any{"type": "string"},
					"run":   map[string]any{"type": "string"},
					"probe": map[string]any{"type": "string"},
					"dir":   map[string]any{"type": "string"},
				}},
			"every": map[string]any{"type": "string", "description": "create: how often it checks, e.g. 30m, 6h, 1d (at least 5m). Prefer the slowest that does the job."},
			"first": map[string]any{"type": "string", "description": "create: optional delay before its first check, e.g. 24h (default: every)."},
			"wake": map[string]any{"type": "object", "additionalProperties": false,
				"description": "create: when it wakes you. on=every (each check; timers), change (what it sees differs from the last check), items (a command counted > 0), status (a thread enters one of statuses). note: what you want to do when woken; it is given back to you then.",
				"properties": map[string]any{
					"on":       map[string]any{"type": "string", "enum": []string{"every", "change", "items", "status"}},
					"statuses": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "on=status: review, done, needs-you, failed, working."},
					"note":     map[string]any{"type": "string"},
				}},
			"retire": map[string]any{"type": "object", "additionalProperties": false,
				"description": "create: when it retires itself; the first rule that holds retires it. Always give one unless the person asked for a permanent watcher.",
				"properties": map[string]any{
					"after":       map[string]any{"type": "string", "description": "this long after it starts, e.g. 7d."},
					"until":       map[string]any{"type": "string", "description": "at this time, RFC 3339 or YYYY-MM-DD."},
					"wakes":       map[string]any{"type": "integer", "description": "after it woke you this many times (1 = one-shot)."},
					"thread_done": map[string]any{"type": "boolean", "description": "kind=thread: once its thread is done."},
				}},
			"why":    map[string]any{"type": "string", "description": "create, update, retire: why, for the person, in their language, one or two sentences; the card shows it."},
			"expect": map[string]any{"type": "string", "description": "create, update: roughly how often you expect it to wake you, in the person's language, e.g. \"about once, tomorrow\"."},
			"logic": map[string]any{"type": "object",
				"description": "update, name=board-patrol: its whole stuck logic, e.g. {\"stuck\": {\"after\": \"20m\", \"command_running\": \"longer\", \"command_after\": \"90m\", \"slow\": [{\"words\": [\"profil\", \"CPU\"], \"after\": \"1h\", \"why\": \"profiling runs are silent for long\"}]}}. after: no output this long means stuck; command_running: what a command still running changes (same, longer = stuck only after command_after, skip = never stuck while it runs); slow: kinds of threads, by words in their title, that may be silent longer."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

type watcherInput struct {
	Action, Name, Title, What, Icon, Every, First, Why, Expect, Text string
	Proposal                                                         int
	Logic                                                            json.RawMessage
	Watch                                                            *board.WatchSource
	Wake                                                             *board.WakeRule
	Retire                                                           *struct {
		After, Until string
		Wakes        *int
		ThreadDone   *bool `json:"thread_done"`
	}
}

func (t Tools) watcher(raw json.RawMessage) (string, error) {
	var in watcherInput
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	name := strings.TrimSpace(strings.ToLower(in.Name))
	f, err := t.Store.Watchers(t.Project)
	if err != nil {
		return "", err
	}
	seen := 0
	if t.Seen != nil {
		seen = *t.Seen
	}
	switch in.Action {
	case "list":
		return listWatchers(f), nil
	case "create":
		w := board.Watcher{Name: name}
		if err := in.apply(&w); err != nil {
			return "", err
		}
		drew := setIcon(&w, in.Icon)
		if err := w.Normalize(); err != nil {
			return "", err
		}
		if err := t.checkRef(w); err != nil {
			return "", err
		}
		if r := f.RejectedLike(board.ProposeCreate, w); r != nil {
			return "", fmt.Errorf("the person rejected a watcher like this on %s (%s): %s. Don't propose it again unless they ask for it", r.At.UTC().Format("2006-01-02"), r.Title, reasonOr(r.Reason))
		}
		auto := f.Settings.AutoLowRisk || os.Getenv("FENNEC_WATCHERS_AUTO") == "1"
		m, err := t.Store.ProposeWatcher(t.Project, board.ProposeCreate, w, in.Why, auto, seen)
		if err != nil {
			return "", err
		}
		if m.Proposal.State == board.ProposalAuto {
			return fmt.Sprintf("Created watcher %s directly (low risk); its card (#%d) reports it to the person. It first checks in %s.", w.Name, m.ID, firstIn(w)) + drew, nil
		}
		return fmt.Sprintf("Proposal card #%d posted. Watcher %s starts only if the person approves it; you are not told the decision, see action=list later. Don't repeat the proposal in a reply.", m.ID, w.Name) + drew, nil
	case "update":
		if len(in.Logic) > 0 && string(in.Logic) != "null" {
			// FEN-442: a new version of a built-in watcher's logic.
			if strings.TrimSpace(in.Why) == "" {
				return "", errors.New("a logic change needs why, for the card: the outcomes it rests on")
			}
			m, err := t.Store.ProposeWatcherLogic(t.Project, name, in.Logic, in.Why, seen)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("Proposal card #%d posted; %s keeps its current logic (v%d) until the person approves the change. Don't repeat it in a reply.", m.ID, name, m.Proposal.Logic.From), nil
		}
		cur := f.Find(name)
		if cur == nil || cur.State != board.WatcherActive {
			return "", fmt.Errorf("no active watcher %q (action=list)", name)
		}
		next := *cur
		if err := in.apply(&next); err != nil {
			return "", err
		}
		drew := setIcon(&next, in.Icon)
		if err := next.Normalize(); err != nil {
			return "", err
		}
		if err := t.checkRef(next); err != nil {
			return "", err
		}
		if !behaviourChanged(*cur, next) {
			if _, err := t.Store.UpdateWatcher(t.Project, name, func(w *board.Watcher) { *w = next }); err != nil {
				return "", err
			}
			return fmt.Sprintf("Updated %s (its words or icon only; no approval needed).", name) + drew, nil
		}
		if strings.TrimSpace(in.Why) == "" {
			return "", errors.New("update changes what it does: give why, for the card")
		}
		m, err := t.Store.ProposeWatcher(t.Project, board.ProposeUpdate, next, in.Why, false, seen)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Proposal card #%d posted; %s keeps running as it is until the person approves the change.", m.ID, name) + drew, nil
	case "retire":
		cur := f.Find(name)
		if cur == nil || cur.State != board.WatcherActive {
			return "", fmt.Errorf("no active watcher %q (action=list)", name)
		}
		if r := f.RejectedLike(board.ProposeRetire, *cur); r != nil && cur.Activated != nil && r.At.After(*cur.Activated) {
			return "", fmt.Errorf("the person kept %s when you proposed retiring it on %s: %s", name, r.At.UTC().Format("2006-01-02"), reasonOr(r.Reason))
		}
		m, err := t.Store.ProposeWatcher(t.Project, board.ProposeRetire, board.Watcher{Name: name}, in.Why, false, seen)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Proposal card #%d posted; %s keeps running until the person approves.", m.ID, name), nil
	case "reason":
		text := strings.TrimSpace(in.Text)
		if in.Proposal < 1 || text == "" {
			return "", errors.New("reason needs proposal (the card's id) and text")
		}
		c, err := t.Store.Main(t.Project)
		if err != nil {
			return "", err
		}
		for _, m := range c.Messages {
			if m.ID == in.Proposal && m.Proposal != nil && m.Proposal.State != board.ProposalRejected {
				return "", fmt.Errorf("card #%d is %s, not rejected", m.ID, m.Proposal.State)
			}
		}
		if _, err := t.Store.DecideWatcher(t.Project, in.Proposal, board.DecideReject, t.Author, text); err != nil {
			return "", err
		}
		return fmt.Sprintf("Saved the reason on card #%d and in the project's knowledge.", in.Proposal), nil
	}
	return "", errors.New("action is list, create, update, retire or reason")
}

// apply sets the fields given on w.
func (in watcherInput) apply(w *board.Watcher) error {
	set := func(dst *string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
	set(&w.Title, in.Title)
	set(&w.What, in.What)
	set(&w.Why, in.Why)
	set(&w.Expect, in.Expect)
	if in.Watch != nil {
		w.Watch = *in.Watch
	}
	if in.Wake != nil {
		w.Wake = *in.Wake
	}
	for _, p := range []struct {
		dst *board.Span
		v   string
		key string
	}{{&w.Every, in.Every, "every"}, {&w.First, in.First, "first"}} {
		if strings.TrimSpace(p.v) == "" {
			continue
		}
		d, err := board.ParseSpan(p.v)
		if err != nil {
			return fmt.Errorf("%s: %v", p.key, err)
		}
		*p.dst = d
	}
	if r := in.Retire; r != nil {
		if strings.TrimSpace(r.After) != "" {
			d, err := board.ParseSpan(r.After)
			if err != nil {
				return fmt.Errorf("retire.after: %v", err)
			}
			w.Retire.After = d
		}
		if u := strings.TrimSpace(r.Until); u != "" {
			at, err := time.Parse(time.RFC3339, u)
			if err != nil {
				day, derr := time.Parse("2006-01-02", u)
				if derr != nil {
					return errors.New("retire.until: RFC 3339 or YYYY-MM-DD")
				}
				at = day
			}
			w.Retire.Until = &at
		}
		if r.Wakes != nil {
			w.Retire.Wakes = *r.Wakes
		}
		if r.ThreadDone != nil {
			w.Retire.ThreadDone = *r.ThreadDone
		}
	}
	return nil
}

// checkRef refuses a thread watcher on a thread of another project.
func (t Tools) checkRef(w board.Watcher) error {
	if w.Watch.Kind != board.WatchThread {
		return nil
	}
	_, _, err := t.find(w.Watch.Ref)
	return err
}

// behaviourChanged: next watches, checks, wakes or retires differently.
// iconRules is how the owner agent is told to draw a watcher's icon
// (FEN-445): the desktop's own icon style.
const iconRules = `One <svg viewBox="0 0 24 24"> of 1 to 6 simple shapes (path, circle, ellipse, rect, line, polyline, polygon) that says what it watches at a glance, e.g. a clock for a recheck later, a branch for CI, a document for a page. Line icon only, like Lucide: strokes with no fill (fill="none"), stroke="currentColor" or no stroke attribute, no colours, gradients, text, emoji, images, styles, scripts or links. Keep about 2 units of margin inside the 24 grid; the stroke width, caps and joins are set for you (2.25, round). Under 4 KB.`

// setIcon puts the icon the agent drew on w, rebuilt by the sanitizer, and
// says what happened to it for the tool's answer: nothing when it passed
// or none was given, else why it was refused (the default glyph shows).
func setIcon(w *board.Watcher, raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	icon, err := board.SanitizeWatcherIcon(raw)
	if err != nil {
		return fmt.Sprintf(" The icon was refused (%v), so the default one shows; redraw it with action=update name=%s icon=….", err, w.Name)
	}
	w.Icon = icon
	return ""
}

func behaviourChanged(cur, next board.Watcher) bool {
	a, _ := json.Marshal([]any{cur.Watch, cur.Every, cur.First, cur.Wake.On, cur.Wake.Statuses, cur.Retire})
	b, _ := json.Marshal([]any{next.Watch, next.Every, next.First, next.Wake.On, next.Wake.Statuses, next.Retire})
	return string(a) != string(b)
}

func reasonOr(r string) string {
	if r == "" {
		return "no reason given"
	}
	return r
}

func firstIn(w board.Watcher) board.Span {
	if w.First > 0 {
		return w.First
	}
	return w.Every
}

// listWatchers is action=list's answer.
func listWatchers(f board.WatcherFile) string {
	var b strings.Builder
	var live, past []board.Watcher
	for _, w := range f.Watchers {
		if w.State == board.WatcherActive || w.State == board.WatcherProposed {
			live = append(live, w)
		} else {
			past = append(past, w)
		}
	}
	if len(live) == 0 {
		b.WriteString("No watchers of yours are active or proposed. (The board patrol is built in; see the ingestion tool.)\n")
	}
	for _, w := range live {
		fmt.Fprintf(&b, "## %s (%s): %s\n", w.Title, w.Name, w.State)
		if w.State == board.WatcherProposed {
			fmt.Fprintf(&b, "Waiting for the person (card #%d).\n", w.Proposal)
		}
		fmt.Fprintf(&b, "Watches %s every %s; wakes on %s; retires %s.\n", w.WatchLine(), w.Every, w.Wake.On, w.RetireLine())
		if w.Wake.Note != "" {
			fmt.Fprintf(&b, "When woken: %s\n", w.Wake.Note)
		}
		if w.Activated != nil {
			fmt.Fprintf(&b, "Active since %s; %d checks, %d wakes", w.Activated.UTC().Format("2006-01-02 15:04 UTC"), w.Stats.Checks, w.Stats.Wakes)
			if w.Stats.LastWake != nil {
				fmt.Fprintf(&b, ", last %s", w.Stats.LastWake.UTC().Format("2006-01-02 15:04 UTC"))
			}
			if w.Stats.Failures > 0 {
				fmt.Fprintf(&b, ", %d failed checks", w.Stats.Failures)
			}
			b.WriteString(".\n")
		}
		if w.Auto {
			b.WriteString("Created directly (low risk).\n")
		}
		b.WriteString("\n")
	}
	if len(past) > 0 {
		b.WriteString("# Retired\n")
		for _, w := range past[max(0, len(past)-10):] {
			why := w.RetiredWhy
			if w.State == board.WatcherRejected {
				why = "rejected"
			}
			fmt.Fprintf(&b, "- %s (%s): %s\n", w.Title, w.Name, why)
		}
		b.WriteString("\n")
	}
	if len(f.Rejected) > 0 {
		b.WriteString("# Proposals the person rejected (don't propose these or anything like them again unless asked)\n")
		for i := len(f.Rejected) - 1; i >= 0 && i >= len(f.Rejected)-20; i-- {
			r := f.Rejected[i]
			fmt.Fprintf(&b, "- %s %s %s (%s, %s): %s\n", r.At.UTC().Format("2006-01-02"), r.Action, r.Title, r.Name, r.Watch, reasonOr(r.Reason))
		}
	}
	if f.Settings.AutoLowRisk || os.Getenv("FENNEC_WATCHERS_AUTO") == "1" {
		b.WriteString("\nLow-risk watchers (no command, at most hourly, at most 3 wakes, retired within 7 days) are created directly here and reported on their card.\n")
	}
	return b.String()
}

func init() {
	toolList = append(toolList, watcherTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": watcherTool["name"], "description": watcherTool["description"], "parameters": watcherTool["inputSchema"],
	}})
}
