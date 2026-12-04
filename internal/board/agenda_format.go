package board

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// FEN-484 (#766, #768, #770, #772, #775–#784): every project's agenda, for
// every person, has five sections, Goal / Recently done / Now / Next /
// Later, titled in the person's language (Chinese or English; #790), and
// each is a nested task
// list: a top-level item is a direction or a milestone, the concrete items
// hang under it, "- [ ]" / "- [x]", two spaces per level, one short thing
// per line with its source at the end. Done items are ticked, not deleted.
// Goal (the north-star metric and the directions) and Later are plain
// bullets. Routine care and loose ends hang under one item in Now that
// says what it keeps true. The older sections (Direction, Focus, Routines, Dirty
// work, Not now, Parking lot) are still read, for the migration.
//
// This file is the one place the sections are named.

// Agenda section roles.
const (
	AgendaDone    = "done"
	AgendaGoal    = "goal"
	AgendaNow     = "now"
	AgendaWorking = "working"
	AgendaNext    = "next"
	AgendaLater   = "later"
)

// agendaRoles are the sections in display order (FEN-557, FEN-628).
var agendaRoles = []string{AgendaNow, AgendaWorking, AgendaNext, AgendaLater, AgendaDone}

// agendaRolesFEN484 is the prior section order accepted without forcing a
// rewrite of existing AGENDA.md files (FEN-557, FEN-628).
var agendaRolesFEN484 = []string{AgendaGoal, AgendaDone, AgendaNow, AgendaWorking, AgendaNext, AgendaLater}

// agendaTitles are the sections' titles by language, and the title of
// Working's maintenance parent.
var agendaTitles = map[string]struct {
	sections    []string
	maintenance string
}{
	"en": {[]string{"OKR", "Working", "Next", "Backlog", "Shipped"}, "Maintenance"},
	"zh": {[]string{"OKR", "进行中", "接下来", "暂缓", "已交付"}, "维护"},
}

// agendaCompat maps earlier section titles to their role without marking
// existing AGENDA.md files as legacy (FEN-557, FEN-788).
var agendaCompat = map[string]string{
	"goal":                AgendaGoal,
	"now":                 AgendaNow,
	"现在":                  AgendaNow,
	"next":                AgendaNext,
	"接下来":                 AgendaNext,
	"upcoming milestones": AgendaNext,
	"后续里程碑":               AgendaNext,
	"later":               AgendaLater,
	"deferred":            AgendaLater,
	"以后":                  AgendaLater,
	"recently done":       AgendaDone,
	"最近完成":                AgendaDone,
	"done":                AgendaDone,
}

// agendaLegacy maps the titles of agendas written before FEN-484 (and
// GOAL.md's, FEN-449) to the role they become.
var agendaLegacy = map[string]string{
	"goals": AgendaGoal, "目标": AgendaGoal, "priorities": AgendaNow, "当前优先级": AgendaNow,
	"direction": AgendaGoal, "方向": AgendaGoal, "what the project is for": AgendaGoal,
	"focus": AgendaNow, "重点": AgendaNow, "焦点": AgendaNow, "current priorities": AgendaNow,
	"routines": AgendaWorking, "dirty work": AgendaWorking,
	"not now": AgendaLater, "parking lot": AgendaLater,
}

// AgendaTitles is the agenda's section titles in a language ("zh" or
// "en"; anything else is English), in order.
func AgendaTitles(lang string) []string {
	t, ok := agendaTitles[lang]
	if !ok {
		t = agendaTitles["en"]
	}
	return t.sections
}

// AgendaTitle is a section's title in a language.
func AgendaTitle(lang, role string) string {
	if role == AgendaGoal {
		if lang == "zh" {
			return "目标草案"
		}
		return "Objective drafts"
	}
	for i, r := range agendaRoles {
		if r == role {
			return AgendaTitles(lang)[i]
		}
	}
	return ""
}

// AgendaRole is the role of an agenda section heading: AgendaGoal,
// AgendaNow, AgendaNext, AgendaLater or AgendaDone, in either language
// (including FEN-484 titles), or an older pre-FEN-484 title's role; "" for
// any other heading. legacy reports a pre-FEN-484 title.
func AgendaRole(heading string) (role string, legacy bool) {
	h := strings.ToLower(strings.TrimSpace(heading))
	if h == "okr" || strings.HasPrefix(h, "okr (") || strings.HasPrefix(h, "okr（") {
		return AgendaNow, h != "okr"
	}
	for _, t := range agendaTitles {
		for i, s := range t.sections {
			if h == strings.ToLower(s) {
				return agendaRoles[i], false
			}
		}
	}
	if r, ok := agendaCompat[h]; ok {
		return r, r == AgendaGoal || r == AgendaNow
	}
	if r, ok := agendaLegacy[h]; ok {
		return r, true
	}
	for name, r := range agendaLegacy {
		if strings.Contains(h, name) {
			return r, true
		}
	}
	return "", false
}

// AgendaUpkeepHeading reports whether a heading is an older agenda's
// Routines or Dirty work, which become Now's Maintenance item.
func AgendaUpkeepHeading(heading string) bool {
	h := strings.ToLower(heading)
	return strings.Contains(h, "routines") || strings.Contains(h, "dirty work")
}

// IsAgendaMaintenance reports whether an item's text (its checkbox cut
// off) is the bare "Maintenance" parent agendas had before #786,
// which says nothing on its own: the upkeep item now says what it keeps
// true. It is not a milestone, and it marks an agenda to rewrite.
func IsAgendaMaintenance(item string) bool {
	item = strings.ToLower(strings.TrimSpace(item))
	for _, t := range agendaTitles {
		m := strings.ToLower(t.maintenance)
		if item == m || strings.HasPrefix(item, m+" ") || strings.HasPrefix(item, m+"(") || strings.HasPrefix(item, m+"：") || strings.HasPrefix(item, m+":") {
			return true
		}
	}
	return false
}

// agendaTrailingRefs is the thread keys at the end of an item:
// "… (FEN-483)", "… (FEN-1, FEN-2)" (#790).
var agendaTrailingRefs = regexp.MustCompile(`\s*[(（]((?:[A-Z][A-Z0-9]*-\d+)(?:\s*[,，、]\s*[A-Z][A-Z0-9]*-\d+)*)[)）]\s*$`)

// AgendaThreads is the thread keys an agenda line ends with ("FEN-482").
func AgendaThreads(line string) []string {
	m := agendaTrailingRefs.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return nil
	}
	return regexp.MustCompile(`[A-Z][A-Z0-9]*-\d+`).FindAllString(m[1], -1)
}

// agendaThreadRef is a thread key anywhere in a line; agendaMessageRef a
// message number (#N), which the agenda never carries.
var (
	agendaThreadRef  = regexp.MustCompile(`\b[A-Z][A-Z0-9]+-\d+\b`)
	agendaMessageRef = regexp.MustCompile(`(?:^|[^\w&/])#\d+\b`)
)

// AgendaItem cuts a list line's marker, checkbox and trailing thread keys:
// its text, whether it is a task, and whether it is ticked. ok is false
// for a line that isn't a list item.
func AgendaItem(line string) (text string, task, done, ok bool) {
	t := strings.TrimSpace(agendaTrailingRefs.ReplaceAllString(strings.TrimSpace(line), ""))
	for _, p := range []string{"- ", "* ", "+ "} {
		if rest, found := strings.CutPrefix(t, p); found {
			t, ok = strings.TrimSpace(rest), true
			break
		}
	}
	if !ok {
		return t, false, false, false
	}
	switch {
	case strings.HasPrefix(t, "[ ] ") || t == "[ ]":
		return strings.TrimSpace(t[3:]), true, false, true
	case strings.HasPrefix(t, "[x] ") || strings.HasPrefix(t, "[X] "):
		return strings.TrimSpace(t[3:]), true, true, true
	}
	return t, false, false, true
}

// AgendaText fills the placeholders of prompt text: {GOAL}, {NOW},
// {WORKING}, {NEXT}, {LATER}, {DONE}, {MAINTENANCE} (the English titles; the
// format rules give the Chinese ones), {SECTIONS} ("Goals / Priorities /
// Working / Next / Backlog / Shipped") and {AGENDA_FORMAT}
// (the format rules).
func AgendaText(s string) string {
	en, zh := agendaTitles["en"], agendaTitles["zh"]
	fill := strings.NewReplacer(
		"{GOAL}", AgendaTitle("en", AgendaGoal),
		"{NOW}", AgendaTitle("en", AgendaNow),
		"{WORKING}", AgendaTitle("en", AgendaWorking),
		"{NEXT}", AgendaTitle("en", AgendaNext),
		"{LATER}", AgendaTitle("en", AgendaLater),
		"{DONE}", AgendaTitle("en", AgendaDone),
		"{MAINTENANCE}", en.maintenance,
		"{SECTIONS}", strings.Join(en.sections, " / "),
		"{SECTIONS_ZH}", strings.Join(zh.sections, " / "),
		"{MAINTENANCE_ZH}", zh.maintenance,
	)
	return fill.Replace(strings.ReplaceAll(s, "{AGENDA_FORMAT}", agendaFormat))
}

// AgendaFormat is the rules for writing AGENDA.md, as the prompts give
// them to agents.
func AgendaFormat() string { return AgendaText("{AGENDA_FORMAT}") }

// agendaFormat is the format rules, with placeholders AgendaText fills.
const agendaFormat = `Roadmap is OKR + Initiatives for every project and person. Five sections: {SECTIONS}, localized as {SECTIONS_ZH}. OKR is always first. There is no Goals or Direction section.
- {NOW}: human-owned objectives and key results. The heading is exactly "## OKR", with no dates or cycle label. Each objective: "- [ ] O1 A meaningful outcome", with two or three children: "  - [ ] KR1 Response time: 600 ms → 200 ms (baseline: 1000 ms)". Keep stable O/KR identifiers. Numeric KR lines carry current → target, plus an explicit baseline when known. Without a trustworthy baseline show current/target, not an invented percentage. Qualitative KRs have checkable completion criteria. Only human confirmation authorizes changing objectives, targets, criteria or closing them. Agents discuss proposed changes in ordinary conversation. Monitors may update current measured values with evidence, preserving the approved target and baseline.
- {WORKING}: initiatives the owner agent executes. Every initiative begins with its approved KR label, e.g. "- [ ] [O1·KR1] Reduce cold start latency". Concrete second-level tasks end with thread keys: "  - [ ] Cache downloads (FEN-14)" and are folded by default. Before opening a thread or adding an initiative, decide which approved KR it serves, and keep [O1·KR1] labels strictly on Roadmap initiatives in AGENDA.md—never in thread titles, bodies, or follow-ups. If none fits, ask the person in ordinary conversation; retain unmatched work pending that decision, never invent an approved KR. CI, small bugs and loose ends belong under their related KR; no separate maintenance bucket.
- {NEXT} and {LATER}: queued and deferred initiatives, each with a KR label and no thread keys. Preserve dependencies. Each piece of work appears once.
- {DONE}: outcomes grouped by KR with the change in KR numbers; second-level delivered results may carry thread keys. Move completed initiative work here and remove duplicates from Working. Leave human-owned KRs open until human confirmation. Clear after human alignment; retain at most seven days, with older content preserved in history.
- Top-level initiatives read on their own as outcomes, never area labels. Nested "- [ ]" tasks, two spaces per level, one short item per line. No message numbers (#N). No thread keys in Direction or OKR or at the top level.
- Migration next work session: retain every goal, priority, open/deferred task, dependency and thread link. Represent already approved priorities as objectives without changing meaning; propose any new KR targets or criteria for confirmation before adopting them. Redistribute maintenance under related KRs. Retain unmatched legacy content visibly pending alignment until the person decides; never drop it for format compliance.
Example:
## {NOW}
- [ ] O1 Work finishes reliably
  - [ ] KR1 Human rescues per week: 3 → 1 (baseline: 5)
  - [ ] KR2 Recovery works after a disconnected session
## {WORKING}
- [ ] [O1·KR1] Recover stalled work automatically
  - [ ] Retry interrupted dispatch (FEN-14)
## {NEXT}
- [ ] [O1·KR2] Verify recovery on mobile
## {LATER}
## {DONE}
- [x] [O1·KR1] Human rescues fell from 5 to 3
  - [x] Resume after reconnect (FEN-11)
`

const AgendaReviewVersion = "okr-v1:"

func AgendaReviewRevision(body string) string {
	return fmt.Sprintf("%s%x", AgendaReviewVersion, sha256.Sum256([]byte(strings.TrimSpace(body))))
}

// agendaLongItem: an item longer than this many characters is a sentence,
// not one short thing.
const agendaLongItem = 120

// AgendaOldFormat reports why an agenda body is not yet in the format
// (FEN-484): sections under older titles, plain bullets or paragraphs in
// Now or Next, or items written as long sentences. "" means it is in the
// format (an empty agenda is too). The owner agent rewrites such an agenda
// in its next work session.
func AgendaOldFormat(body string) string {
	if _, rest, ok := splitFrontMatter(body); ok {
		body = rest
	}
	role := ""
	var legacy []string
	var seen []string
	plain, long, refs, goalTasks, labels := 0, 0, 0, 0, 0
	for _, l := range strings.Split(body, "\n") {
		if m := headingRE.FindStringSubmatch(l); m != nil {
			role = ""
			if len(m[1]) == 2 {
				var old bool
				if role, old = AgendaRole(m[2]); old {
					legacy = append(legacy, strings.TrimSpace(m[2]))
				}
				if role != "" {
					seen = append(seen, role)
				}
			}
			continue
		}
		t := strings.TrimSpace(l)
		if role == "" || t == "" || strings.HasPrefix(t, "<!--") {
			continue
		}
		text, task, _, item := AgendaItem(t)
		top := l == strings.TrimLeft(l, " \t")
		if (role == AgendaNow || role == AgendaWorking || role == AgendaNext) && (!item || !task) {
			plain++
		}
		if role == AgendaGoal && task {
			goalTasks++
		}
		if item && top && IsAgendaMaintenance(text) {
			labels++
		}
		// #790 & FEN-628: thread keys only at the end of Shipped's, Priorities'
		// and Working's second-level items; message numbers nowhere.
		if agendaMessageRef.MatchString(t) || (agendaThreadRef.MatchString(t) && (top || (role != AgendaDone && role != AgendaWorking))) {
			refs++
		}
		if utf8.RuneCountInString(text) > agendaLongItem {
			long++
		}
	}
	var why []string
	validKR := map[string]bool{}
	for _, section := range agendaSections(body) {
		for _, objective := range section.Objectives {
			if len(objective.Results) < 2 || len(objective.Results) > 3 {
				why = append(why, objective.ID+" needs two or three KRs")
			}
			for _, result := range objective.Results {
				if validKR[result.ID] {
					why = append(why, "duplicate KR: "+result.ID)
				}
				validKR[result.ID] = true
			}
		}
	}
	for _, section := range agendaSections(body) {
		if section.Role != AgendaWorking && section.Role != AgendaNext && section.Role != AgendaLater {
			continue
		}
		for _, line := range strings.Split(section.Body, "\n") {
			if line != strings.TrimLeft(line, " \t") {
				continue
			}
			text, _, _, item := AgendaItem(line)
			if item && !validKR[AgendaKRRef(text)] {
				why = append(why, "initiative needs an approved KR: "+text)
			}
		}
	}
	if !agendaOrderOK(seen) {
		why = append(why, "sections out of order")
	}
	if len(legacy) > 0 {
		why = append(why, "older section titles ("+strings.Join(legacy, ", ")+")")
	}
	if plain > 0 {
		why = append(why, strconv.Itoa(plain)+" lines in OKR, Working or Next that aren't \"- [ ]\" tasks")
	}
	if goalTasks > 0 {
		why = append(why, strconv.Itoa(goalTasks)+" checkboxes in legacy Goals")
	}
	if labels > 0 {
		why = append(why, strconv.Itoa(labels)+" top-level items that are bare labels (Maintenance)")
	}
	if refs > 0 {
		why = append(why, strconv.Itoa(refs)+" lines with #N, or a thread key outside Working's and Shipped's second-level items")
	}
	if long > 0 {
		why = append(why, strconv.Itoa(long)+" items written as long sentences")
	}
	return strings.Join(why, ", ")
}

func agendaOrderOK(seen []string) bool {
	fits := func(order []string) bool {
		last := 0
		for _, role := range seen {
			at := slices.Index(order, role)
			if at < 0 {
				continue
			}
			if at < last {
				return false
			}
			last = at
		}
		return true
	}
	return fits(agendaRoles)
}

// AgendaLang is the language the agenda's titles are written in for a
// person, "zh" or "en", from what they wrote: mostly Chinese → "zh".
func AgendaLang(texts ...string) string {
	han, letters := 0, 0
	for _, s := range texts {
		for _, r := range s {
			switch {
			case unicode.Is(unicode.Han, r):
				han++
				letters++
			case unicode.IsLetter(r):
				letters++
			}
		}
	}
	// A Chinese character carries about as much as an English word of
	// five letters: weigh them so.
	if han > 0 && han*5 >= letters-han {
		return "zh"
	}
	return "en"
}

// agendaLang is the person's language for a project's new agenda: what
// they wrote in the project's channel, and in their taste notes (those
// the owner agent wrote from their words). English when there is
// nothing yet; the owner agent renames the headings once it knows.
func (s Store) agendaLang(project string) string {
	var texts []string
	for _, p := range []string{filepath.Join(s.GlobalKnowledgePath(), TasteDoc+".md"), filepath.Join(s.knowledgeDir(project), TasteDoc+".md")} {
		if data, err := os.ReadFile(p); err == nil {
			texts = append(texts, tasteEntries(string(data)))
		}
	}
	if c, err := s.Main(project); err == nil {
		for i, n := len(c.Messages)-1, 0; i >= 0 && n < 50; i-- {
			if m := c.Messages[i]; !m.Agent && !m.System {
				texts = append(texts, m.Body)
				n++
			}
		}
	}
	return AgendaLang(texts...)
}

// tasteEntries is a taste note's entries, without its front matter and
// (English) headings.
func tasteEntries(note string) string {
	if _, rest, ok := splitFrontMatter(note); ok {
		note = rest
	}
	var b strings.Builder
	for _, l := range strings.Split(note, "\n") {
		if !headingRE.MatchString(l) {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}
