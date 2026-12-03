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
var agendaRoles = []string{AgendaGoal, AgendaNow, AgendaWorking, AgendaNext, AgendaLater, AgendaDone}

// agendaRolesFEN484 is the prior section order accepted without forcing a
// rewrite of existing AGENDA.md files (FEN-557, FEN-628).
var agendaRolesFEN484 = []string{AgendaGoal, AgendaDone, AgendaNow, AgendaWorking, AgendaNext, AgendaLater}

// agendaTitles are the sections' titles by language, and the title of
// Working's maintenance parent.
var agendaTitles = map[string]struct {
	sections    []string
	maintenance string
}{
	"en": {[]string{"Goals", "Priorities", "Working", "Next", "Backlog", "Shipped"}, "Maintenance"},
	"zh": {[]string{"目标", "当前优先级", "进行中", "接下来", "暂缓", "已交付"}, "维护"},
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
const agendaFormat = `How AGENDA.md (shown to the person as Roadmap / 路线图) is written, in every project: six sections, {SECTIONS}, in that order, titled in the person's language ("## {SECTIONS_ZH}" for a person who writes Chinese; rename the headings when they are in the other language), each a nested list (a tree), not prose and not flat sentences.
- Top-level items carry the meaning: the person sees only them, the items under them are folded away. So each top-level item reads on its own: one sentence of the outcome or the goal ("Thread states and buttons in the channel are accurate and consistent", "Mac daemon idle CPU from about 5% to near 0"), never a bare area, label or internal term ("Channel", "Sidebar", "Maintenance", "owner agent").
- Thread keys: in {DONE}, {NOW} and {WORKING}, each second-level item ends with the thread it is, in parentheses: "  - [x] Load the list in pages, it shows in under a second (FEN-483)". Top-level items carry none. A thing with only one thread is still a top-level outcome with that one second-level item under it. {GOAL}, {NEXT} and {LATER} carry no thread keys, and no section carries message numbers (#N): where something came from goes into the edit's why.
- {GOAL}: only the directions, two or three plain "- " lines, no checkboxes. No metric line and no placeholders ("to be confirmed").
- {NOW}: only outcomes the person explicitly named as priorities. Only close or move a {NOW} outcome to {DONE} when the person explicitly says it is done; never self-accept or close it on your own. Each is "- [ ] " with its metric in its own title or its done criterion, and the concrete items for it under it (ending with their thread keys).
- {WORKING}: active outcomes the owner agent drives on its own, including upkeep (CI/test repairs, upgrades, small bugs and small loose ends from agent reports). Same format as {NOW}: each top-level item is "- [ ] " with its metric in its own title ("Idle CPU 18% → under 1%"; write the new number in when you measure it; no metric yet, none written) or its done criterion, and concrete second-level items ending with their threads under it. Work beyond small repairs that the person did not explicitly name as a priority gets its own top-level outcome in {WORKING} (or {NEXT}); related work may share an outcome when it delivers the same result. Before opening a thread or adding an agenda item, decide which outcome it serves; create one if none fits. Being user feedback, a blocker, or a single thread does not make it upkeep.
- Upkeep is only CI/test repairs, upgrades, small bugs and small loose ends from agent reports, under one top-level outcome in {WORKING} ("Builds stay green and small bugs get fixed"). Classify by the work's scope, not who reported it or which old heading contains it. Never use upkeep as a catch-all for human requests, independent features or major projects. At every work session, move completed upkeep children into {DONE}, grouped by outcome and merged with existing results; remove their duplicates from {WORKING}, even while the upkeep parent stays open. When all of a {WORKING} milestone is done, move it whole into {DONE} (as its outcome); don't leave a pile of ticks in {WORKING}.
- Good grouping: "Remote services can be signed into inside messages" and "The CLI installs with one command" are separate top-level outcomes, with their own tasks beneath them; a flaky CI test belongs under upkeep. Bad grouping: putting embedded VNC, a launch brief, message forms and CLI publication together under "User feedback is handled and small bugs get fixed". Split such existing catch-alls into outcomes, preserving work, dependencies and thread links.
- Performance goals, integrations, deliverables and releases are outcomes. Their verification, blockers and follow-up measurements stay with that outcome, even when an agent report calls them loose ends; reopen an outcome when it still has unfinished work. For example, cold-start timing checks and playback handoff fixes belong to the fast-playback outcome, not "TV tools and playback stay usable" upkeep. Do not duplicate the same open work under upkeep and a queued milestone.
- {NEXT}: the milestones queued after it, most important first, "- [ ] " lines. {LATER}: what is put off, plain "- " lines.
- {DONE}: what got done since the person last aligned with you, as outcomes in plain words, grouped under the milestone or direction they served: "- [x] the outcome", its threads' results under it. When a thread is done, merge it in here in your work session (and tick its item in {NOW} or {WORKING}; keep {NOW} priorities open until the person explicitly confirms them done). When the person approves a roadmap card or answers an alignment, clear this section (the edit history keeps it) and start the next batch; never keep a line longer than 7 days.
- A child is indented two spaces per level ("  - [ ] …"); go no deeper than three levels. One thing per line, short: a phrase, not a sentence with its reasons. Tick an item ("- [x] ") when it is done; don't delete it then.
These rules hold in every language. Example:
## {NOW}
- [ ] Apple sign-in works end to end on integration
  - [x] Desktop sign-in verified on integration (FEN-12)
  - [ ] Fix iOS email claim and retest on TestFlight (FEN-13)
## {WORKING}
- [ ] First run takes under 2 min (6 min now)
  - [x] Cache the toolchain download (FEN-14)
  - [ ] Skip sign-in for local projects (FEN-31)
- [ ] Builds stay green and small bugs get fixed
  - [ ] Flaky upload test (FEN-17)
## {DONE}
- [x] Sign-in works offline and remembers the last account
  - [x] Sign in without a network (FEN-9)
  - [x] Remember the last account (FEN-11)
`

const AgendaReviewVersion = "outcomes-v2:"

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
				} else if role != "" {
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
		if (role == AgendaGoal || role == AgendaLater) && task {
			goalTasks++
		}
		if item && top && IsAgendaMaintenance(text) {
			labels++
		}
		// #790 & FEN-628: thread keys only at the end of Shipped's, Priorities'
		// and Working's second-level items; message numbers nowhere.
		if agendaMessageRef.MatchString(t) || (agendaThreadRef.MatchString(t) && (top || (role != AgendaDone && role != AgendaNow && role != AgendaWorking))) {
			refs++
		}
		if utf8.RuneCountInString(text) > agendaLongItem {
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
	if plain > 0 {
		why = append(why, strconv.Itoa(plain)+" lines in Priorities, Working or Next that aren't \"- [ ]\" tasks")
	}
	if goalTasks > 0 {
		why = append(why, strconv.Itoa(goalTasks)+" checkboxes in Goal or Later")
	}
	if labels > 0 {
		why = append(why, strconv.Itoa(labels)+" top-level items that are bare labels (Maintenance)")
	}
	if refs > 0 {
		why = append(why, strconv.Itoa(refs)+" lines with #N, or a thread key outside Priorities', Working's and Shipped's items")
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
	return fits(agendaRoles) || fits(agendaRolesFEN484)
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
