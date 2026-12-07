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
	"description": "Manage cloud-script Monitors (see Your watchers). " +
		board.TriggerProtocol + " " +
		"Actions: list (monitors/proposals/rejected), show (script/log), create (starts without approval, posts notice), update (run/files/every need approval; metadata applies at once), retire (propose), reason (save rejected/stopped feedback). Do not repeat notices/cards in post.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":   map[string]any{"type": "string", "enum": []string{"list", "show", "create", "update", "retire", "reason"}},
			"proposal": map[string]any{"type": "integer", "description": "reason: rejected card message id (#N)."},
			"text":     map[string]any{"type": "string", "description": "reason: person's reason in their words."},
			"name":     map[string]any{"type": "string", "description": "show/create/update/retire: lowercase-dashed id."},
			"title":    map[string]any{"type": "string", "description": "create: short title in person's language."},
			"what":     map[string]any{"type": "string", "description": "create: plain phrase for when it fires (person's language)."},
			"icon":     map[string]any{"type": "string", "description": "create/update: SVG icon. " + iconRules},
			"run":      map[string]any{"type": "string", "description": "create/update: sh -c start command in script dir (optional if single #! file)."},
			"files": map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"},
				"description": "create/update: script files map (<=8 files, <=32 KB total; replaces all on update)."},
			"every": map[string]any{"type": "string", "description": "create/update: repeat interval after exit (e.g. 10m, 6h; >=1m, default 10m; omit for long-running)."},
			"note":  map[string]any{"type": "string", "description": "create/update: what to do on fire (returned with each fire)."},
			"why":   map[string]any{"type": "string", "description": "create/update/retire: 1–2 sentences in person's language shown on notice/card (no #N message numbers)."},
			"from":  map[string]any{"type": "string", "description": "create: source thread ref when making a one-off request standing."},
			"fix": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"title"},
				"description": "create: standing fix—files a fix thread directly on fire (no wake) unless an open thread covers the same failure.",
				"properties": map[string]any{
					"title": map[string]any{"type": "string", "description": "Filed thread title (person's language)."},
					"brief": map[string]any{"type": "string", "description": "Extra instructions (verify, push)."},
					"known": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Already-known failures (one line each)."},
				}},
			"expect": map[string]any{"type": "string", "description": "create/update: expected fire frequency (person's language)."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

type watcherInput struct {
	Action, Name, Title, What, Icon, Every, Why, Expect, Text, From, Note string
	Run                                                                   *string
	Files                                                                 map[string]string
	Fix                                                                   *board.FixRule
	Proposal                                                              int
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

	}
	return "", errors.New("action is list, create, update, retire, reason")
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
	set(&w.What, in.What)
	set(&w.Why, in.Why)
	set(&w.Expect, in.Expect)
	set(&w.From, in.From)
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
const iconRules = `One <svg viewBox="0 0 24 24"> (<=4 KB), 1–6 shapes (path/circle/ellipse/rect/line/polyline/polygon), fill="none", stroke="currentColor" (no colors/text/emoji/images/scripts), bounds ~1.5–22.5, gaps >=3 (stroke-width 1.85 set for you).`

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
