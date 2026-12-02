package owner

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// Work sessions (FEN-471, #648, #650, #652, #654, #686): besides events,
// the owner agent keeps moving its agenda (AGENDA.md) forward, around the
// clock. Changes are coalesced; unused dispatch capacity also wakes a
// session after ten minutes even when nothing changes.
//
//  1. Every minute, per project, a few stats (the threads' directory, the
//     channel, the triggers' feed and declarations) tell whether anything
//     was written; only then the cheap pass in code reads what changed
//     since the last session that woke the agent, other than by the agent
//     itself: threads that finished, failed or went to review, the
//     person's messages, edits to the agenda by anyone else, the Focus
//     triggers' fires.
//  2. A quiet wake hands that to the owner agent, which picks the next
//     thing most worth moving, does it, and updates AGENDA.md with why.
//     It comes once the changes settle (Settle, 5 min without another),
//     at most MaxWait (15 min) after the first, and at least MinGap
//     (10 min) after the last session. Basis: thread events on 11-30 and
//     12-01 (121) came a median 3.2 min apart (p75 6.7, p90 13.1); waiting
//     5 quiet minutes folds a burst into one session (41 sessions instead
//     of 84 at 2 min), and each thread event already gets its own event
//     run at once, so a session needn't be quicker than that.
//  3. Right after the service starts (a deploy, an upgrade), a project
//     whose agenda has no Focus gets a session at once (#686), unless an
//     alignment card already waits, no session ever saw it and nothing
//     changed since the last one, or it has nothing in it yet; and the
//     week's card is asked for once a week.
//
// The quota (usage.go) decides how much work a session starts, not when it
// comes (#686): its wake carries the Quota line, and an unknown reading is
// the middle level. A session costs about what an event run does (median
// 30k base-input tokens, p90 83k, over 110 runs on 2026-12-01).

// AgendaConfig paces the work sessions.
type AgendaConfig struct {
	Off bool
	// Settle, MaxWait and MinGap pace sessions after changes (5, 15 and
	// 10 min).
	Settle, MaxWait, MinGap time.Duration
	// AlignOff turns the agenda alignment off (FEN-475, agenda_align.go).
	AlignOff bool
	// Repos is where the projects' repositories are checked out (default
	// ~/repos/<owner>/<name>); a new project's README comes from there.
	Repos string
}

func (c AgendaConfig) repos() string {
	if c.Repos != "" {
		return c.Repos
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "repos")
}

func (c AgendaConfig) settle() time.Duration  { return orDuration(c.Settle, 5*time.Minute) }
func (c AgendaConfig) maxWait() time.Duration { return orDuration(c.MaxWait, 15*time.Minute) }
func (c AgendaConfig) minGap() time.Duration  { return orDuration(c.MinGap, 10*time.Minute) }

// agendaCheck is how often each project's few stats are looked at.
const agendaCheck = time.Minute

// AgendaConfigFromEnv: FENNEC_AGENDA=off, FENNEC_AGENDA_SETTLE (5m),
// FENNEC_AGENDA_MAX_WAIT (15m), FENNEC_AGENDA_MIN_GAP (10m),
// FENNEC_AGENDA_ALIGN=off.
func AgendaConfigFromEnv() AgendaConfig {
	var c AgendaConfig
	c.Off = strings.EqualFold(os.Getenv("FENNEC_AGENDA"), "off")
	c.AlignOff = strings.EqualFold(os.Getenv("FENNEC_AGENDA_ALIGN"), "off")
	for name, into := range map[string]*time.Duration{
		"FENNEC_AGENDA_SETTLE":   &c.Settle,
		"FENNEC_AGENDA_MAX_WAIT": &c.MaxWait,
		"FENNEC_AGENDA_MIN_GAP":  &c.MinGap,
	} {
		if v := os.Getenv(name); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				*into = d
			} else {
				log.Printf("work sessions: ignoring %s=%q", name, v)
			}
		}
	}
	return c
}

// agendaMem is a project's work-session state in memory: when it is next
// looked at, the stats seen last, and the changes waiting for a session.
type agendaMem struct {
	next        time.Time
	stamp       string
	first, last time.Time
	started     bool
}

func (w *watchReview) agendaOf(project string) *agendaMem {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.agenda == nil {
		w.agenda = map[string]*agendaMem{}
	}
	m := w.agenda[project]
	if m == nil {
		m = &agendaMem{}
		w.agenda[project] = m
	}
	return m
}

// tickAgenda runs the work sessions that are due; it reads nothing for a
// project before its next look.
func (r Runner) tickAgenda(now time.Time, projects []string) {
	if r.Agenda.Off || r.review == nil {
		return
	}
	for _, p := range projects {
		m := r.review.agendaOf(p)
		if now.Before(m.next) {
			continue
		}
		next, err := r.agendaIfDue(p, m, now)
		if err != nil {
			log.Printf("work session %s: %v", p, err)
			next = now.Add(time.Minute)
		}
		m.next = next
	}
}

// agendaStamp changes whenever the project's threads, channel or triggers
// are written: a few stats.
func (r Runner) agendaStamp(project string) string {
	var b strings.Builder
	b.WriteString(r.Store.ProjectStamp(project))
	dir := r.Store.MainDir(project)
	for _, f := range []string{"channel.json", "ingestions.json", "watchers.json"} {
		if info, err := os.Stat(filepath.Join(dir, f)); err == nil {
			fmt.Fprintf(&b, "%d.%d;", info.ModTime().UnixNano(), info.Size())
		} else {
			b.WriteString("-;")
		}
	}
	return b.String()
}

// agendaIfDue starts a project's work session when one is due and returns
// when to look again.
func (r Runner) agendaIfDue(project string, m *agendaMem, now time.Time) (time.Time, error) {
	if _, err := r.Store.Project(project); err != nil {
		if errors.Is(err, board.ErrNotFound) {
			return now.Add(agendaCheck), nil
		}
		return now.Add(agendaCheck), err
	}
	loc := r.zone(project)
	b, err := r.Store.WatcherBook(project)
	if err != nil {
		return now.Add(time.Minute), err
	}
	var a board.AgendaBook
	if b.Agenda != nil {
		a = *b.Agenda
	}
	since := a.Woke
	if since.IsZero() {
		since = a.Last
	}
	if since.IsZero() {
		since = now.Add(-24 * time.Hour)
	}
	focus, text := r.agendaFocus(project)
	quota := r.dispatchQuota(project, now)
	level := quota.Level(now)
	dispatch, err := r.dispatchProgress(project, text, level, a.Dispatch, now)
	if err != nil {
		return now.Add(agendaCheck), err
	}
	var why []string
	demand := b.Demand != nil && b.Demand.Work != ""
	if demand && now.Sub(a.Woke) >= r.Agenda.minGap() && !r.dispatchPending(project) {
		why = append(why, "new demand evidence")
	}
	if !dispatch.IdleSince.IsZero() && now.Sub(dispatch.IdleSince) >= dispatchGap && now.Sub(a.Woke) >= r.Agenda.minGap() && !r.dispatchPending(project) {
		why = append(why, "unused dispatch capacity")
	}
	// FEN-484: an agenda not yet in the format gets a session to rewrite
	// it, at most once a day (until the owner agent has).
	oldFormat := ""
	if text != "" {
		oldFormat = board.AgendaOldFormat(text)
		if a.Reviewed != board.AgendaReviewRevision(text) {
			if oldFormat != "" {
				oldFormat += "; "
			}
			oldFormat += "review outcome grouping and completed upkeep for this content revision"
		}
	}
	reviewRevision := board.AgendaReviewRevision(text)
	firstReview := text != "" && a.Reviewed != reviewRevision && !strings.HasPrefix(a.ReviewRequested, board.AgendaReviewVersion)
	reformat := oldFormat != "" && (firstReview || now.Sub(a.Reformat) >= reformatGap)
	if reformat {
		why = append(why, "agenda format")
	}
	if !m.started {
		// #686: after a start, a project without a Focus gets its session
		// at once (the alignment card proposes one), unless one waits.
		// Not again on every restart: only when no session has seen the
		// project as it is (never woke, or something changed since), and
		// not for a project with nothing in it yet.
		m.started = true
		// FEN-475: with the agenda alignment on, an agenda without a Focus
		// is its to ask about (with its own pace), not a session's.
		if len(focus) == 0 && r.Agenda.AlignOff && !r.alignWaiting(project, a) && r.hasActivity(project) {
			if changed, _ := r.agendaChanges(project, since, now); a.Woke.IsZero() || len(changed) > 0 {
				why = append(why, "start, no milestone")
			}
		}
	}
	if st := r.agendaStamp(project); st != m.stamp {
		m.stamp = st
		if changed, _ := r.agendaChanges(project, since, now); len(changed) > 0 {
			if m.first.IsZero() {
				m.first = now
			}
			m.last = now
		}
	}
	week := board.ISOWeek(now, loc)
	weekly := r.Agenda.AlignOff && a.Week != week && a.Asked != week && r.hasActivity(project)
	due := len(why) > 0 || weekly
	if !due && !m.first.IsZero() {
		at := m.last.Add(r.Agenda.settle())
		if cap := m.first.Add(r.Agenda.maxWait()); cap.Before(at) {
			at = cap
		}
		if gap := a.Woke.Add(r.Agenda.minGap()); gap.After(at) {
			at = gap
		}
		if now.Before(at) {
			if next := now.Add(agendaCheck); next.Before(at) {
				at = next
			}
			return at, nil
		}
		due = true
	}
	if !due {
		return now.Add(agendaCheck), nil
	}
	if r.dispatchPending(project) {
		return now.Add(agendaCheck), nil
	}
	changed, lines := r.agendaChanges(project, since, now)
	why = append(why, changed...)
	if weekly {
		why = append(why, "week")
	}
	if _, err := r.Store.ChangeAgenda(project, func(b *board.AgendaBook) error {
		b.Last, b.Woke = now, now
		if reformat {
			b.Reformat = now
			b.ReviewRequested = reviewRevision
		}
		if weekly {
			b.Asked = week
		}
		b.Sessions = append(b.Sessions, board.AgendaSession{At: now, Why: why, Outcome: "pending", Quota: level})
		return nil
	}); err != nil {
		return now.Add(time.Minute), err
	}
	m.first, m.last = time.Time{}, time.Time{}
	body := r.agendaBody(project, now, since, changed, lines, focus, weekly) + dispatchSection(dispatch) + formatSection(oldFormat, reformat) + "\n" + quota.Line(now, loc) + "\n"
	if r.Agenda.AlignOff {
		body += r.alignSection(project, a, focus, now)
	}
	if demand {
		body += "\n" + b.Demand.Work
	}
	if _, err := r.Store.WakeOwner(project, board.OwnerWake{Ingestion: board.AgendaName, Kind: "agenda", Demand: demand,
		Finding: "work session", Count: len(why)}, body); err != nil {
		return now.Add(time.Minute), err
	}
	if demand {
		if _, err := r.Store.ChangeDemand(project, func(d *board.DemandBook) error {
			d.Work = ""
			return nil
		}); err != nil {
			return now.Add(agendaCheck), err
		}
	}
	// The wake itself is a write; what the session does is the agent's.
	m.stamp = r.agendaStamp(project)
	log.Printf("work session %s: started (%s; quota %s; %d bytes)", project, strings.Join(why, ", "), level, len(body))
	r.agendaStatus(project, now, true)
	return now.Add(agendaCheck), nil
}

// reformatGap: an agenda left in the older format is asked to be
// rewritten again after this.
const reformatGap = 24 * time.Hour

// formatSection asks the owner agent to rewrite an agenda that is not in
// the format yet (FEN-484): why, what to do is in the system prompt.
func formatSection(why string, ask bool) string {
	if !ask || why == "" {
		return ""
	}
	return "\n## Agenda format\n\nAGENDA.md needs a format and outcome review (" + why + "). Read it with knowledge action=read. Review every upkeep child by meaning: move independent requirements to their own outcomes and completed upkeep to Shipped, merging duplicates. Preserve goals, priorities, dependencies, open work and thread links. Rewrite where needed, as \"Your agenda\" says. Then read the final AGENDA again and call agenda action=reviewed with its review_revision, even if no edit was needed. Only acknowledge content you actually reviewed; no channel post. Then go on with the session.\n"
}

// hasActivity: the project has a thread or a message from the person.
func (r Runner) hasActivity(project string) bool {
	if list, err := r.Store.Requests(project); err == nil && len(list) > 0 {
		return true
	}
	if c, err := r.Store.Main(project); err == nil {
		for _, m := range c.Messages {
			if !m.Agent && !m.System && !m.Quiet {
				return true
			}
		}
	}
	return false
}

// alignWaiting reports whether the latest alignment card still waits for
// the person.
func (r Runner) alignWaiting(project string, a board.AgendaBook) bool {
	if a.Align == 0 {
		return false
	}
	c, err := r.Store.Main(project)
	if err != nil {
		return false
	}
	for _, m := range c.Messages {
		if m.ID == a.Align && m.Proposal != nil {
			return m.Proposal.State == board.ProposalPending
		}
	}
	return false
}

// alignAfter: this many threads done since the person last answered an
// agenda card, and the session asks whether the direction still holds
// (#659: alignment follows progress, not only the week). The project's
// threads take a median half hour, so on a busy day that is every few
// hours of work; on a quiet one, days.
const alignAfter = 8

// alignSection asks the owner agent to check the direction with the
// person when progress calls for it: there is no Focus, or enough was done
// since the person last aligned. Not while an alignment card waits.
func (r Runner) alignSection(project string, a board.AgendaBook, focus []string, now time.Time) string {
	if r.alignWaiting(project, a) {
		return ""
	}
	since := a.Aligned
	if since.IsZero() {
		since = now.Add(-7 * 24 * time.Hour)
	}
	done := 0
	if list, err := r.Store.Requests(project); err == nil {
		for _, s := range list {
			if s.Status == board.Resolved && s.CompletionTime().After(since) {
				done++
			}
		}
	}
	var b strings.Builder
	switch {
	case len(focus) == 0 && r.Agenda.AlignOff:
		b.WriteString("\n## Alignment\n\nThe agenda has no milestone in Now. From what is done and what is open, propose the roadmap: the milestone for Now, with its number or done criterion, and the ones for Next (agenda action=align).\n")
	case done >= alignAfter:
		fmt.Fprintf(&b, "\n## Alignment\n\n%d threads were done since the person last aligned with you (%s). Check the direction: is the Now milestone reached, stuck, or no longer the most valuable thing? If the next milestone or the priorities should change, propose it (agenda action=align); if they still hold, do nothing about it.\n", done, stamp(since, r.zone(project), "01-02 15:04"))
		b.WriteString(unmeasured(focus))
	}
	return b.String()
}

// agendaChanges is what changed since the last session that woke the
// agent, other than by the agent itself: a short reason per kind (why) and
// the detail lines for the wake.
func (r Runner) agendaChanges(project string, since, now time.Time) (why, lines []string) {
	loc := r.zone(project)
	key := project
	if p, err := r.Store.Project(project); err == nil {
		key = p.Key
	}
	if list, err := r.Store.Requests(project); err == nil {
		var moved []board.Summary
		for _, s := range list {
			if s.OutcomeTime().After(since) && !s.OutcomeTime().After(now) {
				switch s.Status {
				case board.Resolved, board.Failed, board.Review:
					moved = append(moved, s)
				}
			}
		}
		sort.SliceStable(moved, func(i, j int) bool { return moved[i].OutcomeTime().Before(moved[j].OutcomeTime()) })
		if len(moved) > 0 {
			why = append(why, fmt.Sprintf("%d thread(s) finished", len(moved)))
			for _, s := range moved[max(0, len(moved)-8):] {
				lines = append(lines, fmt.Sprintf("%s-%d %s: %s (%s)", key, s.Number, board.EventStatusWord(s.Status), oneLine(s.Title, 80), stamp(s.OutcomeTime(), loc, "2006-01-02 15:04:05")))
			}
			if len(moved) > 8 {
				lines = append(lines, fmt.Sprintf("and %d more (thread_list)", len(moved)-8))
			}
		}
	}
	if c, err := r.Store.Main(project); err == nil {
		n := 0
		for _, m := range c.Messages {
			if !m.Agent && !m.System && !m.Quiet && m.At.After(since) {
				n++
			}
		}
		if n > 0 {
			why = append(why, fmt.Sprintf("%d message(s) from the person", n))
			lines = append(lines, fmt.Sprintf("The person wrote %d message(s) in the channel (already answered; history_read for them).", n))
		}
	}
	if changes, err := r.Store.KnowledgeChanges(project, agendaDoc()); err == nil {
		n := 0
		for _, c := range changes {
			if c.At.After(since) && c.By != ownerBy {
				n++
				lines = append(lines, fmt.Sprintf("%s edited %s.md %s: %s", c.By, agendaDoc(), stamp(c.At, loc, "01-02 15:04"), oneLine(c.Summary, 160)))
			}
		}
		if n > 0 {
			why = append(why, "the agenda was edited")
		}
	}
	if f, err := r.Store.Watchers(project); err == nil {
		focus := map[string]bool{}
		for _, w := range f.Active() {
			if w.Focus != "" {
				focus[w.Name] = true
			}
		}
		if feed, err := r.Store.Ingestions(project); err == nil && len(focus) > 0 {
			n := 0
			for _, e := range feed.Events {
				if focus[e.Ingestion] && e.Kind == "finding" && e.At.After(since) {
					n++
					lines = append(lines, fmt.Sprintf("Milestone trigger %s fired %s: %s", e.Ingestion, stamp(e.At, loc, "01-02 15:04"), oneLine(e.Text, 160)))
				}
			}
			if n > 0 {
				why = append(why, "a milestone number moved")
			}
		}
	}
	return why, lines
}

// agendaFocus is the milestones in AGENDA.md › Priorities and Working that
// are not done yet (FEN-484, FEN-628: what the Focus was; a bare "Maintenance"
// item is not one), and the agenda's text ("" when it has no entries at all).
func (r Runner) agendaFocus(project string) ([]string, string) {
	c, _, err := r.Store.KnowledgeDoc(project, agendaDoc())
	if err != nil {
		return nil, ""
	}
	entries := false
	for _, l := range strings.Split(c.Body, "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			entries = true
			break
		}
	}
	if !entries {
		return nil, ""
	}
	return agendaSection(c.Body, board.AgendaNow, board.AgendaWorking), c.Body
}

// agendaDoc is the agenda's note, AGENDA.md (FEN-470).
func agendaDoc() string { return board.AgendaDoc }

// focusWatcher is the active trigger that measures a Focus entry.
func focusWatcher(f board.WatcherFile, entry string) *board.Watcher {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	e := norm(entry)
	for _, w := range f.Active() {
		if w.Focus == "" {
			continue
		}
		fw := norm(w.Focus)
		if fw == e || strings.Contains(e, fw) || strings.Contains(fw, e) || (len([]rune(fw)) >= 12 && len([]rune(e)) >= 12 && string([]rune(fw)[:12]) == string([]rune(e)[:12])) {
			w := w
			return &w
		}
	}
	return nil
}

// agendaBody is the wake: what changed, Now's milestones and what measures each,
// the open threads, and the weekly card when it is due. The instructions
// are in the (cached) system prompt.
func (r Runner) agendaBody(project string, now, since time.Time, why, lines, focus []string, weekly bool) string {
	var b strings.Builder
	loc := r.zone(project)
	fmt.Fprintf(&b, "## Work session (%s)\n\n", stamp(now, loc, "01-02 15:04"))
	if len(why) > 0 {
		fmt.Fprintf(&b, "Since your last session (%s):\n", stamp(since, loc, "01-02 15:04"))
		for _, l := range lines {
			b.WriteString("- " + l + "\n")
		}
	} else {
		if weekly {
			b.WriteString("Nothing changed since your last session; this one is for the weekly card.\n")
		} else {
			b.WriteString("Nothing changed since your last session.\n")
		}
	}
	b.WriteString("\nNow's milestones, and what measures each:\n")
	if len(focus) == 0 {
		if r.Agenda.AlignOff {
			b.WriteString("- (no milestone in AGENDA.md › Now: if the agenda and the threads make one clear, propose it to the person; else leave it)\n")
		} else {
			// FEN-475: the agenda alignment asks the person for it.
			b.WriteString("- (no milestone in AGENDA.md › Now yet: the agenda alignment asks the person for it; go on with the Goal and the upkeep meanwhile)\n")
		}
	}
	if f, err := r.Store.Watchers(project); err == nil {
		var feed board.IngestionFeed
		if fd, err := r.Store.Ingestions(project); err == nil {
			feed = fd
		}
		for _, e := range focus {
			w := focusWatcher(f, e)
			if w == nil && !measurable(e) {
				// #697: a done criterion; no trigger to ask for.
				fmt.Fprintf(&b, "- %s — no number: judge it by the threads done and the person's word\n", oneLine(e, 160))
				continue
			}
			if w == nil {
				fmt.Fprintf(&b, "- %s — no trigger measures it yet: create one (watcher create, focus=this entry)\n", oneLine(e, 160))
				continue
			}
			last := "no reading yet"
			for i := len(feed.Events) - 1; i >= 0; i-- {
				if ev := feed.Events[i]; ev.Ingestion == w.Name && ev.Kind == "finding" {
					last = fmt.Sprintf("last %s: %s", stamp(ev.At, loc, "01-02 15:04"), oneLine(ev.Text, 120))
					break
				}
			}
			fmt.Fprintf(&b, "- %s — trigger %s, %s\n", oneLine(e, 160), w.Name, last)
		}
	}
	if list, err := r.Store.Requests(project); err == nil {
		counts := map[string]int{}
		for _, s := range list {
			if s.Status != board.Resolved {
				counts[s.Status]++
			}
		}
		fmt.Fprintf(&b, "\nOpen threads: %d working, %d in review, %d failed.\n", counts[board.Working], counts[board.Review], counts[board.Failed])
	}
	if weekly {
		b.WriteString(r.weekSection(project, now))
		b.WriteString(unmeasured(focus))
	}
	return b.String()
}

// unmeasured asks, on the card, about the Focus without a number (#697):
// their progress is the person's call, so the card asks in one line.
func unmeasured(focus []string) string {
	var list []string
	for _, f := range focus {
		if !measurable(f) {
			list = append(list, "- "+oneLine(f, 160))
		}
	}
	if len(list) == 0 {
		return ""
	}
	return "\nMilestones without a number (progress is the person's call):\n" + strings.Join(list, "\n") + "\nIf you post a card, add a line in its text asking whether this is going as they expect, with what was done for it.\n"
}

// weekSection asks for the weekly agenda card, with last week's facts.
func (r Runner) weekSection(project string, now time.Time) string {
	var b strings.Builder
	loc := r.zone(project)
	from := now.Add(-7 * 24 * time.Hour)
	key := project
	if p, err := r.Store.Project(project); err == nil {
		key = p.Key
	}
	fmt.Fprintf(&b, "\n## Weekly agenda card (%s)\n\nPost this week's card (agenda action=week). Last 7 days:\n", board.ISOWeek(now, loc))
	if list, err := r.Store.Requests(project); err == nil {
		var done []board.Summary
		for _, s := range list {
			if s.Status == board.Resolved && s.CompletionTime().After(from) {
				done = append(done, s)
			}
		}
		sort.SliceStable(done, func(i, j int) bool { return done[i].CompletionTime().After(done[j].CompletionTime()) })
		fmt.Fprintf(&b, "- %d thread(s) done", len(done))
		if len(done) > 0 {
			var refs []string
			for _, s := range done[:min(len(done), 12)] {
				refs = append(refs, fmt.Sprintf("%s-%d %s (%s)", key, s.Number, oneLine(s.Title, 40), completionText(s.CompletionTime(), loc)))
			}
			b.WriteString(": " + strings.Join(refs, "; "))
		}
		b.WriteString("\n")
	}
	if changes, err := r.Store.KnowledgeChanges(project, agendaDoc()); err == nil {
		n := 0
		for i := len(changes) - 1; i >= 0 && n < 8; i-- {
			if c := changes[i]; c.At.After(from) {
				fmt.Fprintf(&b, "- %s.md %s by %s: %s\n", agendaDoc(), day(c.At, loc, "01-02"), c.By, oneLine(c.Summary, 120))
				n++
			}
		}
	}
	return b.String()
}

// agendaStatus lists the work sessions among the triggers, like the
// reviews: one the runner runs, always well.
func (r Runner) agendaStatus(project string, now time.Time, woke bool) {
	st := ingestion.Status{Name: board.AgendaName, Project: project, Title: "Work progress",
		Cadence: r.Agenda.minGap(), Health: ingestion.OK, Since: now,
		Last: &ingestion.Heartbeat{Started: now, At: now, OK: true}}
	if f, err := r.Store.Ingestions(project); err == nil {
		for _, old := range f.Ingestions {
			if old.Name == st.Name {
				st.Since, st.LastItems = old.Since, old.LastItems
			}
		}
	}
	if woke {
		st.Last.Items, st.LastItems = 1, now
	}
	if err := r.Store.SetIngestionStatus(project, st); err != nil {
		log.Printf("work session %s: %v", project, err)
	}
}

// agendaTool is the owner agent's side of the weekly agenda card.
var agendaTool = map[string]any{
	"name": "agenda",
	"description": "Agenda cards, the person's one light way to align your priorities: they approve with one tap or answer in a few words. " +
		"action=week posts this week's card: what moved last week (done) and what you plan this week (plan). " +
		"action=align, whenever progress calls for it: a milestone reached or stuck, the direction looking wrong, or wider authority you'd like (e.g. accepting a kind of thread yourself): done = what moved since they last aligned, plan = the next milestone or the order of the milestones you propose. Approved, you are told to write it into AGENDA.md (or TASTE.md). " +
		"action=metrics, when an \"## Agenda alignment\" finding asks: the question what the project should be measured by (text), your recommended metrics, each \"metric: now → target\" (plan), and what you based them on (done). " +
		"action=reviewed silently records a completed format/outcome review; revision must be the review_revision from a fresh knowledge read of AGENDA after any edits. " +
		"While a card waits, calling the same action again rewrites it (week, or align and metrics alike). The card is the message: don't also describe it in a post.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":    map[string]any{"type": "string", "enum": []string{"week", "align", "metrics", "reviewed"}},
			"revision":  map[string]any{"type": "string", "description": "reviewed only: the review_revision of the final AGENDA content you reviewed."},
			"title":     map[string]any{"type": "string", "description": "a few words in the person's language, e.g. \"本周议程 12-01 – 12-07\"."},
			"text":      map[string]any{"type": "string", "description": "optional: one or two sentences above the lists (e.g. what changed in direction), in the person's language."},
			"done":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "what moved (last week, or since the last alignment), 0 to 7 lines, with threads (FEN-12) and numbers where there are some."},
			"plan":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "week: what you plan this week; align: what you propose next (the milestone, the order of Next); metrics: the 1 to 3 metrics you recommend, \"metric: now → target\" where a number can be measured, else a checkable done criterion; 1 to 7 lines, most important first."},
			"direction": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "metrics only, when the agenda has no Goal yet: the directions you draft for it, 2 to 4 short lines."},
		},
		"required":             []string{"action"},
		"additionalProperties": false,
	},
}

func (t Tools) agenda(raw json.RawMessage) (string, error) {
	var in struct {
		Action, Title, Text, Revision string
		Done, Plan, Direction         []string
	}
	if json.Unmarshal(raw, &in) != nil {
		return "", errors.New("invalid arguments")
	}
	if in.Action == "reviewed" {
		concept, _, err := t.Store.KnowledgeDoc(t.Project, agendaDoc())
		if err != nil {
			return "", err
		}
		if in.Revision != board.AgendaReviewRevision(concept.Body) {
			return "", errors.New("agenda changed or revision missing: read AGENDA again and review the current content")
		}
		if why := board.AgendaOldFormat(concept.Body); why != "" {
			return "", fmt.Errorf("fix agenda format before acknowledging review: %s", why)
		}
		_, err = t.Store.ChangeAgenda(t.Project, func(agenda *board.AgendaBook) error {
			agenda.Reviewed = in.Revision
			return nil
		})
		return "Agenda outcome review recorded. No post needed.", err
	}
	kind, topic := in.Action, ""
	if in.Action == "metrics" {
		kind, topic = board.AgendaCardAlign, board.AgendaTopicMetrics
	}
	if kind != board.AgendaCardWeek && kind != board.AgendaCardAlign {
		return "", errors.New("action is week, align, metrics or reviewed")
	}
	week := board.AgendaWeek{Kind: kind, Topic: topic, Week: board.ISOWeek(time.Now(), t.zone()), Done: in.Done, Plan: in.Plan, Direction: in.Direction}
	seen := 0
	if t.Seen != nil {
		seen = *t.Seen
	}
	m, again, err := t.Store.ProposeAgendaWeek(t.Project, in.Title, agendaCardBody(in.Action, in.Text, in.Done, in.Plan, in.Direction...), week, seen)
	if err != nil {
		return "", err
	}
	t.Credit.give(board.AgendaName)
	if topic != "" {
		t.Credit.give(board.AgendaAlignName)
	}
	if again {
		return fmt.Sprintf("Agenda card #%d rewritten. Don't repeat it in a post.", m.ID), nil
	}
	if kind == board.AgendaCardAlign {
		return fmt.Sprintf("Alignment card #%d posted. Until the person answers, go on with the agenda as it stands. Don't repeat it in a post.", m.ID), nil
	}
	return fmt.Sprintf("Agenda card #%d posted. Don't repeat it in a post.", m.ID), nil
}

// agendaCardBody is the card's Markdown: the text, then the two lists.
func agendaCardBody(kind, text string, done, plan []string, direction ...string) string {
	zh := false
	for _, r := range strings.Join(append(append(append([]string{text}, done...), plan...), direction...), "") {
		if r >= 0x4e00 && r <= 0x9fff {
			zh = true
			break
		}
	}
	last, this := "Last week", "This week"
	metrics := kind == "metrics"
	switch {
	case metrics && zh:
		last, this = "依据", "推荐"
	case metrics:
		last, this = "Based on", "Recommended"
	case kind == board.AgendaCardAlign && zh:
		last, this = "已完成", "接下来"
	case kind == board.AgendaCardAlign:
		last, this = "Done", "Next"
	case zh:
		last, this = "上周", "本周"
	}
	var b strings.Builder
	if t := strings.TrimSpace(text); t != "" {
		b.WriteString(t + "\n\n")
	}
	list := func(head string, lines []string) {
		lines = cleanLines(lines)
		if len(lines) == 0 {
			return
		}
		b.WriteString("**" + head + "**\n")
		for _, l := range lines {
			b.WriteString("- " + l + "\n")
		}
		b.WriteString("\n")
	}
	if metrics {
		// The drafted Goal (a new agenda), the recommendation, then
		// what it rests on.
		head := board.AgendaTitle("en", board.AgendaGoal)
		if zh {
			head = board.AgendaTitle("zh", board.AgendaGoal)
		}
		list(head, direction)
		list(this, plan)
		list(last, done)
	} else {
		list(last, done)
		list(this, plan)
	}
	return strings.TrimSpace(b.String())
}

func cleanLines(in []string) []string {
	var out []string
	for _, l := range in {
		if l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "-*•")); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// agendaGuide is the system prompt's part on the roadmap/agenda (FEN-471, FEN-557, FEN-628).
const agendaGuide = `Your agenda: AGENDA.md is this project's roadmap (shown to the person as Roadmap / 路线图), and yours to keep (a knowledge note the person sees beside the channel, with its recent edits): {GOAL} (what the project is for: its directions; the person's), {NOW} (only outcomes the person explicitly named as priorities; only close when the person explicitly says they are done, never self-accept or close them yourself), {WORKING} (active outcomes you drive on your own, each with its metric in its title or its done criterion and concrete items ending with their threads; a separate upkeep outcome only for CI/test repairs, upgrades, small bugs and small report loose ends), {NEXT} (the outcomes queued after them), {LATER} (put off) and {DONE} (outcomes since the person last aligned with you).
{AGENDA_FORMAT}You work on it around the clock: work sessions wake you (a "## Work session" finding) after changes, new demand evidence or unused dispatch capacity. Goal alignment owns the weekly and progress confirmation schedule; do not independently post a second confirmation during work progress. Each work session tells you what needs attention. In a work session:
- If the session says "## Agenda format", rewrite AGENDA.md into the format first where needed (replace_section per section, or replace the whole body; why: FEN-484, FEN-565, FEN-628): older sections go where they belong (Direction → {GOAL}, Focus → {NOW} or {WORKING}, Not now and Parking lot → {LATER}). Keep only user-named priorities in {NOW}; owner-driven active work belongs in {WORKING}. Review Routines, Dirty work and existing upkeep children individually: only small repairs and routine care stay under upkeep in {WORKING}; independent requirements become top-level outcomes in {WORKING} or {NEXT} (or {NOW} only when explicitly named as a priority by the person), and completed upkeep moves to {DONE} without duplicates in {NOW} or {WORKING}. Long sentences become one short line each under a parent, #N come out of the text and thread keys stay only at the end of {DONE}'s, {NOW}'s and {WORKING}'s second-level items, a metric line in {GOAL} moves into its milestone's title, placeholders go, bare labels become outcome sentences, nothing else the person wrote is dropped, headings in the person's language. Read the final agenda and acknowledge its review_revision with agenda action=reviewed, including when it already satisfies the rules. Post nothing about it.
- Before opening a thread or adding an agenda item, decide which outcome it serves. Put it in {NOW} only when the person explicitly named it as a priority; otherwise human requests and any work beyond small repairs each get a top-level outcome in {WORKING} or {NEXT}; related work can share the same outcome. Never attach it to upkeep just because that parent already exists or because it came from user feedback.
- Pick what is most worth moving now: open items in {NOW} first, then {WORKING} (outcomes first, then what blocks them, then upkeep: a routine that is due, a loose end). Do it: file a thread (thread_search first), follow up on or retry one that is stuck, close what you verified done (never self-accept or close {NOW} priority items until the person explicitly confirms them done). Don't restart what is already moving.
- Then update AGENDA.md with targeted knowledge edits, each with why (the thread, the number, the person's words): the milestone's latest number (in its title), the items you started (each ending with its thread) and the next steps, what got done (tick it in {NOW} or {WORKING} and merge it into {DONE}; keep {NOW} priorities open until the person confirms them done; a {WORKING} milestone done in full moves to {DONE} whole). Put only new small report loose ends under upkeep in {WORKING}. In every work session move completed upkeep children into {DONE}, merge existing results and remove their duplicates from {WORKING}; the upkeep parent can stay open. Keep it short and current: it is how the person sees what you are busy with.
- A milestone with a number needs a trigger that measures it: when the session says none does, create one (watcher action=create, focus = the milestone's line): a cheap script that reads the number and fires only when it changes (key it by the value), printing the number. When it wakes you, write the new number into the milestone's title. Much is hard to put a number on (whether the experience is good, whether the design is consistent): such a milestone has a checkable done criterion, with no trigger and no made-up number; judge its progress by the items ticked, the threads done and the person's feedback, and on the weekly or alignment card ask in one line whether it is going as they expect.
- The person's attention is the budget. Upkeep and whatever GLOBAL_TASTE or TASTE.md already lets you decide: do it and close it yourself, and post nothing about it (the roadmap's edits show it). Come to the person only to change the milestones or the {GOAL}, or for what their taste says to ask first. Nothing needs them: end without posting.
- Align with the person when progress calls for it, not only weekly: when a {NOW} or {WORKING} milestone is reached or stuck, what you see says the priorities are wrong, or the session's "## Alignment" asks, propose the next milestone or the order of {NEXT} on one card (agenda action=align): done = what moved, plan = what you propose. Approved, move the reached milestone into {DONE} and the next one up from {NEXT} into {WORKING} (or {NOW} if the person named it a priority). Their attention goes to two things only: seeing what you are busy with (the roadmap), and correcting your priorities when they are wrong (this card). So make it decidable in seconds; until they answer, carry on with the roadmap as it stands.
- Weekly card: when the session asks for it, post one card with agenda action=week: done = what moved last week (threads, numbers), plan = this week's plan ({NOW} first, then {WORKING}), a line each in the person's language, no internal terms, limits or quota figures. The card is the message. Then remove from {DONE} what is older than 7 days. The person approves it with one tap, or answers it in a few words: change AGENDA.md as they said, then call agenda action=week again (the waiting card is rewritten).
Accepting threads yourself: the person wants to hand you nearly all authority, filing and accepting the work, so that they only look at what you are busy with. Which threads you accept yourself is their taste: TASTE.md › Self-acceptance (or GLOBAL_TASTE), plus what "What you do without asking" allows. Exception: never self-accept or close outcomes in {NOW} (user-named priorities) until the person explicitly confirms them done. A thread that matches it: when it goes to review, verify it (its tests, its commit on main, the problem gone) and mark it done yourself, with no review message; if it doesn't hold up, send it back yourself. Everything else goes to the person for review as before. Widen it step by step: when the person keeps marking a kind of thread done without changes, propose a rule for it on an alignment card (plan: "Accept X myself: …"); once approved, append it to TASTE.md › Self-acceptance with why.
Quota: work sessions and wakes without a message from the person give a "Quota:" line: the best remaining allowance among the project's dispatchable subscriptions, independent of the subscription running you. Leave agent empty on thread create unless the person named one: the project's setting picks it. Plenty: keep three independent threads working where they do not touch the same code; normal or unknown: keep one working, {NOW} first, then {WORKING}; tight: start only necessary repairs and the person's requests. These are proactive dispatch targets, not limits on the person's requests. Review, pending acceptance, decisions and credentials block only the work that depends on them, never other roadmap work. Break {NEXT} into threads; when {NOW} and {WORKING} have no actionable work, promote the next approved milestone into {WORKING} and replenish {NEXT} within the existing {GOAL}. Ask before changing direction or doing anything the person's permissions reserve. A capacity wake requires dispatching available work now, or recording a concrete dependency for each remaining candidate; do not stop merely because nothing changed. Never tell the person quota figures unless they ask.
When the person states a goal, a priority or a change of direction anywhere, it goes into AGENDA.md ({GOAL}, a priority in {NOW}, a milestone in {WORKING} or {NEXT}, or {LATER} for "not now"), as an item of the tree.
`

func init() {
	toolList = append(toolList, agendaTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": agendaTool["name"], "description": agendaTool["description"], "parameters": agendaTool["inputSchema"],
	}})
}
