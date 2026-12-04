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
	var lastDigest time.Time
	if b.Demand != nil {
		lastDigest = b.Demand.LastDigest
	}
	activity := r.triggerActivity(project, lastDigest, now)
	digest := len(activity) > 0 && now.Sub(lastDigest) >= digestEvery
	if digest && now.Sub(a.Woke) >= r.Agenda.minGap() && !r.dispatchPending(project) {
		why = append(why, "daily summary")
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
			oldFormat += "review OKR ownership and KR-linked initiatives for this content revision"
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
	if digest {
		body += digestSection(activity, loc)
	}
	if _, err := r.Store.WakeOwner(project, board.OwnerWake{Ingestion: board.AgendaName, Kind: "agenda",
		Finding: "work session", Count: len(why)}, body); err != nil {
		return now.Add(time.Minute), err
	}
	if digest {
		if _, err := r.Store.ChangeDemand(project, func(d *board.DemandBook) error {
			d.LastDigest = now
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
	return "\n## Agenda format\n\nAGENDA.md needs an OKR migration and initiative review (" + why + "). Read it with knowledge action=read. Preserve all legacy Goals as O drafts for human confirmation; do not silently drop them or invent approved targets. Preserve priorities, dependencies, open/deferred work and thread links. Map every initiative, including CI and small bugs, to an approved KR; ask on an alignment card where none fits. Move completed initiatives to Shipped grouped by KR and measurement deltas, removing duplicates. Rewrite as Your agenda says. Read the final AGENDA and call agenda action=reviewed with its review_revision only after actually reviewing it. Then continue the work session.\n"
}

// hasActivity: the project has a thread, a message from the person, or an
// answered form (such as the onboarding form, FEN-727).
func (r Runner) hasActivity(project string) bool {
	if list, err := r.Store.Requests(project); err == nil && len(list) > 0 {
		return true
	}
	if c, err := r.Store.Main(project); err == nil {
		for _, m := range c.Messages {
			if !m.Agent && !m.System && !m.Quiet {
				return true
			}
			if m.Form != nil && m.Form.State == "submitted" {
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
		b.WriteString("\n## Alignment\n\nThe agenda has no approved KRs. Propose O/KR drafts for human confirmation (agenda action=metrics); preserve existing intent and unmatched work.\n")
	case done >= alignAfter:
		fmt.Fprintf(&b, "\n## Alignment\n\n%d threads were done since the person last aligned with you (%s). Check approved KRs: has a measured result moved or stalled? If intervention or reassignment of an initiative is needed, propose it (agenda action=align); otherwise continue approved execution. Do not change O/KR targets without confirmation.\n", done, stamp(since, r.zone(project), "01-02 15:04"))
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
	var focus []string
	objectives, _ := board.AgendaObjectives(strings.Join(agendaOKRLines(c.Body), "\n"))
	for _, objective := range objectives {
		for _, result := range objective.Results {
			if !result.Done {
				focus = append(focus, result.ID+" "+result.Line)
			}
		}
	}
	legacy := true
	for _, line := range strings.Split(c.Body, "\n") {
		if strings.HasPrefix(line, "## ") {
			if role, old := board.AgendaRole(strings.TrimPrefix(line, "## ")); role == board.AgendaNow && !old {
				legacy = false
			}
		}
	}
	if len(objectives) == 0 && legacy {
		focus = agendaSection(c.Body, board.AgendaNow, board.AgendaWorking)
	}
	return focus, c.Body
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
		if key := board.AgendaKRRef(entry); key != "" {
			watcherKey := board.AgendaKRRef(w.Focus)
			if watcherKey == key {
				copy := w
				return &copy
			}
			if watcherKey != "" {
				continue
			}
		}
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
	b.WriteString("\nApproved KRs and their measurement monitors:\n")
	if len(focus) == 0 {
		if r.Agenda.AlignOff {
			b.WriteString("- (no approved KR in AGENDA.md: propose O/KR drafts for human confirmation, preserving existing intent)\n")
		} else {
			// FEN-475: the agenda alignment asks the person for it.
			b.WriteString("- (no approved KR yet: propose O/KR drafts for human confirmation; continue already authorized independent work meanwhile)\n")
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
	"name":        "agenda",
	"description": "OKR alignment cards. week: KR measurement deltas and next week's KR-linked initiatives. align: stalled KR intervention or an initiative without an approved KR. metrics: draft objectives with two or three KRs each, current → target or checkable criteria. cycle: every KR's 0–1 score with evidence and next cycle's O/KR draft for human editing. reviewed: acknowledge the fresh review_revision after a format review. Pending cards are rewritten; do not duplicate them in posts. Human confirmation is required before changing objectives, targets or criteria.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action":   map[string]any{"type": "string", "enum": []string{"week", "align", "metrics", "cycle", "reviewed"}},
			"revision": map[string]any{"type": "string", "description": "reviewed only: the review_revision of the final AGENDA content you reviewed."},
			"title":    map[string]any{"type": "string", "description": "a few words in the person's language, e.g. \"本周议程 12-01 – 12-07\"."},
			"text":     map[string]any{"type": "string", "description": "optional: one or two sentences above the lists (e.g. what changed in direction), in the person's language."},
			"done":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "week: only KR measurement deltas; cycle: every KR's 0–1 score and evidence; metrics: draft evidence."},
			"plan":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "week: next week's KR-linked initiatives; align: a proposed intervention or KR assignment; metrics/cycle: O/KR drafts with two or three KRs per objective. Up to 40 lines for metrics/cycle, otherwise seven."},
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
	if in.Action == "cycle" {
		kind, topic = board.AgendaCardAlign, "cycle"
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
	case kind == "cycle" && zh:
		last, this = "本期 KR 评分", "下期 OKR 草案"
	case kind == "cycle":
		last, this = "KR scores", "Next cycle OKR draft"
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
const agendaGuide = `Your agenda: AGENDA.md is the project's Roadmap. The person owns OKR; you own execution through KR-linked initiatives in Working, Next and Backlog.
{AGENDA_FORMAT}
Work sessions run around the clock after changes or unused capacity. Alignment owns weekly, stalled-KR and cycle-end cards; do not post duplicate confirmations.
- On "## Agenda format", migrate legacy content losslessly as the format rules specify. Preserve existing approved intent, dependencies and thread links. Ask for approval of new O/KR drafts; do not silently turn agent execution tasks into human-approved targets. Read the final agenda and acknowledge its review_revision with agenda action=reviewed after actually reviewing it.
- Before creating a thread, use thread_search and choose the approved KR it serves. Record that [O1·KR1] attribution only on the Roadmap initiative in AGENDA.md—never include OKR/KR labels or terms (such as [O1·KR1], O1·KR1, KR, OKR, or objective) in thread titles, bodies, or follow-ups. Unmatched initiatives require agenda action=align. Maintenance goes under the related KR, never a separate upkeep bucket.
- Execute Working initiatives by their contribution to approved KRs. Follow up or retry stalled threads; never restart work already moving. Update initiative tasks and merge delivered outcomes into Shipped grouped by KR, including measurement deltas, without duplicates. The human alone changes objectives, targets and acceptance criteria or closes KRs.
- Every numeric KR needs a monitor, including a numeric target awaiting its first reading. Retarget an existing relevant monitor to its KR rather than duplicating it; otherwise watcher action=create, focus = the full O·KR identifier and its KR line. Use a cheap measurement and key findings by value. On a finding update only the current value in that KR, preserving target, baseline and units, with evidence in the edit reason. Do not fabricate readings. Qualitative KRs use checkable completion criteria and do not need a numeric monitor.
- Weekly card (agenda action=week): done = KR measurement changes this week, plan = next week's KR-linked initiatives. No thread-by-thread report. Archive Shipped after human alignment and remove entries older than seven days.
- Cycle-end card (agenda action=cycle): score each KR from 0 to 1 with measurement evidence or a checkable completion assessment, and propose next cycle's objectives with two or three KRs each. Default cycle is two weeks. The person can edit the draft before confirmation; do not replace the current OKR until confirmed. Explicit cycle dates take precedence over the default for timing, but the AGENDA heading is always exactly "## OKR" without dates.
- A KR unchanged for two weeks requires agenda action=align: state the unchanged measurement/criterion and propose a specific intervention. Until answered continue approved independent work. A weekly card does not reset the cycle or count as a measurement change.
Accepting threads: verify implementation yourself and close within TASTE authorization. Human-owned objectives/KRs and work explicitly reserved for personal inspection stay for human confirmation. Keep human-review items in one checklist edited in place (replace="review_list").
Quota: use the supplied dispatchable subscription allowance. Plenty: keep three independent threads moving where code does not overlap; normal/unknown: one; tight: necessary repairs and human requests. Leave agent empty unless the person named one. Review, decisions and credentials block only dependent work. Promote approved KR-linked Next initiatives into Working when capacity permits, and replenish Next within approved direction and OKRs. A capacity wake requires dispatching available work or recording a concrete dependency for every remaining candidate. Never expose quota figures unless asked.
`

func init() {
	toolList = append(toolList, agendaTool)
	ownerTools = append(ownerTools, map[string]any{"type": "function", "function": map[string]any{
		"name": agendaTool["name"], "description": agendaTool["description"], "parameters": agendaTool["inputSchema"],
	}})
}
