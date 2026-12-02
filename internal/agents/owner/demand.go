package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// The demand review (FEN-451, #544): FEN-442's review machinery pointed at
// demand instead of at the watchers. It runs from the same runner loop
// (tickReviews, an in-memory deadline: no new timer or goroutine), on the
// same events (a thread done, failed or sent back; the person's message in
// the channel) and at least once a day. Each run is two passes:
//
//  1. the cheap pass in code (demand_scan.go) reads the threads, the
//     channel and the watchers and ranks candidates;
//  2. only when there are new candidates (or new evidence for one the owner
//     agent saw), a quiet wake gives the best few to the owner agent, which
//     thinks them through: most are dropped; the rest become proposal cards
//     (demand action=propose) or standing watchers (watcher action=create
//     with fix, #546). Nothing new: no model call, nothing said.

// DemandConfig paces the demand review.
type DemandConfig struct {
	Off bool
	// Every: the daily run (24 h).
	Every time.Duration
	// Debounce: the least time between two runs started by events (3 h).
	Debounce time.Duration
	// Settle: a burst of events must be quiet this long (10 min).
	Settle time.Duration
	// Give: at most this many candidates per wake (10).
	Give int
}

func (c DemandConfig) every() time.Duration    { return orDuration(c.Every, 24*time.Hour) }
func (c DemandConfig) debounce() time.Duration { return orDuration(c.Debounce, 3*time.Hour) }
func (c DemandConfig) settle() time.Duration   { return orDuration(c.Settle, 10*time.Minute) }
func (c DemandConfig) give() int {
	if c.Give > 0 {
		return c.Give
	}
	return 10
}

// DemandConfigFromEnv: FENNEC_DEMAND_REVIEW=off, FENNEC_DEMAND_REVIEW_EVERY
// (24h), FENNEC_DEMAND_REVIEW_DEBOUNCE (3h), FENNEC_DEMAND_REVIEW_SETTLE
// (10m).
func DemandConfigFromEnv() DemandConfig {
	var c DemandConfig
	c.Off = strings.EqualFold(os.Getenv("FENNEC_DEMAND_REVIEW"), "off")
	for name, into := range map[string]*time.Duration{
		"FENNEC_DEMAND_REVIEW_EVERY":    &c.Every,
		"FENNEC_DEMAND_REVIEW_DEBOUNCE": &c.Debounce,
		"FENNEC_DEMAND_REVIEW_SETTLE":   &c.Settle,
	} {
		if v := os.Getenv(name); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				*into = d
			} else {
				log.Printf("demand review: ignoring %s=%q", name, v)
			}
		}
	}
	return c
}

// NextDemand is when a project's next demand review is due: events once
// they settled, never sooner than Debounce after the last run; else Every
// after it.
func (c DemandConfig) NextDemand(d board.DemandBook) time.Time {
	if len(d.Pending) == 0 {
		return d.LastRun.Add(c.every())
	}
	first, last := d.Pending[0].At, d.Pending[0].At
	for _, t := range d.Pending {
		if t.Kind == "manual" {
			return t.At
		}
		if t.At.Before(first) {
			first = t.At
		}
		if t.At.After(last) {
			last = t.At
		}
	}
	at := last.Add(c.settle())
	if cap := first.Add(c.debounce()); cap.Before(at) {
		at = cap
	}
	if gap := d.LastRun.Add(c.debounce()); gap.After(at) {
		at = gap
	}
	return at
}

// demandTrigger queues events for a project's next demand review.
func (r Runner) demandTrigger(project string, ts ...board.WatcherTrigger) {
	if r.Demand.Off || len(ts) == 0 {
		return
	}
	if err := r.Store.AddDemandTriggers(project, ts...); err != nil {
		log.Printf("demand review %s: %v", project, err)
		return
	}
	r.review.poke(project)
}

// demandIfDue runs a project's demand review when it is due and returns
// when the next one is.
func (r Runner) demandIfDue(project string, now time.Time) (time.Time, error) {
	cfg := r.Demand
	if cfg.Off {
		return time.Time{}, nil
	}
	// Not due: a read, no write (a write would poke the runner again).
	if b, err := r.Store.WatcherBook(project); err == nil && b.Demand != nil && !b.Demand.LastRun.IsZero() {
		if due := cfg.NextDemand(*b.Demand); now.Before(due) {
			return due, nil
		}
	}
	var (
		start bool
		taken []board.WatcherTrigger
		book  board.DemandBook
		next  time.Time
	)
	_, err := r.Store.ChangeDemand(project, func(d *board.DemandBook) error {
		if d.LastRun.IsZero() {
			// First look: the first run comes after a settle, not at once
			// in every project on a deploy, and not a day later.
			d.LastRun = now.Add(-cfg.every()).Add(cfg.settle())
		}
		due := cfg.NextDemand(*d)
		if now.Before(due) {
			next = due
			return nil
		}
		taken, d.Pending = d.Pending, nil
		if len(taken) == 0 {
			taken = []board.WatcherTrigger{{At: now, Kind: "timer"}}
		}
		d.LastRun = now
		book = *d
		start = true
		next = cfg.NextDemand(*d)
		return nil
	})
	if err != nil || !start {
		return next, err
	}
	found, err := r.scanDemand(project, book, taken, now)
	if err != nil {
		return next, err
	}
	// #572: what the triggers did since the last summary, for at most one
	// channel summary a day.
	activity := r.triggerActivity(project, book.LastDigest, now)
	var give []*board.DemandCandidate
	var final board.DemandBook
	digest := false
	final, err = r.Store.ChangeDemand(project, func(d *board.DemandBook) error {
		for k, c := range found {
			cur := d.Candidates[k]
			if cur == nil {
				d.Candidates[k] = c
				continue
			}
			cur.Evidence, cur.Terms, cur.Score, cur.First, cur.Last = c.Evidence, c.Terms, c.Score, c.First, c.Last
			if cur.Title == "" {
				cur.Title = c.Title
			}
			if (cur.State == board.DemandNew || cur.State == board.DemandGiven) && c.State == board.DemandCovered {
				cur.State, cur.Note = c.State, c.Note
			}
		}
		give = pickDemand(*d, cfg.give(), now)
		for _, c := range give {
			c.State, c.Given, c.GivenRefs = board.DemandGiven, now, c.Refs()
		}
		open := 0
		for _, c := range d.Candidates {
			if (c.State == board.DemandNew || c.State == board.DemandGiven) && c.Score >= demandMinGive {
				open++
			}
		}
		digest = len(activity) > 0 && now.Sub(d.LastDigest) >= digestEvery
		if digest {
			d.LastDigest = now
		}
		run := board.DemandRun{At: now, Triggers: board.WatcherTriggerKinds(taken), Found: open, Given: len(give), Outcome: "quiet"}
		if len(give) > 0 || digest {
			run.Outcome = "pending"
		}
		d.Runs = append(d.Runs, run)
		// Copies: the book is written once this returns.
		for i, c := range give {
			cp := *c
			give[i] = &cp
		}
		return nil
	})
	if err != nil {
		return next, err
	}
	if len(give) == 0 && !digest {
		log.Printf("demand review %s: %d candidate(s), nothing new; the model was not called", project, len(found))
		r.demandStatus(project, now, 0)
		return next, nil
	}
	body := r.demandBody(project, taken, give, final, now)
	if digest {
		body += digestSection(activity, r.zone(project))
	}
	if _, err := r.Store.WakeOwner(project, board.OwnerWake{Ingestion: board.DemandReviewName, Kind: "demand",
		Finding: "demand review", Count: len(give)}, body); err != nil {
		return now.Add(time.Minute), err
	}
	log.Printf("demand review %s: started (%s; %d of %d candidate(s); %d bytes)", project, strings.Join(board.WatcherTriggerKinds(taken), ", "), len(give), len(found), len(body))
	r.demandStatus(project, now, len(give))
	return next, nil
}

// pickDemand is what goes to the owner agent: candidates never given, or
// with new evidence since, above the bar, best first. Sources the person
// keeps turning down are looked at less: their weight lowers the score.
func pickDemand(d board.DemandBook, n int, now time.Time) []*board.DemandCandidate {
	var list []*board.DemandCandidate
	for _, c := range d.Candidates {
		switch {
		case c.Score < demandMinGive:
		case c.State == board.DemandNew:
			list = append(list, c)
		case c.State == board.DemandGiven && c.Refs() > c.GivenRefs:
			list = append(list, c)
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Score != list[j].Score {
			return list[i].Score > list[j].Score
		}
		return list[i].Key < list[j].Key
	})
	if len(list) > n {
		list = list[:n]
	}
	return list
}

// demandStatus lists the demand review among the watchers, like the
// watcher review: a watcher the runner runs, always well.
func (r Runner) demandStatus(project string, now time.Time, given int) {
	st := ingestion.Status{Name: board.DemandReviewName, Project: project, Title: "Demand review",
		Cadence: r.Demand.every(), Health: ingestion.OK, Since: now,
		Last: &ingestion.Heartbeat{Started: now, At: now, OK: true, Items: given}}
	if f, err := r.Store.Ingestions(project); err == nil {
		for _, old := range f.Ingestions {
			if old.Name == st.Name {
				st.Since, st.LastItems = old.Since, old.LastItems
			}
		}
	}
	if given > 0 {
		st.LastItems = now
	}
	if err := r.Store.SetIngestionStatus(project, st); err != nil {
		log.Printf("demand review %s: %v", project, err)
	}
}

// demandBody is the wake: why now, how each source has fared with the
// person, the candidates with their evidence, the standing fixes, and the
// latest rejections. The instructions are in the (cached) system prompt.
func (r Runner) demandBody(project string, taken []board.WatcherTrigger, give []*board.DemandCandidate, d board.DemandBook, now time.Time) string {
	var b strings.Builder
	loc := r.zone(project)
	b.WriteString("## Demand review\n\nWhy now: ")
	var why []string
	for _, t := range taken {
		w := t.Kind
		if t.Ref != "" {
			w += " " + t.Ref
		}
		why = append(why, w)
	}
	b.WriteString(oneLine(strings.Join(why, ", "), 300))
	b.WriteString("\n\nSources (proposals made, accepted, rejected; weight from the person's answers):")
	for _, s := range board.DemandSources {
		l := d.Sources[s]
		if l == nil {
			fmt.Fprintf(&b, " %s 0;", s)
			continue
		}
		fmt.Fprintf(&b, " %s %d/%d/%d %.0f%%;", s, l.Fired, l.Accepted, l.Rejected, d.SourceWeight(s)*100)
	}
	b.WriteString("\n\nCandidates, best first (key, source, score; evidence: where, when, what it says):\n")
	for i, c := range give {
		again := ""
		if c.GivenRefs > 0 {
			again = fmt.Sprintf(", seen before, now %d refs", c.Refs())
		}
		fmt.Fprintf(&b, "\n%d. %s [%s, %.1f%s]\n", i+1, c.Key, c.Source, c.Score, again)
		ev := append([]board.DemandEvidence(nil), c.Evidence...)
		sort.SliceStable(ev, func(i, j int) bool { return ev[i].At.After(ev[j].At) })
		for _, e := range ev[:min(len(ev), 3)] {
			fmt.Fprintf(&b, "   - %s (%s): %s\n", e.Ref, stamp(e.At, loc, "01-02 15:04"), oneLine(e.Text, 220))
		}
		if len(ev) > 3 {
			fmt.Fprintf(&b, "   - and %d more\n", len(ev)-3)
		}
	}
	if f, err := r.Store.Watchers(project); err == nil {
		var fixes []string
		for _, w := range f.Active() {
			if w.Fix != nil {
				fixes = append(fixes, fmt.Sprintf("%s (%s)", w.Name, w.Fix.Title))
			}
		}
		if len(fixes) > 0 {
			fmt.Fprintf(&b, "\nStanding fixes already running: %s.\n", strings.Join(fixes, ", "))
		}
	}
	if n := len(d.Rejected); n > 0 {
		b.WriteString("\nRecently rejected proposals (never propose these or anything like them again):\n")
		for _, x := range d.Rejected[max(0, n-5):] {
			fmt.Fprintf(&b, "- %s %q: %s\n", day(x.At, loc, "01-02"), x.Title, orNone(x.Reason))
		}
	}
	if left := board.DemandPerDay - d.PostedToday(now); left <= 0 {
		b.WriteString("\nNo more cards today: keep what is worth it for another day (leave it undecided).\n")
	}
	return b.String()
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "no reason given"
	}
	return s
}

// demandTool is the owner agent's side of the demand review.
var demandTool = map[string]any{
	"name": "demand",
	"description": "Answer a demand review's candidates (see the system prompt). " +
		"action=propose posts a proposal card for a new thread: the person approves (the thread is filed with your what and the evidence) or rejects it with one tap (needs key, title, what; evidence defaults to the candidate's). " +
		"action=drop records that a candidate is not worth proposing, with why (it isn't given to you again unless new evidence comes). " +
		"action=handled records that you took care of it another way (e.g. a standing watcher, a follow-up on a thread), with why. " +
		"The card is the message: don't also describe it in a post.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{"type": "string", "enum": []string{"propose", "drop", "handled"}},
			"key":    map[string]any{"type": "string", "description": "the candidate's key, e.g. tail:testoperationsgolden; propose may give a new idea without one."},
			"title":  map[string]any{"type": "string", "description": "propose: the thread's title, in the person's language, a few words."},
			"what":   map[string]any{"type": "string", "description": "propose: one sentence of what the thread does, in the person's language, decidable in five seconds on a phone. No internal terms, limits or numbers about the review itself."},
			"evidence": map[string]any{"type": "array", "description": "propose: 1 to 3 threads or messages it comes from, each with a short quote or summary in the person's language.",
				"items": map[string]any{"type": "object", "additionalProperties": false, "required": []string{"ref", "text"},
					"properties": map[string]any{
						"ref":  map[string]any{"type": "string", "description": "FEN-12, or #12 for a channel message."},
						"text": map[string]any{"type": "string"},
					}}},
			"why": map[string]any{"type": "string", "description": "drop, handled: why, for the ledger (not shown to the person)."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

func (t Tools) demand(raw json.RawMessage) (string, error) {
	var in struct {
		Action, Key, Title, What, Why string
		Evidence                      []board.DemandEvidence
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	key := strings.TrimSpace(in.Key)
	switch in.Action {
	case "propose":
		book, err := t.Store.WatcherBook(t.Project)
		if err != nil {
			return "", err
		}
		idea := board.DemandIdea{Key: key, Title: in.Title, Evidence: in.Evidence}
		if book.Demand != nil {
			if c := book.Demand.Candidates[key]; c != nil {
				idea.Source = c.Source
				if len(idea.Evidence) == 0 {
					ev := append([]board.DemandEvidence(nil), c.Evidence...)
					sort.SliceStable(ev, func(i, j int) bool { return ev[i].At.After(ev[j].At) })
					idea.Evidence = ev[:min(len(ev), 3)]
				}
			}
		}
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
	case "drop", "handled":
		if key == "" || strings.TrimSpace(in.Why) == "" {
			return "", fmt.Errorf("%s needs key and why", in.Action)
		}
		state := board.DemandDropped
		if in.Action == "handled" {
			state = board.DemandStanding
		}
		found := false
		_, err := t.Store.ChangeDemand(t.Project, func(d *board.DemandBook) error {
			if c := d.Candidates[key]; c != nil {
				found = true
				c.State, c.Note = state, oneLine(in.Why, 300)
			}
			return nil
		})
		if err != nil {
			return "", err
		}
		if !found {
			return "", fmt.Errorf("no candidate %q", key)
		}
		t.Credit.give(board.DemandReviewName)
		return fmt.Sprintf("Recorded: %s %s.", key, map[string]string{"drop": "dropped", "handled": "handled"}[in.Action]), nil
	}
	return "", errors.New("action is propose, drop or handled")
}

// demandGuide is the system prompt's part on demand reviews (FEN-451).
const demandGuide = `Demand review: once a day, and when threads finish or are sent back or the person writes here, the demand review may wake you (a "## Demand review" finding) with candidates a cheap pass found in this project's threads and channel, each with its evidence: entries of AGENDA.md's Focus or Direction that nothing recent works on (goal), loose ends agents left in their reports (a known failure nobody fixed, "I can open a thread for that", what is left), what the person asked more than once or said came back, what held up several threads, kinds of thread that keep coming back or a fix just done (recur), and trouble nobody can see (intermittent, unexplained). This works the same in every project: read its AGENDA.md and TASTE.md, not another project's. The person's bandwidth is the scarce thing: most candidates are not worth their attention. For each one, read its evidence (and the thread with history or thread tools when needed), then do one of:
- drop it (demand action=drop, with why): already done, a thread or watcher covers it, it doesn't matter to the goals, or the evidence is thin. This is the usual answer.
- make it standing (recur, or a failure that will come back, #546): create a watcher with from and fix (see "Make it standing" above), or a plain watcher when a sensor is missing and no code is needed; then demand action=handled with why. A failure that already has a standing fix needs nothing: pass it on in that watcher's fix.known only if it was never filed.
- for a goal gap: work out what would show how far the project is from that goal (a number, a check, a page to look at) and how to measure it cheaply; create a trigger that measures it when no code is needed (then demand action=handled), else propose the thread that adds the measurement or closes the gap.
- do it (thread action=create, then demand action=handled): when the person's taste (GLOBAL_TASTE / TASTE.md) lets you act without asking on this kind of thing (e.g. a failing check, a known failure or loose end a report left, a problem that came back), file the thread yourself: it is recorded as opened by this review and you close it when it is done.
- propose it (demand action=propose), for what needs the person's yes by their taste (product direction, design, removing something, money, publishing, or anything their taste doesn't cover): one thread the person would approve in five seconds on a phone. Title: a few words. What: one sentence of what the thread does. Evidence: the threads or messages it comes from. In the person's language, no internal terms (candidate, source, key, score), no limits or thresholds. When the fix is a sensor that needs code, propose the thread that adds it.
Rank by value to the project's agenda (AGENDA.md: the Now milestone first) and the person's taste (TASTE.md); never propose what was rejected (TASTE.md › Rejected proposals) or anything like it. A few good cards beat many: when the day's cards are out, leave the rest undecided. Post nothing else about the review: no conclusion means no message at all.
`

func init() {
	toolList = append(toolList, demandTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": demandTool["name"], "description": demandTool["description"], "parameters": demandTool["inputSchema"],
	}})
}

// digestEvery: the triggers' activity is summed up in the channel at most
// this often (#572).
const digestEvery = 20 * time.Hour

// triggerActivity is what triggers did since: threads a fix trigger filed
// and trigger threads closed, from the triggers' activity.
func (r Runner) triggerActivity(project string, since, now time.Time) []board.IngestionEvent {
	feed, err := r.Store.Ingestions(project)
	if err != nil {
		return nil
	}
	// No summary yet: everything (both kinds are new with #546 and #570).
	var out []board.IngestionEvent
	for _, e := range feed.Events {
		if e.At.After(since) && e.At.Before(now.Add(time.Second)) && (e.Code == "fix" || e.Code == "closed") {
			out = append(out, e)
		}
	}
	return out
}

// digestSection hands the owner agent the triggers' activity to sum up.
func digestSection(activity []board.IngestionEvent, loc *time.Location) string {
	var b strings.Builder
	b.WriteString("\n## What the triggers did since the last summary\n\n")
	for _, e := range activity[max(0, len(activity)-20):] {
		fmt.Fprintf(&b, "- %s %s: %s\n", stamp(e.At, loc, "01-02 15:04"), e.Ingestion, oneLine(e.Text, 160))
	}
	b.WriteString("\nThis is the day's only summary of them: if any of it is worth the person's attention, post ONE short message summing it up (what was fixed, what is still open); else post nothing.\n")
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
