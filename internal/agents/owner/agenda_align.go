package owner

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// Agenda alignment (FEN-475, #673, #677): a built-in trigger every project
// has, beside the work sessions (agenda.go). The work sessions move the
// agenda forward; this one makes sure the agenda says what is worth moving.
// When AGENDA.md is empty, has no Focus, says little about the Direction,
// or the person has not confirmed it for long, it
// wakes the owner agent to ask the person what the project should be
// measured by (its north-star metrics), with the agent's own recommendation
// (1 to 3: a number now and a target where one can be measured cheaply, else
// a checkable done criterion or milestone; #697) on one light card
// they approve with a tap or answer in a few words.
//
// The cheap pass is code: it reads AGENDA.md and the agenda's state, no
// model. It asks as soon as a gap shows (a new project's empty agenda is
// asked about on the first tick), and never twice while the person hasn't
// answered:
//   - while an alignment card waits, nothing new is asked until the back-off
//     below has passed since it was posted;
//   - unanswered, the next ask comes after 1 day, then 3 days, then once a
//     week. Basis: on the project's channel (2026-11-30 to 12-01, 196 agent
//     posts the person answered) they answer in a median 1 minute, p95 10
//     minutes; their longest silence was 7.1 h, overnight. A card still
//     unanswered after a day was seen and passed over, so asking sooner is
//     noise; each further ask waits longer;
//   - ignored (FEN-477's Ignore on the card): "not now", the next ask
//     waits the longest, a week;
//   - answered (any agenda card), the count starts over, and if the gap is
//     still there a day later (the agent had time to write the answer in),
//     it asks once more.
// A Focus the person has not confirmed (answered a card, or edited the
// agenda) for two weeks counts as a gap: that is two weekly cards gone by.

// Agenda alignment's numbers.
const (
	// directionThin: fewer Goal entries than this and the agenda says
	// too little about what the project is for (two or three, FEN-484).
	directionThin = 2
	// agendaStale: the person last confirmed the Focus this long ago.
	agendaStale = 14 * 24 * time.Hour
	// alignFirstLook: the first ask waits this long after a gap is first
	// seen. A new project's first minutes are when the person files its
	// first requests, which give the recommendation something to start
	// from; and a restart doesn't wake every project at once.
	alignFirstLook = 10 * time.Minute
	// alignTightRecheck: while the quota is tight, how often to look again.
	alignTightRecheck = 30 * time.Minute
	// alignRecheck: with nothing to ask, the agenda is read again after
	// this (it changes at most a few times a day).
	alignRecheck = time.Hour
	// onboardWindow: only projects created within this window get the
	// automatic onboarding greeting and multi-select form (FEN-727), so
	// existing older empty projects are not disturbed on deploy.
	onboardWindow = 24 * time.Hour
)

// askBackoff is the wait before asking again, by how many asks in a row
// went unanswered; the last one repeats.
var askBackoff = []time.Duration{24 * time.Hour, 3 * 24 * time.Hour, 7 * 24 * time.Hour}

func backoff(tries int) time.Duration {
	if tries < 1 {
		tries = 1
	}
	return askBackoff[min(tries, len(askBackoff))-1]
}

// agendaGap is one thing the agenda lacks; metric says whether it calls for
// asking the project's metrics (else only for confirming the Focus), setup
// whether the agenda has no Direction at all, so the agent drafts one.
type agendaGap struct {
	why    string
	metric bool
	setup  bool
}

// agendaGaps is what the agenda lacks, read in code.
func (r Runner) agendaGaps(project string, a board.AgendaBook, now time.Time) []agendaGap {
	focus, text := r.agendaFocus(project)
	if text == "" {
		return []agendaGap{{"the agenda is empty", true, true}}
	}
	var gaps []agendaGap
	switch n := len(agendaSection(text, board.AgendaGoal)); {
	case n == 0:
		gaps = append(gaps, agendaGap{"no Goal", true, true})
	case n < directionThin:
		gaps = append(gaps, agendaGap{fmt.Sprintf("Goal thin (%d entries)", n), true, false})
	}
	if len(focus) == 0 {
		return append(gaps, agendaGap{"no milestone in Now", true, false})
	}
	// A Focus without a number is fine (#697): much is hard to put a
	// number on; it is a done criterion, judged by threads and the person.
	if at := r.confirmed(project, a); !at.IsZero() && now.Sub(at) >= agendaStale {
		gaps = append(gaps, agendaGap{"milestones not confirmed by the person since " + stamp(at, r.zone(project), "01-02"), false, false})
	}
	return gaps
}

// confirmed is when the person last confirmed the agenda: answered an
// agenda card or edited it themselves; failing both, when it was first
// written (zero: unknown).
func (r Runner) confirmed(project string, a board.AgendaBook) time.Time {
	at := a.Aligned
	changes, err := r.Store.KnowledgeChanges(project, agendaDoc())
	if err != nil {
		return at
	}
	for _, c := range changes {
		if c.By != ownerBy && c.At.After(at) {
			at = c.At
		}
	}
	if at.IsZero() && len(changes) > 0 {
		at = changes[0].At
		for _, c := range changes {
			if c.At.Before(at) {
				at = c.At
			}
		}
	}
	return at
}

// measurable reports whether a Focus entry carries a number (a measure to
// read and a target), as opposed to a done criterion or milestone judged by
// the threads done and the person's word (#697).
func measurable(focus string) bool { return strings.ContainsFunc(focus, unicode.IsDigit) }

// agendaSection is the open top-level entries of AGENDA.md's sections
// with one of the roles (board.AgendaGoal, AgendaNow, ...; FEN-484), their
// checkboxes cut off. Ticked items, a bare "Maintenance" item and an older
// agenda's Routines and Dirty work are not entries.
func agendaSection(body string, roles ...string) []string {
	var out []string
	in, level := false, 0
	for _, l := range strings.Split(body, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") {
			n := len(t) - len(strings.TrimLeft(t, "#"))
			head := strings.TrimSpace(t[n:])
			if in && n <= level {
				in = false
			}
			if role, _ := board.AgendaRole(head); slices.Contains(roles, role) && !board.AgendaUpkeepHeading(head) {
				in, level = true, n
			}
			continue
		}
		if !in || t == "" || strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t") {
			continue
		}
		text, _, done, _ := board.AgendaItem(t)
		if done || text == "" || board.IsAgendaMaintenance(text) {
			continue
		}
		out = append(out, text)
	}
	return out
}

// pendingAlign is the alignment card waiting for the person: its id and
// when it was posted (0: none).
func (r Runner) pendingAlign(project string, a board.AgendaBook) (int, time.Time) {
	if a.Align == 0 {
		return 0, time.Time{}
	}
	c, err := r.Store.Main(project)
	if err != nil {
		return 0, time.Time{}
	}
	for _, m := range c.Messages {
		if m.ID == a.Align && m.Proposal != nil && m.Proposal.State == board.ProposalPending {
			return m.ID, m.At
		}
	}
	return 0, time.Time{}
}

// alignIfDue runs a project's agenda alignment when it is due and returns
// when to look again.
func (r Runner) alignIfDue(project string, now time.Time) (time.Time, error) {
	if r.Agenda.Off || r.Agenda.AlignOff {
		return time.Time{}, nil
	}
	b, err := r.Store.WatcherBook(project)
	if err != nil {
		return now.Add(time.Minute), err
	}
	var a board.AgendaBook
	if b.Agenda != nil {
		a = *b.Agenda
	}
	if done, next, err := r.onboardIfDue(project, a, now); done {
		return next, err
	}
	gaps := r.agendaGaps(project, a, now)
	focus, _ := r.agendaFocus(project)
	week := board.ISOWeek(now, r.zone(project))
	weekly := a.Week != week && a.Asked != week && r.hasActivity(project)
	progress := r.alignSection(project, a, focus, now)
	periodic := len(gaps) == 0
	if periodic {
		if weekly {
			gaps = append(gaps, agendaGap{why: "weekly goal confirmation"})
		} else if progress != "" {
			gaps = append(gaps, agendaGap{why: "milestone progress"})
		}
	}
	if len(gaps) == 0 {
		r.alignStatus(project, now, false)
		return now.Add(alignRecheck), nil
	}
	// When: as soon as a gap shows; after an unanswered ask, by the back-off;
	// after an answer, a day later.
	tries := 0
	due := now
	if a.Ask == nil {
		if a.AlignSeen.IsZero() {
			if _, err := r.Store.ChangeAgenda(project, func(x *board.AgendaBook) error {
				x.AlignSeen = now
				return nil
			}); err != nil {
				return now.Add(time.Minute), err
			}
			a.AlignSeen = now
		}
		due = a.AlignSeen.Add(alignFirstLook)
	}
	if ask := a.Ask; ask != nil {
		if !ask.Ignored.IsZero() && !ask.Ignored.Before(ask.At) {
			// FEN-477: ignored, not answered: not now; the longest wait.
			tries = len(askBackoff)
			due = ask.Ignored.Add(backoff(tries))
		} else if a.Aligned.Before(ask.At) {
			tries = ask.Tries
			due = ask.At.Add(backoff(tries))
		} else {
			due = a.Aligned.Add(askBackoff[0])
		}
	}
	card, posted := r.pendingAlign(project, a)
	if card > 0 {
		// A card waits: another ask only once it has waited as long.
		if d := posted.Add(backoff(max(tries, 1))); d.After(due) {
			due = d
		}
	}
	if now.Before(due) {
		r.alignStatus(project, now, false)
		return due, nil
	}
	if r.quota().Level(now) == QuotaTight {
		// Only what the person asks for, and events.
		return now.Add(alignTightRecheck), nil
	}
	if card > 0 {
		// The waiting card went unanswered: the new ask is posted anew
		// (rewriting it in place would not show the person anything new).
		r.Store.SupersedeAgendaCard(project, card)
	}
	why := make([]string, len(gaps))
	for i, g := range gaps {
		why[i] = g.why
	}
	if _, err := r.Store.ChangeAgenda(project, func(x *board.AgendaBook) error {
		x.Ask = &board.AgendaAsk{At: now, Gaps: why, Tries: tries + 1}
		if periodic && weekly {
			x.Asked = week
		}
		if card > 0 && x.Align == card {
			x.Align = 0
		}
		return nil
	}); err != nil {
		return now.Add(time.Minute), err
	}
	body := r.alignBody(project, now, gaps, a, tries, card, posted)
	if periodic {
		body = "## Agenda alignment\n\n"
		if weekly {
			body += r.weekSection(project, now) + unmeasured(focus)
		} else {
			body += progress
		}
	}
	if _, err := r.Store.WakeOwner(project, board.OwnerWake{Ingestion: board.AgendaAlignName, Kind: "align",
		Finding: "agenda alignment", Count: len(gaps)}, body); err != nil {
		return now.Add(time.Minute), err
	}
	log.Printf("agenda alignment %s: asking (%s; try %d)", project, strings.Join(why, "; "), tries+1)
	r.alignStatus(project, now, true)
	return now.Add(backoff(tries + 1)), nil
}

// alignBody is the wake: what the agenda lacks, what the agent has to
// recommend from (the Direction, the Focus, the recent threads), and the
// ask. The general instructions are in the (cached) system prompt.
func (r Runner) alignBody(project string, now time.Time, gaps []agendaGap, a board.AgendaBook, tries, card int, posted time.Time) string {
	loc := r.zone(project)
	var b strings.Builder
	fmt.Fprintf(&b, "## Agenda alignment (%s)\n\nThe agenda needs the person:\n", stamp(now, loc, "01-02 15:04"))
	metric, setup := false, false
	for _, g := range gaps {
		b.WriteString("- " + g.why + "\n")
		metric, setup = metric || g.metric, setup || g.setup
	}
	if a.Ask != nil && !a.Ask.Ignored.IsZero() && !a.Ask.Ignored.Before(a.Ask.At) {
		fmt.Fprintf(&b, "\nThe person ignored your last card (%s): not now. Ask again only with something new to go on, one metric, shorter.\n", stamp(a.Ask.Ignored, loc, "01-02 15:04"))
	} else if tries > 0 && a.Ask != nil {
		fmt.Fprintf(&b, "\nYou asked %s and the person hasn't answered (%d time(s) in a row)", stamp(a.Ask.At, loc, "01-02 15:04"), tries)
		if card > 0 {
			fmt.Fprintf(&b, "; card #%d, posted %s, is withdrawn", card, stamp(posted, loc, "01-02 15:04"))
		}
		b.WriteString(". Ask again, shorter and easier to say yes to: one metric you are surest of, not a list.\n")
	}
	if setup {
		b.WriteString(r.projectFacts(project))
	}
	_, text := r.agendaFocus(project)
	if dir := agendaSection(text, board.AgendaGoal); len(dir) > 0 {
		b.WriteString("\nGoal:\n")
		for _, d := range dir[:min(len(dir), 12)] {
			b.WriteString("- " + oneLine(d, 200) + "\n")
		}
	}
	if focus := agendaSection(text, board.AgendaNow, board.AgendaWorking); len(focus) > 0 {
		b.WriteString("\nNow:\n")
		for _, f := range focus {
			b.WriteString("- " + oneLine(f, 200) + "\n")
		}
	}
	if list, err := r.Store.Requests(project); err == nil {
		key := project
		if p, err := r.Store.Project(project); err == nil {
			key = p.Key
		}
		from := now.Add(-agendaStale)
		var recent []board.Summary
		open := 0
		for _, s := range list {
			if s.Status != board.Resolved {
				open++
			}
			if s.Updated.After(from) {
				recent = append(recent, s)
			}
		}
		sort.SliceStable(recent, func(i, j int) bool { return recent[i].Updated.After(recent[j].Updated) })
		fmt.Fprintf(&b, "\nThreads in the last 14 days: %d (%d open now)", len(recent), open)
		if len(recent) > 0 {
			var refs []string
			for _, s := range recent[:min(len(recent), 15)] {
				ref := fmt.Sprintf("%s-%d %s", key, s.Number, oneLine(s.Title, 50))
				if s.Status == board.Resolved {
					ref += " (" + completionText(s.CompletionTime(), r.zone(project)) + ")"
				}
				refs = append(refs, ref)
			}
			b.WriteString(": " + strings.Join(refs, "; "))
		}
		b.WriteString("\n")
	}
	switch {
	case setup:
		b.WriteString("\nSet the agenda up with the person. First work out what the project is for from the project, its repository and README above, its threads (thread_list, thread_read) and the channel (history_read). Then post one card with agenda action=metrics: direction = the Goal's directions you draft, 2 to 4 short lines of what the project is for and where it is going; text = one short plain sentence asking which numbers they care about most; plan = 1 to 3 north-star metrics you recommend, the one you'd pick first. Where a number can be measured cheaply (idle CPU, time to accept a thread), write \"metric: now → target\" (now is the number today; 先测 / \"to measure\" when nothing measures it yet). Where it is hard to put a number on (whether the experience is good, whether the design is consistent), don't make one up: write a checkable done criterion or a milestone, e.g. \"the sidebar and cards all match the reference design\"; done = up to 3 lines of what you based it on. If you can't tell what the project is for, say so in text and still recommend what you would measure. Approved, the directions go into AGENDA.md › Goal, the metrics become the titles of milestones in Now and Next, and each one with a number gets a trigger that measures it.\n")
	case metric:
		b.WriteString("\nAsk the person what this project should be measured by: its north-star metrics. Read the Goal, the threads (thread_list, history_read) and the knowledge first, and come with your own recommendation. Post one card with agenda action=metrics: text = the question in one short plain sentence; plan = 1 to 3 metrics, the one you recommend first. Where a number can be measured cheaply (idle CPU, time to accept a thread), write \"metric: now → target\" (now is the number today; 先测 / \"to measure\" when nothing measures it yet). Where it is hard to put a number on (whether the experience is good, whether the design is consistent), don't make one up: write a checkable done criterion or a milestone, e.g. \"the sidebar and cards all match the reference design\"; done = up to 3 lines of what you based them on. Approved, each one becomes a milestone's title in Now or Next; each one with a number gets a trigger that measures it.\n")
	default:
		b.WriteString("\nCheck the milestones with the person: post one card with agenda action=metrics: text = one short line asking whether these still are the numbers to push; plan = the Now milestone and Next as you would keep or change them, \"metric: now → target\" or a done criterion, your change first; for a milestone without a number, say in a line how far it has come by the threads done; done = up to 3 lines of what moved.\n")
	}
	b.WriteString("Plain words: no internal terms, limits or quota figures. The card is the message; post nothing else about it.\n")
	return b.String()
}

// projectFacts is what the project says about itself, for drafting a
// Direction: its name, description and repository, and the start of its
// README when the repository is checked out here.
func (r Runner) projectFacts(project string) string {
	p, err := r.Store.Project(project)
	if err != nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nProject: %s", oneLine(p.Name, 80))
	if d := strings.TrimSpace(p.Description); d != "" {
		b.WriteString(" — " + oneLine(d, 300))
	}
	b.WriteString("\n")
	if p.Repository != "" {
		fmt.Fprintf(&b, "Repository: %s\n", p.Repository)
		if dir := checkout(r.Agenda.repos(), p.Repository); dir != "" {
			for _, name := range []string{"README.md", "README", "readme.md", "README.rst", "README.txt"} {
				if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
					readme := readmeProse(string(raw))
					if rs := []rune(readme); len(rs) > readmeShown {
						readme = string(rs[:readmeShown]) + "\n…"
					}
					fmt.Fprintf(&b, "\n%s (start):\n```\n%s\n```\n", name, readme)
					break
				}
			}
		}
	}
	return b.String()
}

// readmeProse is a README without its badges, images and HTML lines,
// which say nothing about what the project is for.
func readmeProse(raw string) string {
	var keep []string
	for _, l := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "<") || strings.HasPrefix(t, "[![") || strings.HasPrefix(t, "![") || strings.Contains(t, "shields.io") {
			continue
		}
		if t == "" && len(keep) > 0 && keep[len(keep)-1] == "" {
			continue
		}
		keep = append(keep, strings.TrimRight(l, " \t"))
	}
	return strings.TrimSpace(strings.Join(keep, "\n"))
}

// readmeShown: how much of the README a setup wake shows (about 1k tokens;
// a README's first screens say what the project is).
const readmeShown = 3000

// checkout is the shared cloud checkout of a repository ("owner/name",
// "github.com/owner/name" or a URL) under repos, or "".
func checkout(repos, repository string) string {
	rp := strings.TrimSpace(repository)
	rp = strings.TrimSuffix(strings.TrimSuffix(rp, "/"), ".git")
	if i := strings.Index(rp, "://"); i >= 0 {
		rp = rp[i+3:]
	}
	rp = strings.ReplaceAll(strings.TrimPrefix(rp, "git@"), ":", "/")
	parts := strings.Split(rp, "/")
	if repos == "" || len(parts) < 2 {
		return ""
	}
	owner, name := parts[len(parts)-2], parts[len(parts)-1]
	if owner == "" || name == "" || strings.HasPrefix(owner, ".") || strings.HasPrefix(name, ".") {
		return ""
	}
	dir := filepath.Join(repos, owner, name)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	return dir
}

// alignStatus lists the agenda alignment among the triggers.
func (r Runner) alignStatus(project string, now time.Time, woke bool) {
	st := ingestion.Status{Name: board.AgendaAlignName, Project: project, Title: "Goal alignment",
		Cadence: askBackoff[0], Health: ingestion.OK, Since: now,
		Last: &ingestion.Heartbeat{Started: now, At: now, OK: true}}
	if f, err := r.Store.Ingestions(project); err == nil {
		for _, old := range f.Ingestions {
			if old.Name == st.Name {
				st.Since, st.LastItems = old.Since, old.LastItems
				if !woke && old.Last != nil && old.Last.At.After(now.Add(-alignRecheck/2)) {
					return // looked at moments ago: nothing to write
				}
			}
		}
	}
	if woke {
		st.Last.Items, st.LastItems = 1, now
	}
	if err := r.Store.SetIngestionStatus(project, st); err != nil {
		log.Printf("agenda alignment %s: %v", project, err)
	}
}

// agendaEmpty reports whether AGENDA.md has neither Goal nor Now/Working entries.
func (r Runner) agendaEmpty(project string) bool {
	focus, text := r.agendaFocus(project)
	return text == "" || (len(focus) == 0 && len(agendaSection(text, board.AgendaGoal)) == 0)
}

// hasChannelMessages reports whether the channel already has any visible message.
func (r Runner) hasChannelMessages(project string) bool {
	c, err := r.Store.Main(project)
	if err != nil {
		return false
	}
	for _, m := range c.Messages {
		if !m.System && !m.Quiet {
			return true
		}
	}
	return false
}

// onboardIfDue handles brand-new empty projects (FEN-727): instead of asking
// for north-star metrics on an empty project, it sends an immediate onboarding
// wake so the owner agent greets the person and offers a multi-select form of
// concrete work to take on first. While the project stays empty (no activity
// and empty agenda), Roadmap metrics alignment is suppressed.
func (r Runner) onboardIfDue(project string, a board.AgendaBook, now time.Time) (bool, time.Time, error) {
	if r.hasActivity(project) || !r.agendaEmpty(project) {
		return false, time.Time{}, nil
	}
	if a.Onboarded.IsZero() && !r.hasChannelMessages(project) {
		if p, err := r.Store.Project(project); err == nil && !p.Created.IsZero() && now.Sub(p.Created) <= onboardWindow {
			if _, err := r.Store.ChangeAgenda(project, func(x *board.AgendaBook) error {
				x.Onboarded = now
				return nil
			}); err != nil {
				return true, now.Add(time.Minute), err
			}
			body := r.onboardBody(project, p, now)
			if _, err := r.Store.WakeOwner(project, board.OwnerWake{Ingestion: board.AgendaAlignName, Kind: "onboard",
				Finding: "project onboarding", Count: 1}, body); err != nil {
				return true, now.Add(time.Minute), err
			}
			log.Printf("project onboarding %s: started", project)
			r.alignStatus(project, now, true)
			return true, now.Add(alignRecheck), nil
		}
	}
	r.alignStatus(project, now, false)
	return true, now.Add(alignRecheck), nil
}

// personName returns the person's display name for onboarding: the project's
// CreatedBy when recorded, else the latest human author from any project channel.
func (r Runner) personName(p board.Project) string {
	if name := strings.TrimSpace(p.CreatedBy); name != "" {
		return name
	}
	projects, err := r.Store.MainProjects()
	if err != nil {
		return ""
	}
	var best string
	var bestAt time.Time
	for _, id := range projects {
		c, err := r.Store.Main(id)
		if err != nil {
			continue
		}
		for i := len(c.Messages) - 1; i >= 0; i-- {
			m := c.Messages[i]
			if !m.Agent && !m.System && !m.Quiet && strings.TrimSpace(m.Author) != "" {
				if m.At.After(bestAt) {
					best, bestAt = strings.TrimSpace(m.Author), m.At
				}
				break
			}
		}
	}
	return best
}

// personLang returns the person's language for onboarding: the client UI
// language recorded on project creation, else inferred from the project text
// or global TASTE.md, falling back to English.
func (r Runner) personLang(p board.Project) string {
	if lang := strings.TrimSpace(p.Language); lang != "" {
		return lang
	}
	if board.AgendaLang(p.Name, p.Description) == "zh" {
		return "zh-CN"
	}
	if _, raw, err := r.Store.KnowledgeDoc(p.ID, board.GlobalTasteDoc); err == nil && board.AgendaLang(raw) == "zh" {
		return "zh-CN"
	}
	return "en-US"
}

func (r Runner) onboardBody(project string, p board.Project, now time.Time) string {
	loc := r.zone(project)
	var b strings.Builder
	fmt.Fprintf(&b, "## Project onboarding (%s)\n\n", stamp(now, loc, "01-02 15:04"))
	b.WriteString("A new project was just created and its channel is empty.\n")
	if who := r.personName(p); who != "" {
		fmt.Fprintf(&b, "Person: %s\n", oneLine(who, 80))
	}
	lang := r.personLang(p)
	if strings.HasPrefix(strings.ToLower(lang), "zh") {
		fmt.Fprintf(&b, "Language: %s (write the greeting and every form label and option in Simplified Chinese)\n", lang)
	} else if strings.HasPrefix(strings.ToLower(lang), "en") {
		fmt.Fprintf(&b, "Language: %s (write the greeting and every form label and option in English)\n", lang)
	} else {
		fmt.Fprintf(&b, "Language: %s (write the greeting and every form label and option in this language)\n", lang)
	}
	b.WriteString(r.projectFacts(project))
	b.WriteString("\nOnboard the person warmly and lightly (do NOT ask them to write project goals or metrics, and do NOT call agenda):\n")
	b.WriteString("1. Call post (with notify=false) with ONE short friendly greeting sentence introducing yourself by the project name (and greeting the person by name if known), saying they can leave this project's work to you, and that you'd like to quickly see what they want you to help with first.\n")
	b.WriteString("2. Immediately call form with kind=\"form\", question equal to fields[0].label (so the title is not duplicated above the card), and ONE field: id=\"first_tasks\", kind=\"single\", required=true, other=true, label asking what kind of work they most want you to take on first, with 5 concrete options. Picking one option submits immediately; do not ask them to select multiple options or send again.\n")
	b.WriteString("   - If the project name, description, repository or README gives concrete context, tailor the 5 options specifically to this project.\n")
	b.WriteString("   - Otherwise (minimal or generic project info), offer 5 common everyday work options covering: email and chat message triage, calendar and meeting prep, issue and project tracking, code and GitHub work, and docs/research/writing (written naturally in the person's language).\n")
	b.WriteString("3. Use plain user-facing wording with no internal terms (no owner agent, thread, agenda, monitor, ingestion). Include finish last in the tool batch.\n")
	return b.String()
}
