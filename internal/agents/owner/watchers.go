package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fennec/internal/board"
)

// Watchers (FEN-441): the owner agent declares its own watchers. Creating
// one needs no approval (#494): it starts at once and a restrained notice in
// the channel tells the person, who can stop it from the Triggers tab (the
// notice has no Stop button since FEN-456). Changing what one does,
// its logic, or retiring it still posts a proposal card the person approves
// or rejects with one click. Rejections and stops come back from
// action=list and refuse a watcher like one the person turned down; the
// person's feedback weighs watchers in the ledger (FEN-442).

var watcherTool = map[string]any{
	"name": "watcher",
	"description": "Manage cloud-script Monitors; see Your watchers for policy. Scripts may exit and repeat or run continuously, in any installed language. " +
		board.TriggerProtocol + " " +
		"list: monitors, fires, pending proposals and stopped/rejected reasons; read before creating. show: script/state/log tail. create: starts without approval and posts a notice; actual action depends on first/events/script conditions, not necessarily immediately. update: run/files/every changes require approval; metadata (title/what/icon/why/expect/note) applies immediately. retire: propose retirement (name, why). update logic for board-patrol proposes a version; ingestion outcomes shows earlier versions, which can be proposed again. reason: save rejection/stop feedback to knowledge (proposal message id, text). login_blocked: during a service setup wake, record without posting that no login entry can be offered yet (name, text, blocked_on); the reminder stays due and you are woken when it can be sent. Notices/cards are the message; do not repeat in post.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":          map[string]any{"type": "string", "enum": []string{"list", "show", "create", "update", "retire", "reason", "login_blocked"}},
			"proposal":        map[string]any{"type": "integer", "description": "reason: the rejected card's message id (#N)."},
			"text":            map[string]any{"type": "string", "description": "reason: the person's reason, in their words. login_blocked: what keeps the login entry unavailable."},
			"name":            map[string]any{"type": "string", "description": "show, create, update, retire: the trigger's id, lowercase with dashes, e.g. ci-main or fen-12-recheck."},
			"service":         map[string]any{"type": "string", "description": "External service ID. All monitors for the same service share this ID and appear as one integration. Omit for ordinary monitoring."},
			"service_title":   map[string]any{"type": "string", "description": "Short service display name, e.g. Discord or Google Account."},
			"title":           map[string]any{"type": "string", "description": "create: a short name for people, in the person's language, e.g. \"Recheck FEN-12 tomorrow\"."},
			"what":            map[string]any{"type": "string", "description": "create: when it fires, one plain phrase in the person's language, e.g. \"When CI fails on main\". The Monitors list shows it under the title."},
			"icon":            map[string]any{"type": "string", "description": "create (update to redraw): the trigger's icon, an SVG you draw for it, shown beside its title. " + iconRules},
			"connection":      map[string]any{"type": "string", "enum": []string{"connected", "reauth", "disconnected", "error"}, "description": "create, update: optional external-service connection state (connected, reauth, disconnected, error); applies immediately without approval."},
			"connection_note": map[string]any{"type": "string", "description": "create, update: optional short note describing the current connection state (e.g. session active, awaiting login); applies immediately without approval."},
			"connection_parts": map[string]any{"type": "array", "maxItems": board.MaxConnectionParts,
				"description": "create, update: for a service whose parts connect separately, each part's state, e.g. [{\"name\": \"Bot\", \"state\": \"connected\"}, {\"name\": \"Personal DMs\", \"state\": \"reauth\"}]. Names are short nouns in the person's language; Monitors shows each part's state (\"Bot online, Personal DMs awaiting login\") and connection follows from them. [] removes the split (connection stays until changed).",
				"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"name", "state"},
					"properties": map[string]any{
						"name":  map[string]any{"type": "string"},
						"state": map[string]any{"type": "string", "enum": []string{"connected", "reauth", "disconnected", "error"}},
					}}},
			"blocked_on": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "login_blocked: the thread numbers (e.g. 559) that will provide the missing login entry."},
			"run":        map[string]any{"type": "string", "description": "create, update: the command that starts it, run with sh -c in its folder (where files are), e.g. a bash one-liner, `python3 check.py`, `node watch.js`, or `test -x ./w || go build -o w main.go; exec ./w`. May be left out when files has one file with a #! line."},
			"files": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"},
				"description": "create, update: the script's source files, by name (e.g. {\"check.py\": \"#!/usr/bin/env python3\\n…\"}); at most 8 files, 32 KB in all. On update, the files given replace all of them."},
			"every": map[string]any{"type": "string", "description": "create, update: optional, for a check that exits: start it again this long after it exits (e.g. 10m, 6h, at least 1m; default 10m; the script's own NEXT wins). Its runs are also cut off after half of it (1–5 min). Leave it out for a process that keeps running."},
			"note":  map[string]any{"type": "string", "description": "create, update: what you want to do when it fires; it is given back to you with every fire."},
			"why":   map[string]any{"type": "string", "description": "create, update, retire: why, for the person, in their language, one or two sentences; the notice or card shows it."},
			"from":  map[string]any{"type": "string", "description": "create: the thread this trigger was learned from, when it makes a one-off request standing (the one-off request itself, e.g. the \"fix CI\" thread just filed; while it is open a fix trigger files nothing and takes over once it is done); the notice names it."},
			"focus": map[string]any{"type": "string", "description": "create, update: the approved AGENDA.md KR this monitor measures, including its stable O·KR identifier and KR line, e.g. O1·KR1 Latency: 600 ms → 200 ms. Read the current value and fire when it changes. Update only the current reading, preserving target, baseline and units."},
			"fix": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"title"},
				"description": "create: make it a standing fix. When it fires, a thread to fix what it reported is filed at once (you are not woken), unless one of its threads already works on the same failure; a failure that comes back after its thread was done is filed again. Each fire's failures (or its summary) are the failures; its link and detail go into the thread, so put what the fixing agent needs there (the failing run's link, the failed jobs and log lines).",
				"properties": map[string]any{
					"title": map[string]any{"type": "string", "description": "the filed threads' title, in the person's language, e.g. \"Fix CI on main\"."},
					"brief": map[string]any{"type": "string", "description": "what the fixing agent should do beyond the listed failures (how to verify, where to push)."},
					"known": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "failures already known (e.g. agents reported them failing on main), one line each with where (FEN-450); its first thread includes them."},
				}},
			"expect": map[string]any{"type": "string", "description": "create, update: roughly how often you expect it to fire, in the person's language, e.g. \"about once, tomorrow\"."},
			"logic": map[string]any{"type": "object",
				"description": "update, name=board-patrol: its whole stuck logic, e.g. {\"stuck\": {\"after\": \"20m\", \"command_running\": \"longer\", \"command_after\": \"90m\", \"slow\": [{\"words\": [\"profil\", \"CPU\"], \"after\": \"1h\", \"why\": \"profiling runs are silent for long\"}]}}. after: no output this long means stuck; command_running: what a command still running changes (same, longer = stuck only after command_after, skip = never stuck while it runs); slow: kinds of threads, by words in their title, that may be silent longer."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

type watcherInput struct {
	Service                                                                                  string                  `json:"service"`
	ServiceTitle                                                                             string                  `json:"service_title"`
	ConnectionParts                                                                          *[]board.ConnectionPart `json:"connection_parts"`
	BlockedOn                                                                                []int                   `json:"blocked_on"`
	Action, Name, Title, What, Icon, Connection, Every, Why, Expect, Text, From, Note, Focus string
	ConnectionNote                                                                           string `json:"connection_note"`
	Run                                                                                      *string
	Files                                                                                    map[string]string
	Fix                                                                                      *board.FixRule
	Proposal                                                                                 int
	Logic                                                                                    json.RawMessage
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
		return listWatchers(f, t.zone()), nil
	case "show":
		cur := f.Find(name)
		if cur == nil {
			return "", fmt.Errorf("no trigger %q (action=list)", name)
		}
		return t.showWatcher(*cur), nil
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
			verb := "rejected"
			if r.Stopped {
				verb = "stopped"
			}
			return "", fmt.Errorf("the person %s a watcher like this on %s (%s): %s. Don't start it again unless they ask for it", verb, day(r.At, t.zone(), "2006-01-02"), r.Title, reasonOr(r.Reason))
		}
		if strings.TrimSpace(in.Why) == "" {
			return "", errors.New("create needs why: the notice tells the person why you started it")
		}
		m, err := t.Store.ProposeWatcher(t.Project, board.ProposeCreate, w, in.Why, seen)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Monitor %s added (watcher action=show name=%s shows its log). Notice #%d tells the person; they manage it from Monitors. Its first run follows its configured timing and conditions. Don't repeat it in a post.", w.Name, w.Name, m.ID) + drew, nil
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
			return fmt.Sprintf("Proposal card #%d posted; %s keeps its current logic (v%d) until the person approves the change. Don't repeat it in a post.", m.ID, name, m.Proposal.Logic.From), nil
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
			return fmt.Sprintf("Updated %s (its words, note or icon only; no approval needed).", name) + drew, nil
		}
		if strings.TrimSpace(in.Why) == "" {
			return "", errors.New("update changes what it does: give why, for the card")
		}
		m, err := t.Store.ProposeWatcher(t.Project, board.ProposeUpdate, next, in.Why, seen)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Proposal card #%d posted; %s keeps running as it is until the person approves the change, which then takes effect at once.", m.ID, name) + drew, nil
	case "retire":
		cur := f.Find(name)
		if cur == nil || cur.State != board.WatcherActive {
			return "", fmt.Errorf("no active watcher %q (action=list)", name)
		}
		if r := f.RejectedLike(board.ProposeRetire, *cur); r != nil && cur.Activated != nil && r.At.After(*cur.Activated) {
			return "", fmt.Errorf("the person kept %s when you proposed retiring it on %s: %s", name, day(r.At, t.zone(), "2006-01-02"), reasonOr(r.Reason))
		}
		m, err := t.Store.ProposeWatcher(t.Project, board.ProposeRetire, board.Watcher{Name: name}, in.Why, seen)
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
			if m.ID == in.Proposal && m.Proposal != nil && m.Proposal.State != board.ProposalRejected && m.Proposal.State != board.ProposalStopped {
				return "", fmt.Errorf("#%d is %s, not rejected or stopped", m.ID, m.Proposal.State)
			}
		}
		if _, err := t.Store.DecideWatcher(t.Project, in.Proposal, board.DecideReject, t.Author, text); err != nil {
			return "", err
		}
		return fmt.Sprintf("Saved the reason on card #%d and in the project's knowledge.", in.Proposal), nil
	case "login_blocked":
		if err := t.Store.BlockRoutineLogin(t.Project, name, in.Text, in.BlockedOn); err != nil {
			return "", err
		}
		return fmt.Sprintf("Recorded the blocker for %s; no reminder counted. You are woken again when the blocking threads finish (else within an hour).", name), nil
	}
	return "", errors.New("action is list, create, update, retire, reason or login_blocked")
}

// apply sets the fields given on w. A script (run, files) makes it a
// script trigger (FEN-458); an older thread / timer / command watcher given
// one becomes one, its fixed rules dropped.
func (in watcherInput) apply(w *board.Watcher) error {
	set := func(dst *string, v string) {
		if v = strings.TrimSpace(v); v != "" {
			*dst = v
		}
	}
	set(&w.Title, in.Title)
	set(&w.Service, in.Service)
	set(&w.ServiceTitle, in.ServiceTitle)
	set(&w.What, in.What)
	if state := strings.TrimSpace(in.Connection); state != "" && in.ConnectionParts == nil {
		w.SetConnection(strings.ToLower(state))
	}
	set(&w.ConnectionNote, in.ConnectionNote)
	if in.ConnectionParts != nil {
		w.ConnectionParts = append([]board.ConnectionPart(nil), (*in.ConnectionParts)...)
	}
	set(&w.Why, in.Why)
	set(&w.Expect, in.Expect)
	set(&w.From, in.From)
	set(&w.Focus, in.Focus)
	set(&w.Wake.Note, in.Note)
	if in.Fix != nil {
		fix := *in.Fix
		w.Fix = &fix
	}
	if in.Run != nil || in.Files != nil {
		src := board.WatchSource{Kind: board.WatchScript}
		if w.Watch.Kind == board.WatchScript {
			src = w.Watch
		}
		if in.Run != nil {
			src.Run = strings.TrimSpace(*in.Run)
		}
		if in.Files != nil {
			src.Files = in.Files
		}
		if w.Watch.Kind != board.WatchScript {
			w.Every, w.First, w.Retire = 0, 0, board.RetireRule{}
			w.Wake = board.WakeRule{On: board.WakeFire, Note: w.Wake.Note}
		}
		w.Watch = src
	}
	if strings.TrimSpace(in.Every) != "" {
		d, err := board.ParseSpan(in.Every)
		if err != nil {
			return fmt.Errorf("every: %v", err)
		}
		w.Every = d
	}
	if w.Watch.Kind == "" {
		return errors.New("create needs the script: run (a command) and/or files")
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
const iconRules = `One <svg viewBox="0 0 24 24"> of 1 to 6 simple shapes (path, circle, ellipse, rect, line, polyline, polygon) that says what it watches at a glance, e.g. a clock for a recheck later, a branch for CI, a document for a page. Line icon only, like Lucide: strokes with no fill (fill="none"), stroke="currentColor" or no stroke attribute, no colours, gradients, text, emoji, images, styles, scripts or links. Use the whole grid like the app's own icons: keep lines between about 1.5 and 22.5 (a round icon is a circle r=10.5 at 12,12; a square one about 19 wide), so it is as large as the icons beside it. The stroke width, caps and joins are set for you (1.85, i.e. 1.23 px at 16 px; round), so draw with clear gaps: nothing closer than 3 units. Under 4 KB.`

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

// listWatchers is action=list's answer.
func listWatchers(f board.WatcherFile, loc *time.Location) string {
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
		if w.Watch.Kind == board.WatchScript {
			fmt.Fprintf(&b, "Runs %s (action=show for its script and log).\n", w.WatchLine())
		} else {
			fmt.Fprintf(&b, "Older fixed watcher: watches %s every %s; wakes on %s; retires %s. Give it a script (run/files) to make it a script trigger.\n", w.WatchLine(), w.Every, w.Wake.On, w.RetireLine(loc))
		}
		if w.Wake.Note != "" {
			fmt.Fprintf(&b, "When woken: %s\n", w.Wake.Note)
		}
		if w.Fix != nil {
			fmt.Fprintf(&b, "Standing fix: files \"%s\" threads (%d filed so far).\n", w.Fix.Title, fixThreads(w))
		}
		if w.From != "" {
			fmt.Fprintf(&b, "Learned from %s.\n", w.From)
		}
		if w.Focus != "" {
			fmt.Fprintf(&b, "Measures the milestone: %s\n", w.Focus)
		}
		if w.Activated != nil {
			fmt.Fprintf(&b, "Active since %s; %d checks, %d wakes", stamp(*w.Activated, loc, "2006-01-02 15:04"), w.Stats.Checks, w.Stats.Wakes)
			if w.Stats.LastWake != nil {
				fmt.Fprintf(&b, ", last %s", stamp(*w.Stats.LastWake, loc, "2006-01-02 15:04"))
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
		b.WriteString("# Watchers the person stopped and proposals they rejected (don't start or propose these or anything like them again unless asked)\n")
		for i := len(f.Rejected) - 1; i >= 0 && i >= len(f.Rejected)-20; i-- {
			r := f.Rejected[i]
			action := "rejected " + r.Action
			if r.Stopped {
				action = "stopped"
			}
			fmt.Fprintf(&b, "- %s %s %s (%s, %s): %s\n", day(r.At, loc, "2006-01-02"), action, r.Title, r.Name, r.Watch, reasonOr(r.Reason))
		}
	}
	return b.String()
}

func init() {
	toolList = append(toolList, watcherTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": watcherTool["name"], "description": watcherTool["description"], "parameters": watcherTool["inputSchema"],
	}})
}

// fixThreads counts the threads a fix watcher filed.
func fixThreads(w board.Watcher) int {
	seen := map[int]bool{}
	for _, r := range w.Stats.Fixes {
		seen[r.Number] = true
	}
	return len(seen)
}

// showWatcher is action=show's answer: one trigger as it is, its script and
// the end of its log (FEN-458), so the owner agent can debug or change it.
func (t Tools) showWatcher(w board.Watcher) string {
	var b strings.Builder
	loc := t.zone()
	fmt.Fprintf(&b, "## %s (%s): %s\n", w.Title, w.Name, w.State)
	if w.What != "" {
		fmt.Fprintf(&b, "What: %s\n", w.What)
	}
	if w.Why != "" {
		fmt.Fprintf(&b, "Why: %s\n", w.Why)
	}
	if w.Wake.Note != "" {
		fmt.Fprintf(&b, "Note for when it fires: %s\n", w.Wake.Note)
	}
	if w.Fix != nil {
		fmt.Fprintf(&b, "Standing fix: files \"%s\" threads (%d filed so far).\n", w.Fix.Title, fixThreads(w))
	}
	fmt.Fprintf(&b, "Checks/runs %d, fires %d, failed runs %d", w.Stats.Checks, w.Stats.Wakes, w.Stats.Failures)
	if w.Stats.LastCheck != nil {
		fmt.Fprintf(&b, ", last run ended %s", stamp(*w.Stats.LastCheck, loc, "2006-01-02 15:04"))
	}
	if w.Stats.LastWake != nil {
		fmt.Fprintf(&b, ", last fire %s", stamp(*w.Stats.LastWake, loc, "2006-01-02 15:04"))
	}
	if w.Stats.Next != nil {
		fmt.Fprintf(&b, ", next run %s", stamp(*w.Stats.Next, loc, "2006-01-02 15:04"))
	}
	b.WriteString(".\n")
	if w.Watch.Kind != board.WatchScript {
		fmt.Fprintf(&b, "Older fixed watcher: %s every %s, wakes on %s, retires %s.\n", w.WatchLine(), w.Every, w.Wake.On, w.RetireLine(loc))
		return b.String()
	}
	dir := t.Store.TriggerDir(t.Project, w.Name)
	fmt.Fprintf(&b, "Folder on the cloud computer: %s (src/ its files, state/ kept between runs)\n", dir)
	if w.Watch.Run != "" {
		fmt.Fprintf(&b, "run: %s\n", w.Watch.Run)
	}
	if w.Every > 0 {
		fmt.Fprintf(&b, "every: %s\n", w.Every)
	}
	for _, n := range w.Watch.FileNames() {
		fmt.Fprintf(&b, "\n### %s\n```\n%s\n```\n", n, strings.TrimRight(w.Watch.Files[n], "\n"))
	}
	if data, err := os.ReadFile(filepath.Join(dir, "output.log")); err == nil {
		lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
		lines = lines[max(0, len(lines)-40):]
		tail := strings.Join(lines, "\n")
		const maxWatcherLogBytes = 4000
		if len(tail) > maxWatcherLogBytes {
			cut := tail[len(tail)-maxWatcherLogBytes:]
			if nl := strings.IndexByte(cut, '\n'); nl >= 0 && nl < len(cut)-1 {
				cut = cut[nl+1:]
			}
			tail = fmt.Sprintf("… (earlier log truncated; showing last %d bytes)\n%s", len(cut), strings.ToValidUTF8(cut, ""))
		}
		fmt.Fprintf(&b, "\n### Last lines of its log (output.log; \"! \" is stderr)\n```\n%s\n```\n", tail)
	} else {
		b.WriteString("\nNo log yet: it hasn't run.\n")
	}
	return b.String()
}
