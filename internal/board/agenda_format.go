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

// agendaRoles are the three sections in display order (FEN-926).
var agendaRoles = []string{AgendaGoal, AgendaWorking, AgendaNext}

// agendaTitles are the sections' titles by language, and the title of
// Working's maintenance parent.
var agendaTitles = map[string]struct {
	sections    []string
	maintenance string
}{
	"en": {[]string{"Goals", "Working", "Next"}, "Maintenance"},
	"zh": {[]string{"目标", "进行中", "接下来"}, "维护"},
}

// agendaCompat maps earlier section titles to their role without marking
// existing AGENDA.md files as legacy.
var agendaCompat = map[string]string{
	"goal": AgendaGoal,
}

// agendaLegacy maps the titles of older agendas (OKR, 5-section, pre-FEN-484,
// GOAL.md) to the role they become during migration. Retired Shipped / Done
// sections are recognized so they can be dropped silently without format errors.
var agendaLegacy = map[string]string{
	"okr": AgendaGoal, "priorities": AgendaWorking, "当前优先级": AgendaWorking,
	"now": AgendaWorking, "现在": AgendaWorking,
	"direction": AgendaGoal, "方向": AgendaGoal, "what the project is for": AgendaGoal,
	"focus": AgendaWorking, "重点": AgendaWorking, "焦点": AgendaWorking, "current priorities": AgendaWorking,
	"routines": AgendaWorking, "dirty work": AgendaWorking,
	"upcoming milestones": AgendaNext, "后续里程碑": AgendaNext,
	"backlog": AgendaNext, "暂缓": AgendaNext, "later": AgendaNext, "以后": AgendaNext,
	"deferred": AgendaNext, "not now": AgendaNext, "parking lot": AgendaNext,
	"shipped": AgendaDone, "已交付": AgendaDone, "recently done": AgendaDone, "最近完成": AgendaDone, "done": AgendaDone,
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
	for i, r := range agendaRoles {
		if r == role {
			return AgendaTitles(lang)[i]
		}
	}
	return ""
}

// AgendaRole is the role of an agenda section heading: AgendaGoal,
// AgendaWorking, AgendaNext or AgendaDone, in either language, or an older
// title's role; "" for any other heading. legacy reports an older title that
// should be migrated to the four-section format.
func AgendaRole(heading string) (role string, legacy bool) {
	h := strings.ToLower(strings.TrimSpace(heading))
	if h == "okr" || strings.HasPrefix(h, "okr (") || strings.HasPrefix(h, "okr（") {
		return AgendaGoal, true
	}
	for _, t := range agendaTitles {
		for i, s := range t.sections {
			if h == strings.ToLower(s) {
				return agendaRoles[i], false
			}
		}
	}
	if r, ok := agendaCompat[h]; ok {
		return r, false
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
const agendaFormat = `Roadmap has three sections for every project and person: {SECTIONS}, localized as {SECTIONS_ZH}.
- {GOAL}: a few priority-ordered lines of direction written by the person, plain text (numbered lines or plain bullets, no checkboxes, no sub-results, no numeric targets, no cycle dates). Only change Goals after human confirmation, and only close a Goal when the person says it is reached.
- {WORKING}: what the owner agent is actively advancing. Top-level items are outcomes ("- [ ] ..."); second-level items are concrete threads ending with thread keys ("  - [ ] Fix reconnect (FEN-14)"), folded by default.
- {NEXT}: queued and deferred work to tackle next ("- [ ] ..."), no thread keys. Preserve dependencies. Each piece of work appears once.
- Completed work is no longer moved into Roadmap (people see completed activity in the Wakeups timeline). Drop any legacy Shipped section during migration.
- Top-level items read on their own as outcomes, never bare area labels like Maintenance. Two spaces per indent level, one short item per line. No message numbers (#N). Thread keys appear only on Working second-level items.
Example:
## {GOAL}
1. Work finishes reliably without manual rescues.
2. Mobile experience stays fast and dependable.
## {WORKING}
- [ ] Recover stalled work automatically
  - [ ] Retry interrupted dispatch (FEN-14)
## {NEXT}
- [ ] Verify recovery on mobile
`

const AgendaReviewVersion = "roadmap-v2:"

func AgendaReviewRevision(body string) string {
	return fmt.Sprintf("%s%x", AgendaReviewVersion, sha256.Sum256([]byte(strings.TrimSpace(body))))
}

// agendaLegacyKRTag detects leftover [O1·KR1] labels from the retired OKR format.
var agendaLegacyKRTag = regexp.MustCompile(`\[O[1-9][0-9]*[·.\-/\s]KR[1-9][0-9]*\]`)

// agendaLongItem: an item longer than this many characters is a sentence,
// not one short thing.
const agendaLongItem = 120

// AgendaOldFormat reports why an agenda body is not yet in the four-section
// format (FEN-919): sections under older titles (OKR, Backlog, Focus, ...),
// leftover [O1·KR1] labels, plain bullets in Working or Next, or checkboxes
// in Goals. "" means it is in the format (an empty agenda is too).
func AgendaOldFormat(body string) string {
	if _, rest, ok := splitFrontMatter(body); ok {
		body = rest
	}
	role := ""
	var legacy []string
	var seen []string
	plain, long, refs, goalTasks, labels, krTags := 0, 0, 0, 0, 0, 0
	for _, l := range strings.Split(body, "\n") {
		if m := headingRE.FindStringSubmatch(l); m != nil {
			role = ""
			if len(m[1]) == 2 {
				var old bool
				role, old = AgendaRole(m[2])
				// FEN-926: retired Shipped / Done sections are dropped
				// silently during migration without reporting format errors.
				if role == AgendaDone {
					continue
				}
				if old {
					legacy = append(legacy, strings.TrimSpace(m[2]))
				}
				if role != "" {
					seen = append(seen, role)
				}
			}
			continue
		}
		t := strings.TrimSpace(l)
		if role == "" || role == AgendaDone || t == "" || strings.HasPrefix(t, "<!--") {
			continue
		}
		if agendaLegacyKRTag.MatchString(t) {
			krTags++
		}
		text, task, _, item := AgendaItem(t)
		top := l == strings.TrimLeft(l, " \t")
		if (role == AgendaWorking || role == AgendaNext) && (!item || !task) {
			plain++
		}
		if role == AgendaGoal && task {
			goalTasks++
		}
		if item && top && IsAgendaMaintenance(text) {
			labels++
		}
		// #790 & FEN-926: thread keys only at the end of Working's
		// second-level items; message numbers nowhere.
		if agendaMessageRef.MatchString(t) || (agendaThreadRef.MatchString(t) && (top || role != AgendaWorking)) {
			refs++
		}
		if role != AgendaGoal && utf8.RuneCountInString(text) > agendaLongItem {
			long++
		}
	}
	var why []string
	if !agendaOrderOK(seen) {
		why = append(why, "sections out of order")
	}
	if len(legacy) > 0 {
		why = append(why, "older section titles ("+strings.Join(legacy, ", ")+")")
	}
	if krTags > 0 {
		why = append(why, strconv.Itoa(krTags)+" lines with legacy OKR/KR tags")
	}
	if plain > 0 {
		why = append(why, strconv.Itoa(plain)+" lines in Working or Next that aren't \"- [ ]\" tasks")
	}
	if goalTasks > 0 {
		why = append(why, strconv.Itoa(goalTasks)+" checkboxes in Goals")
	}
	if labels > 0 {
		why = append(why, strconv.Itoa(labels)+" top-level items that are bare labels (Maintenance)")
	}
	if refs > 0 {
		why = append(why, strconv.Itoa(refs)+" lines with #N, or a thread key outside Working's second-level items")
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
