package owner

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"fennec/internal/board"
)

// The demand review's cheap pass (FEN-451): no model, only the board. It
// reads the project's threads (agents' reports), the channel (the
// person's messages) and the watchers, and finds candidates of five kinds
// (board.DemandSources). Each candidate keeps its evidence (thread or
// message, with the sentence), the terms that identify it elsewhere (file
// and test names, thread refs), and a score: its source's base, more
// evidence, how recent, and the source's weight from the person's answers.
// A candidate that a later thread already does is covered. Only what is
// new, or has new evidence, goes to the owner agent.

// demandWindow: what the pass reads (reports and messages this recent).
const (
	demandWindow  = 14 * 24 * time.Hour
	blockedWindow = 3 * 24 * time.Hour
	recurWindow   = 60 * 24 * time.Hour
	demandMinGive = 1.8
)

// demandBase is each source's base score: what the person asked again,
// what blocks several threads and what keeps coming back count most.
var demandBase = map[string]float64{
	board.DemandRepeat:  3,
	board.DemandBlocked: 3,
	board.DemandRecur:   3,
	board.DemandTail:    2,
	board.DemandSensor:  1.5,
	board.DemandGoal:    2,
}

// Detection words. The Chinese ones are how agents and the person write
// here; they live in this allow-listed file (cmd/check-english).
var (
	// A report leaving something open: a failure nobody fixed, an offer of
	// another thread, something not done. Words like "remaining" count only
	// with an offer or "not done" beside them.
	tailWords = regexp.MustCompile(`(?i)\b(didn'?t fix|did not fix|not fixed|pre-?existing|already fail(s|ed|ing)?|fail(s|ed)? (the same way )?on main|fail(s|ing)? on main|also fails? on main|known (issue|failure|flake|problem)|flaky|separate (thread|request|ticket)|another thread|open a (thread|request)|out of scope|not (yet )?(investigated|done|fixed)|still (unresolved|failing|missing)|haven'?t (looked|checked|fixed))\b|(remaining|what'?s left|the rest)[^.\n]{0,60}\b(could|can|not (yet )?done|if you want|next step)\b|另开|另起一个(线程|单|thread)|顺带发现|顺便发现|（这次没修）|这次没修|没修的|还没修|未修复|没有修复|已知(的)?(问题|失败)|本来就(失败|挂|报错)|(main|主干)\s*上(本来|也|同样|原有)|同样(会)?失败|也会失败|没查清|还没查|还没看|要的话我可以|需要的话(我)?可以|如果要.{0,8}(我)?可以|要不要建单|要不要另|等你决定|(剩下|还剩|剩余)[^。\n]{0,40}(没做|还没|未|可以|要不要|建单|开单|下一步)`)
	// Something nobody can see: intermittent, unexplained.
	sensorWords = regexp.MustCompile(`(?i)\b(intermittent(ly)?|flaky|sporadic|occasionally|once in|couldn'?t reproduce|can'?t reproduce|no (logs|metrics|visibility)|not sure why|unknown cause|still unclear)\b|偶发|偶尔|时不时|没查清|查不到|看不到|不知道为什么|原因不明|复现不了|无法复现`)
	// A thread held up by something outside it: a machine or service that
	// can't be reached, an install or approval it waits for. What it is
	// comes from the words the threads share (blockedKeys), never a list.
	blockedWords = regexp.MustCompile(`(?i)\b(unreachable|offline|disconnected|connection (refused|reset|lost)|not reachable|went away|is down|couldn'?t (connect|reach|install)|can'?t (connect|reach|install)|not (yet )?installed|blocked (on|by)|waiting (for|on) (the )?(install|access|approval|login|credentials?))\b|连不上|断线|断开了|离线|掉线|没连上|还没装|没法安装|没装上|无法安装|等.{0,10}(上线|连上|权限|批准|登录)`)
	// The person saying something came back.
	againWords = regexp.MustCompile(`(?i)\b(again|still broken|came back|regress(ed|ion)?|keeps? (happening|failing|crashing))\b|又(出现|坏|崩|挂|卡|慢)|复发|还是(不行|有问题|一样)|再次`)
)

// fixTitle: a thread asking to fix something (rather than to build it).
var fixTitle = regexp.MustCompile(`(?i)\b(fix|repair|broken|fail(s|ing|ure)?|bug|error|regress)\b|修复|修|坏了|失败|报错|问题|崩溃|卡住|压下来|降低`)

// Terms that identify a candidate in other threads.
var (
	fileTerm  = regexp.MustCompile(`[A-Za-z_][\w./-]*\.(?:go|rs|swift|ts|js|json|sh|yml|py)\b(?::\d+)?`)
	testTerm  = regexp.MustCompile(`\bTest[A-Z]\w+`)
	camelTerm = regexp.MustCompile(`\b[A-Z][a-z]+(?:[A-Z][a-z0-9]+)+\b`)
	snakeTerm = regexp.MustCompile(`\b[a-z][a-z0-9]+(?:[_-][a-z0-9]+)+\b`)
	pathTerm  = regexp.MustCompile(`\binternal/[\w/]+`)
	bullet    = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])\s+`)
	plainTerm = map[string]bool{"follow-up": true, "built-in": true, "read-only": true, "end-to-end": true, "re-run": true,
		"one-off": true, "opt-in": true, "check-in": true, "so-called": true, "long-running": true, "up-to-date": true,
		"in-place": true, "right-hand": true, "left-hand": true, "pre-existing": true, "no-op": true, "dark-mode": true, "light-mode": true}
)

// termsOf are a text's identifying terms, most specific first; refs (other
// threads) last. self is the thread the text is in.
func termsOf(text, self string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		k := strings.ToLower(strings.TrimRight(s, ".:"))
		if len(k) < 4 || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, k)
	}
	for _, re := range []*regexp.Regexp{testTerm, fileTerm, pathTerm, camelTerm} {
		for _, m := range re.FindAllString(text, -1) {
			if re == fileTerm {
				m, _, _ = strings.Cut(m, ":") // a file, whatever the line
				m = m[strings.LastIndex(m, "/")+1:]
			}
			add(m)
		}
	}
	for _, m := range snakeTerm.FindAllString(text, -1) {
		if !plainTerm[strings.ToLower(m)] && len(m) >= 6 {
			add(m)
		}
	}
	for _, m := range threadRefs.FindAllString(text, -1) {
		if !strings.EqualFold(m, self) {
			add(m)
		}
	}
	return out
}

// demandThread is a thread as the pass reads it.
type demandThread struct {
	ref     string
	req     board.Request
	created time.Time
	title   string
	first   string // the request's first message
}

// demandScan is one cheap pass's input and output.
type demandScan struct {
	key        string
	now        time.Time
	threads    []demandThread
	byRef      map[string]*demandThread
	channel    board.MainChannel
	watchers   board.WatcherFile
	book       board.DemandBook
	doneSince  map[string]bool // threads done since the last run (triggers)
	candidates map[string]*board.DemandCandidate
	termKey    map[string]string // a term → the tail candidate holding it
	blocks     []blockedHit
	// df counts the thread titles each word is in: words in many titles
	// (the project's own name, its product words) identify nothing.
	df     map[string]int
	common int
	agenda string // AGENDA.md
}

// blockedHit is a report's sentence saying the work waits on something.
type blockedHit struct {
	ref, text string
	at        time.Time
	words     map[string]bool
}

// scanDemand runs the cheap pass: it returns every candidate it holds
// (old ones updated, new ones added), scored, with their states.
func (r Runner) scanDemand(project string, book board.DemandBook, triggers []board.WatcherTrigger, now time.Time) (map[string]*board.DemandCandidate, error) {
	p, err := r.Store.Project(project)
	if err != nil {
		return nil, err
	}
	s := &demandScan{key: p.Key, now: now, byRef: map[string]*demandThread{}, book: book,
		doneSince: map[string]bool{}, candidates: map[string]*board.DemandCandidate{}, termKey: map[string]string{}}
	for k, c := range book.Candidates {
		cp := *c
		cp.Evidence = append([]board.DemandEvidence(nil), c.Evidence...)
		s.candidates[k] = &cp
		if cp.Source == board.DemandTail || cp.Source == board.DemandSensor {
			for _, t := range cp.Terms {
				if !strings.HasPrefix(t, strings.ToLower(p.Key)+"-") {
					s.termKey[t] = k
				}
			}
		}
	}
	for _, t := range triggers {
		if t.Kind == "thread_done" || t.Kind == "release" {
			s.doneSince[t.Ref] = true
		}
	}
	list, err := r.Store.Requests(project)
	if err != nil {
		return nil, err
	}
	for _, sum := range list {
		t := demandThread{ref: fmt.Sprintf("%s-%d", p.Key, sum.Number), created: sum.Created, title: sum.Title}
		if now.Sub(sum.Updated) <= demandWindow {
			req, err := r.Store.Request(project, sum.Number)
			if err != nil {
				continue
			}
			t.req = req
			if len(req.Messages) > 0 {
				t.first = req.Messages[0].Body
			}
		}
		s.threads = append(s.threads, t)
	}
	for i := range s.threads {
		s.byRef[s.threads[i].ref] = &s.threads[i]
	}
	s.channel, _ = r.Store.Main(project)
	s.watchers, _ = r.Store.Watchers(project)
	if _, body, err := r.Store.KnowledgeDoc(project, board.AgendaDoc); err == nil {
		s.agenda = body
	}
	s.df = map[string]int{}
	for _, t := range s.threads {
		for w := range tokens(t.title) {
			s.df[w]++
		}
	}
	s.common = max(3, len(s.threads)/12)
	for w := range tokens(p.Name + " " + p.Key) {
		s.df[w] = s.common + 1
	}

	for i := range s.threads {
		s.reports(&s.threads[i])
	}
	s.blocked()
	s.repeats()
	s.recurring()
	s.goals()
	s.projectNeeds()
	s.cover()
	s.score()
	return s.candidates, nil
}

var projectNeedWords = regexp.MustCompile(`(?i)\b(prerequisites?|dependenc(y|ies)|depends? on|blocked? by|before (we |the )?(release|launch|publish)|need to|goal is|aim to)\b|发版依赖|上架前提|前提|依赖|阻塞|卡在|目标|上线前|发布前|发版前|上架前|需要先|得先`)

func (s *demandScan) projectNeeds() {
	add := func(ref, body string, at time.Time) {
		if s.now.Sub(at) > demandWindow {
			return
		}
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if !projectNeedWords.MatchString(line) {
				continue
			}
			sum := sha256.Sum256([]byte(strings.Join(sortedTokens(line), " ")))
			key := "intent:" + hex.EncodeToString(sum[:8])
			s.add(key, board.DemandGoal, oneLine(line, 100), nil, board.DemandEvidence{Ref: ref, Text: oneLine(line, 600), At: at})
		}
	}
	for _, message := range s.channel.Messages {
		if !message.System && !message.Agent && !message.Quiet {
			add(fmt.Sprintf("#%d", message.ID), message.Body, message.At)
		}
	}
	for _, thread := range s.threads {
		for _, message := range thread.req.Messages {
			if message.Agent == "" {
				add(thread.ref, message.Body, message.At)
			}
		}
	}
}

// reports reads a thread's agent reports for loose ends, blocks and
// trouble nobody can see.
func (s *demandScan) reports(t *demandThread) {
	for _, m := range t.req.Messages {
		if m.Agent == "" || s.now.Sub(m.At) > demandWindow {
			continue
		}
		lines := strings.Split(m.Body, "\n")
		for i := 0; i < len(lines); i++ {
			line := strings.TrimSpace(lines[i])
			if line == "" {
				continue
			}
			if blockedWords.MatchString(line) && s.now.Sub(m.At) <= blockedWindow {
				text := sentence(line, blockedWords)
				// What it waits on: the sentence without the words saying it waits.
				s.blocks = append(s.blocks, blockedHit{ref: t.ref, text: text, at: m.At, words: s.distinct(blockedWords.ReplaceAllString(text, " "))})
			}
			// An offer of another thread makes the whole line one item: it is
			// about what the line says.
			sentences := splitSentences(line)
			if offerWords.MatchString(line) && tailWords.MatchString(line) && !heading.MatchString(line) && !strings.HasSuffix(line, ":") && !strings.HasSuffix(line, "：") {
				sentences = []string{line}
			}
			for _, sn := range sentences {
				tail := tailWords.MatchString(sn)
				sensor := sensorWords.MatchString(sn) && problemWords.MatchString(sn)
				if !tail && !sensor {
					continue
				}
				// What the sentence is about: the list it introduces, the
				// paragraph under it when it is a heading, or itself.
				lead, items := "", []string{sn}
				if offerWords.MatchString(sn) && sn != line {
					// "I can open a thread for it": it is what the paragraph says.
					items = []string{line}
				}
				switch {
				case strings.HasSuffix(line, ":") || strings.HasSuffix(line, "："):
					var list []string
					for j := i + 1; j < len(lines) && len(list) < 6 && bullet.MatchString(lines[j]); j++ {
						list = append(list, bullet.ReplaceAllString(lines[j], ""))
					}
					if len(list) > 0 {
						lead, items = oneLine(sn, 100)+" ", list
					}
				case heading.MatchString(line):
					for j := i + 1; j < len(lines); j++ {
						if next := strings.TrimSpace(lines[j]); next != "" {
							lead, items = oneLine(strings.Trim(line, "*# "), 60)+": ", []string{bullet.ReplaceAllString(next, "")}
							break
						}
					}
				}
				for _, it := range items {
					it = strings.TrimSpace(it)
					text := lead + it
					source := board.DemandTail
					if !tail {
						source = board.DemandSensor
					}
					terms := termsOf(it, t.ref)
					if len(terms) == 0 {
						terms = termsOf(sn, t.ref)
					}
					s.addTail(t.ref, source, text, terms, m.At)
				}
				if len(items) > 1 || items[0] != sn {
					break // the list or paragraph is the line's subject
				}
			}
		}
	}
}

// offerWords: the agent offers to do more, about what it just said.
var offerWords = regexp.MustCompile(`(?i)\b(open a (thread|request)|separate (thread|request)|another thread|if you want|could open)\b|另开|另起一个|要的话|需要的话|如果要|要不要建单|单开|开一个单子`)

// heading: a short bold or # line, whose subject is the paragraph under it.
var heading = regexp.MustCompile(`^(\*\*[^*]{1,60}\*\*[:：]?|#{1,4} .{1,60})$`)

// problemWords: what makes "occasionally" trouble rather than a habit.
var problemWords = regexp.MustCompile(`(?i)\b(panic|crash|fail|error|bug|hang|stuck|leak|race)|崩溃|失败|报错|卡住|卡死|泄漏|乱数据|异常|出错|问题`)

// sentence is the sentence of line that a word matched in (lines in
// reports are often whole paragraphs).
func sentence(line string, res ...*regexp.Regexp) string {
	parts := splitSentences(line)
	for _, p := range parts {
		for _, re := range res {
			if re.MatchString(p) {
				return oneLine(p, 220)
			}
		}
	}
	return oneLine(line, 220)
}

var sentenceEnd = regexp.MustCompile(`([。！？!?；;]|\. )`)

func splitSentences(s string) []string {
	var out []string
	start := 0
	for _, idx := range sentenceEnd.FindAllStringIndex(s, -1) {
		if p := strings.TrimSpace(s[start:idx[1]]); p != "" {
			out = append(out, p)
		}
		start = idx[1]
	}
	if p := strings.TrimSpace(s[start:]); p != "" {
		out = append(out, p)
	}
	if len(out) == 0 {
		return []string{s}
	}
	return out
}

// addTail files a loose end under the candidate holding one of its terms,
// else a new one keyed by its most specific term.
func (s *demandScan) addTail(ref, source, text string, terms []string, at time.Time) {
	selfPrefix := strings.ToLower(s.key) + "-"
	key := ""
	for _, t := range terms {
		if strings.HasPrefix(t, selfPrefix) {
			continue
		}
		if k, ok := s.termKey[t]; ok {
			key = k
			break
		}
	}
	if key == "" {
		for _, t := range terms {
			if !strings.HasPrefix(t, selfPrefix) {
				key = "tail:" + t
				break
			}
		}
	}
	if key == "" {
		// Nothing specific: the thread's own loose end, by its words.
		sum := sha256.Sum256([]byte(strings.Join(sortedTokens(text), " ")))
		key = "tail:" + strings.ToLower(ref) + ":" + hex.EncodeToString(sum[:4])
		if len(terms) > 0 { // only other threads named: keep them together
			key = "tail:" + strings.ToLower(ref) + ":" + terms[0]
		}
	}
	s.add(key, source, oneLine(text, 80), terms, board.DemandEvidence{Ref: ref, Text: oneLine(text, 220), At: at})
	for _, t := range terms {
		if !strings.HasPrefix(t, selfPrefix) {
			if _, ok := s.termKey[t]; !ok {
				s.termKey[t] = key
			}
		}
	}
}

func sortedTokens(text string) []string {
	var out []string
	for t := range tokens(text) {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// add puts evidence on a candidate, creating it; one piece per ref (the
// newest).
func (s *demandScan) add(key, source, title string, terms []string, e board.DemandEvidence) {
	c := s.candidates[key]
	if c == nil {
		c = &board.DemandCandidate{Key: key, Source: source, Title: title, First: e.At, Last: e.At}
		s.candidates[key] = c
	}
	if c.Title == "" {
		c.Title = title
	}
	for _, t := range terms {
		if !containsString(c.Terms, t) && len(c.Terms) < 12 {
			c.Terms = append(c.Terms, t)
		}
	}
	for i, old := range c.Evidence {
		if old.Ref == e.Ref {
			if e.At.After(old.At) || (e.At.Equal(old.At) && len(e.Text) > len(old.Text)) {
				c.Evidence[i] = e
			}
			s.stamp(c, e.At)
			return
		}
	}
	c.Evidence = append(c.Evidence, e)
	if n := len(c.Evidence); n > 8 {
		sort.SliceStable(c.Evidence, func(i, j int) bool { return c.Evidence[i].At.After(c.Evidence[j].At) })
		c.Evidence = c.Evidence[:8]
	}
	s.stamp(c, e.At)
}

func (s *demandScan) stamp(c *board.DemandCandidate, at time.Time) {
	if at.IsZero() {
		return
	}
	if c.First.IsZero() || at.Before(c.First) {
		c.First = at
	}
	if at.After(c.Last) {
		c.Last = at
	}
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// repeats: the person's channel messages that say the same thing again,
// or say something came back.
func (s *demandScan) repeats() {
	var mine []board.MainMessage
	for _, m := range s.channel.Messages {
		if m.Agent || m.System || m.Quiet || s.now.Sub(m.At) > demandWindow {
			continue
		}
		mine = append(mine, m)
	}
	used := map[int]bool{}
	for i := len(mine) - 1; i >= 0; i-- {
		m := mine[i]
		if used[m.ID] {
			continue
		}
		toks := tokens(m.Body)
		if len(toks) < repeatMin {
			continue
		}
		group := []board.MainMessage{m}
		for j := i - 1; j >= 0; j-- {
			p := mine[j]
			if used[p.ID] || group[len(group)-1].At.Sub(p.At) < repeatGap {
				continue
			}
			if jaccard(toks, tokens(p.Body)) >= repeatOverlap {
				group = append(group, p)
			}
		}
		again := againWords.MatchString(m.Body)
		if len(group) < 2 && !again {
			continue
		}
		oldest := group[len(group)-1]
		key := fmt.Sprintf("repeat:#%d", oldest.ID)
		for _, g := range group {
			used[g.ID] = true
			s.add(key, board.DemandRepeat, oneLine(oldest.Body, 80), termsOf(g.Body, ""), board.DemandEvidence{Ref: fmt.Sprintf("#%d", g.ID), Text: oneLine(g.Body, 220), At: g.At})
		}
	}
}

// distinct are text's words that can tell one subject from another: not
// in many thread titles (the project's own name and product words), nor
// filler.
func (s *demandScan) distinct(text string) map[string]bool {
	out := map[string]bool{}
	for w := range tokens(text) {
		if s.df[w] > s.common || stopWords[w] {
			continue
		}
		out[w] = true
	}
	return out
}

// stopWords are words of any project's titles that say nothing about the
// subject.
var stopWords = map[string]bool{"the": true, "and": true, "for": true, "with": true, "from": true, "into": true, "not": true,
	"fix": true, "fixes": true, "add": true, "make": true, "when": true, "after": true, "this": true, "that": true,
	"修复": true, "问题": true, "一下": true, "优化": true, "支持": true, "改成": true, "不要": true, "需要": true, "现在": true}

// blocked groups the reports' "waiting on something" sentences by what
// they wait on: the distinct word most threads share. One thread waiting
// is that thread's business; several are demand.
func (s *demandScan) blocked() {
	threads := map[string]map[string]bool{} // word → refs
	for _, b := range s.blocks {
		for w := range b.words {
			if threads[w] == nil {
				threads[w] = map[string]bool{}
			}
			threads[w][b.ref] = true
		}
	}
	// Words that name the same thing ("MacBook", "Mac") wait in mostly
	// the same threads: one name for them, the one in most threads.
	canonical := func(w string) string {
		best, mine := w, threads[w]
		for v, refs := range threads {
			both := 0
			for r := range mine {
				if refs[r] {
					both++
				}
			}
			prefix := len(w) >= 3 && len(v) >= 3 && (strings.HasPrefix(v, w) || strings.HasPrefix(w, v))
			if (2*both < len(mine) && !prefix) || len(refs) < len(threads[best]) {
				continue
			}
			if len(refs) > len(threads[best]) || v < best {
				best = v
			}
		}
		return best
	}
	for _, b := range s.blocks {
		best, n := "", 1
		for w := range b.words {
			if c := len(threads[w]); c > n || (c == n && n > 1 && w < best) {
				best, n = w, c
			}
		}
		if best == "" {
			continue
		}
		best = canonical(best)
		s.add("blocked:"+best, board.DemandBlocked, best, nil, board.DemandEvidence{Ref: b.ref, Text: b.text, At: b.at})
	}
}

// recurring: the same kind of thread filed again (titles sharing their
// distinct words, at least one of them a fix), or a fix just done: worth
// asking whether it will be needed again and making it standing (#546).
// Kinds come from the titles themselves, never a list.
func (s *demandScan) recurring() {
	type th struct {
		t     demandThread
		words map[string]bool
		fix   bool
	}
	var list []th
	for _, t := range s.threads {
		if s.now.Sub(t.created) > recurWindow {
			continue
		}
		if w := s.distinct(t.title); len(w) > 0 {
			list = append(list, th{t, w, fixTitle.MatchString(t.title)})
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].t.created.Before(list[j].t.created) })
	used := map[string]bool{}
	for i, a := range list {
		if used[a.t.ref] {
			continue
		}
		group := []th{a}
		for _, b := range list[i+1:] {
			if !used[b.t.ref] && jaccard(a.words, b.words) >= 0.25 {
				group = append(group, b)
			}
		}
		fix, fresh := false, false
		for _, g := range group {
			fix = fix || g.fix
			fresh = fresh || (g.fix && s.doneSince[g.t.ref])
		}
		if !fix || (len(group) < 2 && !fresh) {
			continue
		}
		key := "recur:" + strings.ToLower(a.t.ref)
		for _, g := range group {
			used[g.t.ref] = true
			s.add(key, board.DemandRecur, oneLine(a.t.title, 80), nil, board.DemandEvidence{Ref: g.t.ref, Text: oneLine(g.t.title, 160), At: g.t.created})
		}
	}
}

// goals: the open entries of the project's agenda (AGENDA.md: Goal and
// Now, at any level; FEN-484) that no recent thread or trigger works on:
// the gap between goal and now. The owner agent works out what to measure
// to see it.
func (s *demandScan) goals() {
	in := false
	for _, line := range strings.Split(s.agenda, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			in = goalSection(strings.TrimLeft(line, "# "))
			continue
		}
		if !in || !bullet.MatchString(line) {
			continue
		}
		goal, _, done, _ := board.AgendaItem(bullet.ReplaceAllString(line, "- "))
		if done || board.IsAgendaMaintenance(goal) {
			continue
		}
		words := tokens(goal)
		if len(words) < 3 {
			continue
		}
		sum := sha256.Sum256([]byte(strings.Join(sortedTokens(goal), " ")))
		key := "goal:" + hex.EncodeToString(sum[:4])
		if s.goalWorkedOn(words) {
			if c := s.candidates[key]; c != nil && (c.State == board.DemandNew || c.State == board.DemandGiven) {
				c.State, c.Note = board.DemandCovered, "recent work on it"
			}
			continue
		}
		s.add(key, board.DemandGoal, oneLine(goal, 80), nil, board.DemandEvidence{Ref: board.AgendaDoc + ".md", Text: oneLine(goal, 220), At: s.now})
	}
}

// goalSection: the agenda's sections whose entries are goals: Goal,
// Priorities and Working (FEN-484, FEN-628), and the older Direction, Focus
// and Current priorities.
func goalSection(heading string) bool {
	role, _ := board.AgendaRole(heading)
	return (role == board.AgendaGoal || role == board.AgendaNow || role == board.AgendaWorking) && !board.AgendaUpkeepHeading(heading)
}

// goalWorkedOn: a thread of the last week or an active trigger shares
// enough of the goal's words.
func (s *demandScan) goalWorkedOn(goal map[string]bool) bool {
	match := func(text string) bool {
		w := tokens(text)
		both := 0
		for k := range w {
			if goal[k] {
				both++
			}
		}
		return both >= 2 && float64(both)/float64(min(len(w), len(goal))) >= 0.25
	}
	for _, t := range s.threads {
		if s.now.Sub(t.created) <= 7*24*time.Hour && match(t.title) {
			return true
		}
	}
	for _, w := range s.watchers.Active() {
		if match(w.Title + " " + w.What) {
			return true
		}
	}
	return false
}

// cover marks the candidates a thread already does (filed after the
// evidence, not one of its own threads), or a standing watcher already
// watches. The pass never uncovers one: the thread may be done.
func (s *demandScan) cover() {
	for _, c := range s.candidates {
		if c.State != board.DemandNew && c.State != board.DemandGiven {
			continue
		}
		own := map[string]bool{}
		for _, e := range c.Evidence {
			own[e.Ref] = true
		}
		if c.Source == board.DemandGoal {
			continue // goals() decides
		}
		if c.Source == board.DemandRecur {
			if w := s.standingFor(c); w != "" {
				c.State, c.Note = board.DemandCovered, "watcher "+w
			}
			continue
		}
		for _, t := range s.threads {
			if own[t.ref] || !t.created.After(c.First) {
				continue
			}
			if by := coveredBy(c, t); by {
				c.State, c.Note = board.DemandCovered, t.ref
				break
			}
		}
	}
}

// coveredBy: thread t does candidate c: its title names one of c's own
// terms, or its request names one and its title shares c's words.
func coveredBy(c *board.DemandCandidate, t demandThread) bool {
	title := strings.ToLower(t.title)
	first := strings.ToLower(t.first)
	for _, term := range c.Terms {
		if threadRefs.MatchString(strings.ToUpper(term)) {
			continue // another thread named: not what it is about
		}
		if strings.Contains(title, term) {
			return true
		}
		if strings.Contains(first, term) && jaccard(tokens(t.title), tokens(c.Title)) >= 0.25 {
			return true
		}
	}
	if c.Source == board.DemandBlocked {
		name := strings.TrimPrefix(c.Key, "blocked:")
		return strings.Contains(title, name) && blockedWords.MatchString(t.title+" offline")
	}
	return false
}

// standingFor names an active trigger that already makes a recurring kind
// standing: one learned from its threads, or one whose words it shares.
func (s *demandScan) standingFor(c *board.DemandCandidate) string {
	refs := map[string]bool{}
	var titles []string
	for _, e := range c.Evidence {
		refs[strings.ToUpper(e.Ref)] = true
		titles = append(titles, e.Text)
	}
	words := s.distinct(strings.Join(titles, " "))
	for _, w := range s.watchers.Active() {
		if w.From != "" && refs[strings.ToUpper(w.From)] {
			return w.Name
		}
		text := w.Title + " " + w.What
		if w.Fix != nil {
			text += " " + w.Fix.Title
		}
		if jaccard(words, s.distinct(text)) >= 0.3 {
			return w.Name
		}
	}
	return ""
}

// score ranks each candidate: its source's base, more evidence, newer, and
// the source's weight from the person's answers.
func (s *demandScan) score() {
	for _, c := range s.candidates {
		refs := float64(c.Refs())
		if c.Source == board.DemandBlocked && refs < 2 {
			c.Score = 0 // one thread waiting is that thread's business
			continue
		}
		age := s.now.Sub(c.Last).Hours() / 24
		c.Score = demandBase[c.Source] * (1 + math.Log(math.Max(refs, 1))) * math.Pow(0.5, age/7) * s.book.SourceWeight(c.Source)
		if strings.HasPrefix(c.Key, "intent:") {
			c.Score *= 1.5
		}
		// An agent offering a thread for it is demand put into words.
		for _, e := range c.Evidence {
			if offerWords.MatchString(e.Text) {
				c.Score *= 1.5
				break
			}
		}
		c.Score = math.Round(c.Score*100) / 100
	}
}
