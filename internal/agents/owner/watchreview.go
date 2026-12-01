package owner

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"fennec/internal/board"
	"fennec/internal/ingestion"
)

// The watcher review (FEN-442) is a built-in watcher, the meta-watcher: it
// wakes the owner agent to look over the project's watchers (what to add,
// adjust or retire). It is driven by events the runner already sees, with
// a timer only as a fallback:
//
//   - a thread is done, failed, sent back, stalled, stuck or nudged;
//   - a done thread reported a release or deploy;
//   - the person asks the same kind of question again, or rejects a
//     proposal;
//   - the ledger: a watcher woke the owner agent several times in a row and
//     nothing was done about it, or has found nothing for a long time;
//   - a watcher goes down or comes back;
//   - nothing started a review for Fallback (4 h).
//
// Bursts are merged: a review starts once the triggers have been quiet for
// Settle, and at most one every Debounce (15 min). Nothing here polls: the
// runner's loop already wakes on every change and once a second, and the
// review only compares that second with a deadline it keeps in memory.
// The review itself is a quiet wake like a watcher's finding, so it goes
// on in the owner agent's warm conversation when that is cheaper (FEN-420).

// WatchReviewConfig paces the watcher review.
type WatchReviewConfig struct {
	// Off turns the watcher review off.
	Off bool
	// Debounce is the least time between two reviews (15 min).
	Debounce time.Duration
	// Fallback starts a review when nothing else did for this long (4 h).
	Fallback time.Duration
	// Settle is how long a burst of triggers must be quiet before its
	// review starts (2 min); never later than Debounce after its first.
	Settle time.Duration
	// Streak is how many wakes in a row nothing was done about make a
	// watcher worth a look (3).
	Streak int
	// QuietFor: a watcher that woke the owner agent not once for this long
	// is worth a look (7 days).
	QuietFor time.Duration
}

func (c WatchReviewConfig) debounce() time.Duration { return orDuration(c.Debounce, 15*time.Minute) }
func (c WatchReviewConfig) fallback() time.Duration { return orDuration(c.Fallback, 4*time.Hour) }
func (c WatchReviewConfig) settle() time.Duration   { return orDuration(c.Settle, 2*time.Minute) }
func (c WatchReviewConfig) quietFor() time.Duration { return orDuration(c.QuietFor, 7*24*time.Hour) }
func (c WatchReviewConfig) streak() int {
	if c.Streak > 0 {
		return c.Streak
	}
	return 3
}

func orDuration(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// WatchReviewConfigFromEnv reads the queue service's settings:
// FENNEC_WATCHER_REVIEW=off, FENNEC_WATCHER_REVIEW_DEBOUNCE (15m),
// FENNEC_WATCHER_REVIEW_FALLBACK (4h), FENNEC_WATCHER_REVIEW_SETTLE (2m),
// FENNEC_WATCHER_REVIEW_STREAK (3), FENNEC_WATCHER_REVIEW_QUIET (168h).
func WatchReviewConfigFromEnv() WatchReviewConfig {
	var c WatchReviewConfig
	c.Off = strings.EqualFold(os.Getenv("FENNEC_WATCHER_REVIEW"), "off")
	for name, into := range map[string]*time.Duration{
		"FENNEC_WATCHER_REVIEW_DEBOUNCE": &c.Debounce,
		"FENNEC_WATCHER_REVIEW_FALLBACK": &c.Fallback,
		"FENNEC_WATCHER_REVIEW_SETTLE":   &c.Settle,
		"FENNEC_WATCHER_REVIEW_QUIET":    &c.QuietFor,
	} {
		if v := os.Getenv(name); v != "" {
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				*into = d
			} else {
				log.Printf("watcher review: ignoring %s=%q", name, v)
			}
		}
	}
	if v := os.Getenv("FENNEC_WATCHER_REVIEW_STREAK"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			c.Streak = n
		}
	}
	return c
}

// NextReview is when a project's next review is due, from its book: the
// pending triggers once they settled (at most Debounce after the first),
// never sooner than Debounce after the last review; with nothing pending,
// Fallback after the last review.
func (c WatchReviewConfig) NextReview(b board.WatcherBook) time.Time {
	if len(b.Pending) == 0 {
		return b.LastReview.Add(c.fallback())
	}
	// The person asked for one: now.
	for _, t := range b.Pending {
		if t.Kind == "manual" {
			return t.At
		}
	}
	first, last := b.Pending[0].At, b.Pending[0].At
	for _, t := range b.Pending[1:] {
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
	if gap := b.LastReview.Add(c.debounce()); gap.After(at) {
		at = gap
	}
	return at
}

// watchReview is the runner's in-memory side of the watcher review: each
// project's next deadline, and what the last look at its threads and
// watchers saw, to tell what changed.
type watchReview struct {
	mu   sync.Mutex
	next map[string]time.Time // zero: look at the book again
	// statuses: each project's threads' statuses when last looked at.
	statuses map[string]map[int]string
	// book: watchers.json's modification time when last read.
	book map[string]time.Time
	// pokes count each project's pokes, so a poke during a look isn't lost.
	pokes map[string]int
	// stamps: each project's ProjectStamp when its threads were last read.
	stamps map[string]string
	// agenda: each project's work-session state (FEN-471, agenda.go).
	agenda map[string]*agendaMem
}

func newWatchReview() *watchReview {
	return &watchReview{next: map[string]time.Time{}, statuses: map[string]map[int]string{}, book: map[string]time.Time{}, pokes: map[string]int{}, stamps: map[string]string{}}
}

// poke makes the next tick read the project's book again.
func (w *watchReview) poke(project string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.next[project] = time.Time{}
	w.pokes[project]++
	w.mu.Unlock()
}

// trigger queues triggers for a project's next review.
func (r Runner) trigger(project string, ts ...board.WatcherTrigger) {
	if r.Watch.Off || len(ts) == 0 {
		return
	}
	if err := r.Store.AddWatcherTriggers(project, ts...); err != nil {
		log.Printf("watcher review %s: %v", project, err)
		return
	}
	r.review.poke(project)
}

// tickReviews starts the reviews that are due. It reads nothing unless a
// project's deadline passed or something poked it.
func (r Runner) tickReviews(now time.Time, projects []string) {
	w := r.review
	if w == nil || r.Watch.Off {
		return
	}
	for _, p := range projects {
		w.mu.Lock()
		next, known := w.next[p]
		poked := w.pokes[p]
		w.mu.Unlock()
		if known && !next.IsZero() && now.Before(next) {
			continue
		}
		due, err := r.reviewIfDue(p, now)
		if err != nil {
			log.Printf("watcher review %s: %v", p, err)
			due = now.Add(time.Minute)
		}
		// FEN-451: the demand review keeps its own deadline in the same
		// map: the earlier of the two.
		if dd, err := r.demandIfDue(p, now); err != nil {
			log.Printf("demand review %s: %v", p, err)
			due = now.Add(time.Minute)
		} else if !dd.IsZero() && dd.Before(due) {
			due = dd
		}
		// FEN-475: the agenda alignment.
		if al, err := r.alignIfDue(p, now); err != nil {
			log.Printf("agenda alignment %s: %v", p, err)
			due = now.Add(time.Minute)
		} else if !al.IsZero() && al.Before(due) {
			due = al
		}
		w.mu.Lock()
		if w.pokes[p] == poked { // else a trigger came in meanwhile: read again
			w.next[p] = due
		}
		w.mu.Unlock()
	}
}

// reviewIfDue starts a project's review when it is due and returns when
// the next one is.
func (r Runner) reviewIfDue(project string, now time.Time) (time.Time, error) {
	cfg := r.Watch
	var (
		start   bool
		skipped bool
		taken   []board.WatcherTrigger
		next    time.Time
		ledger  map[string]board.WatcherLedger
		reviews []board.WatcherReview
	)
	statuses := r.watcherStatuses(project)
	first := false
	_, err := r.Store.ChangeLedger(project, func(b *board.WatcherBook) error {
		if b.LastReview.IsZero() {
			first = true
			// First look (a new project, or the first start with FEN-442):
			// the fallback counts from now, so a deploy doesn't start a
			// review in every project.
			b.LastReview = now
		}
		due := cfg.NextReview(*b)
		if now.Before(due) {
			next = due
			return nil
		}
		if len(b.Pending) == 0 {
			// The timer: raise the ledger's slow signals first; with none
			// and nothing new since the last review, don't call the model.
			r.quietSignals(b, statuses, now)
			if len(b.Pending) == 0 && !r.newSince(project, *b, b.LastReview) {
				b.LastReview = now
				b.Reviews = append(b.Reviews, board.WatcherReview{At: now, Triggers: []string{"timer"}, Outcome: "skipped", Done: now})
				skipped = true
				next = cfg.NextReview(*b)
				return nil
			}
			if len(b.Pending) == 0 {
				b.Pending = append(b.Pending, board.WatcherTrigger{At: now, Kind: "timer",
					Text: fmt.Sprintf("no review for %s", ago(now.Sub(b.LastReview)))})
			}
		}
		taken, b.Pending = b.Pending, nil
		b.LastReview = now
		b.Reviews = append(b.Reviews, board.WatcherReview{At: now, Triggers: board.WatcherTriggerKinds(taken), Outcome: "pending"})
		ledger = map[string]board.WatcherLedger{}
		for k, v := range b.Ledger {
			ledger[k] = *v
		}
		reviews = append([]board.WatcherReview(nil), b.Reviews...)
		start = true
		next = cfg.NextReview(*b)
		return nil
	})
	if err != nil {
		return now.Add(time.Minute), err
	}
	if skipped {
		log.Printf("watcher review %s: timer, nothing new since the last review; skipped without calling the model", project)
		r.reviewStatus(project, now, 0, true)
	} else if first && !start {
		r.reviewStatus(project, now, 0, false) // listed among the watchers from the start
	}
	if !start {
		return next, nil
	}
	logic, _ := r.Store.WatcherLogic(project)
	body := reviewBody(taken, statuses, ledger, reviews, now) + outcomeSection(logic, now)
	if _, err := r.Store.WakeOwner(project, board.OwnerWake{Ingestion: board.WatcherReviewName, Kind: "review",
		Finding: "watcher review", Count: len(taken)}, body); err != nil {
		return now.Add(time.Minute), err
	}
	log.Printf("watcher review %s: started (%s; %d bytes)", project, strings.Join(board.WatcherTriggerKinds(taken), ", "), len(body))
	r.reviewStatus(project, now, len(taken), true)
	return next, nil
}

// reviewStatus shows the watcher review among the watchers, as a watcher
// that is always well: the supervisor doesn't run it, the runner does.
func (r Runner) reviewStatus(project string, now time.Time, triggers int, ran bool) {
	st := ingestion.Status{Name: board.WatcherReviewName, Project: project, Title: "Trigger review",
		Cadence: r.Watch.fallback(), Health: ingestion.OK, Since: now}
	if ran {
		st.Last = &ingestion.Heartbeat{Started: now, At: now, OK: true, Items: triggers}
	}
	if f, err := r.Store.Ingestions(project); err == nil {
		for _, old := range f.Ingestions {
			if old.Name == st.Name {
				st.Since = old.Since
				if !ran {
					st.Last = old.Last
				}
				if !old.LastItems.IsZero() {
					st.LastItems = old.LastItems
				}
			}
		}
	}
	if triggers > 0 {
		st.LastItems = now
	}
	if err := r.Store.SetIngestionStatus(project, st); err != nil {
		log.Printf("watcher review %s: %v", project, err)
	}
}

// watcherStatuses are the project's watchers as last stored.
func (r Runner) watcherStatuses(project string) []ingestion.Status {
	f, err := r.Store.Ingestions(project)
	if err != nil {
		return nil
	}
	return f.Ingestions
}

// quietSignals raises "found nothing for long" for watchers that never
// woke the owner agent in QuietFor (the review itself aside), once per
// quiet spell.
func (r Runner) quietSignals(b *board.WatcherBook, statuses []ingestion.Status, now time.Time) {
	quiet := r.Watch.quietFor()
	for _, st := range statuses {
		if st.Name == board.WatcherReviewName {
			continue
		}
		key := "quiet:" + st.Name
		last := st.Since
		if l := b.Ledger[st.Name]; l != nil {
			if !l.Since.IsZero() && (last.IsZero() || l.Since.Before(last)) {
				last = l.Since
			}
			if l.LastFired.After(last) {
				last = l.LastFired
			}
		}
		if last.IsZero() || now.Sub(last) < quiet {
			b.ClearSignal(key)
			continue
		}
		b.RaiseSignal(key, board.WatcherTrigger{At: now, Kind: "quiet_long", Watcher: st.Name,
			Text: fmt.Sprintf("%s has not woken you for %s", st.Name, ago(now.Sub(last)))})
	}
}

// newSince reports whether anything happened in the project since t: a
// channel message, a thread update, a watcher wake.
func (r Runner) newSince(project string, b board.WatcherBook, t time.Time) bool {
	for _, l := range b.Ledger {
		if l.LastFired.After(t) || l.LastActed.After(t) || l.LastAnswer.After(t) {
			return true
		}
	}
	if c, err := r.Store.Main(project); err == nil {
		if n := len(c.Messages); n > 0 && c.Messages[n-1].At.After(t) {
			return true
		}
	}
	if list, err := r.Store.Requests(project); err == nil {
		for _, s := range list {
			if s.Updated.After(t) {
				return true
			}
		}
	}
	return false
}

// noteThreadChanges compares a project's threads with the last look and
// queues triggers for those that were done, failed, sent back or stalled
// (a done or reviewed thread reporting a release or deploy is a release).
// The first look only remembers.
func (r Runner) noteThreadChanges(project, key string) {
	w := r.review
	if w == nil || r.Watch.Off {
		return
	}
	// Someone else's write (a proposal answered from a client) to the
	// book: look at it again.
	if info, err := os.Stat(r.Store.LedgerFile(project)); err == nil {
		w.mu.Lock()
		if !info.ModTime().Equal(w.book[project]) {
			w.book[project] = info.ModTime()
			w.next[project] = time.Time{}
			w.pokes[project]++
		}
		w.mu.Unlock()
	}
	// The threads are read only when they changed.
	stamp := r.Store.ProjectStamp(project)
	w.mu.Lock()
	same := w.stamps[project] == stamp
	w.stamps[project] = stamp
	w.mu.Unlock()
	if same {
		return
	}
	list, err := r.Store.Requests(project)
	if err != nil {
		return
	}
	w.mu.Lock()
	old, known := w.statuses[project]
	now := make(map[int]string, len(list))
	for _, s := range list {
		now[s.Number] = s.Status
	}
	w.statuses[project] = now
	w.mu.Unlock()
	if !known {
		return
	}
	var ts []board.WatcherTrigger
	for _, s := range list {
		was := old[s.Number] // "" for a thread new since the last look
		if was == s.Status {
			continue
		}
		ref := fmt.Sprintf("%s-%d", key, s.Number)
		title := oneLine(s.Title, 80)
		latest := ""
		if s.Latest != nil {
			latest = s.Latest.Body
		}
		switch {
		case (s.Status == board.Resolved || s.Status == board.Review) && releaseWords.MatchString(latest):
			ts = append(ts, board.WatcherTrigger{Kind: "release", Ref: ref, Text: ref + " reported a release or deploy: " + title})
		case s.Status == board.Resolved:
			ts = append(ts, board.WatcherTrigger{Kind: "thread_done", Ref: ref, Text: ref + " done: " + title})
		case s.Status == board.Failed:
			ts = append(ts, board.WatcherTrigger{Kind: "thread_failed", Ref: ref, Text: ref + " failed: " + title})
		case s.Status == board.Unknown:
			ts = append(ts, board.WatcherTrigger{Kind: "thread_stalled", Ref: ref, Text: ref + " stopped without reporting: " + title})
		case was == board.Review && (s.Status == board.Working || s.Status == board.NeedsYou):
			ts = append(ts, board.WatcherTrigger{Kind: "thread_sent_back", Ref: ref, Text: ref + " was sent back after review: " + title})
			r.sentBack(project, ref, s.Number)
		}
	}
	r.trigger(project, ts...)
	// FEN-451: a thread done, failed or sent back may leave demand behind.
	r.demandTrigger(project, ts...)
}

// releaseWords find a release or deploy in a thread's report.
var releaseWords = regexp.MustCompile(`(?i)\b(released?|releasing|deploy(ed|ing|s)?|testflight|app store|rolled out|shipped)\b|发布|上线|部署|发版`)

// noteTaken queues the triggers among messages handed to the owner agent:
// a watcher finding a thread stuck, and the person asking again what they
// asked before. c is the channel they were taken from.
func (r Runner) noteTaken(project string, c board.MainChannel, taken []board.MainMessage) {
	if r.review == nil || r.Watch.Off {
		return
	}
	var ts []board.WatcherTrigger
	for _, m := range taken {
		if m.Quiet && m.Wake != nil && m.Wake.Kind == "stuck" {
			ts = append(ts, board.WatcherTrigger{Kind: "thread_stuck", Watcher: m.Wake.Ingestion, Ref: m.Wake.Ref,
				Text: m.Wake.Ref + " " + m.Wake.Finding})
		}
		if m.System || m.Agent || m.Quiet {
			continue
		}
		r.feedbackFrom(project, c, m)
		// FEN-451: the person's word in the channel may carry demand.
		r.demandTrigger(project, board.WatcherTrigger{At: m.At, Kind: "feedback", Ref: fmt.Sprintf("#%d", m.ID)})
		if prev, ok := askedBefore(c, m); ok {
			ts = append(ts, board.WatcherTrigger{Kind: "repeat_question", Ref: fmt.Sprintf("#%d", m.ID),
				Text: fmt.Sprintf("the person asked again (#%d, %s) what they asked in #%d (%s): %s",
					m.ID, stamp(m.At, r.zone(project), "01-02 15:04"), prev.ID, stamp(prev.At, r.zone(project), "01-02 15:04"), oneLine(m.Body, 160))})
		}
	}
	r.trigger(project, ts...)
}

// Repeat questions: the person's message is close to one of their own
// earlier ones (asked at least repeatGap before, within repeatWindow).
const (
	repeatGap     = 30 * time.Minute
	repeatWindow  = 14 * 24 * time.Hour
	repeatMin     = 4   // tokens, for a message to count
	repeatOverlap = 0.5 // Jaccard of their tokens
)

// askedBefore finds the person's earlier message that m repeats: the same
// words (Jaccard over words and CJK character pairs), or a question about
// the same thread.
func askedBefore(c board.MainChannel, m board.MainMessage) (board.MainMessage, bool) {
	mine := tokens(m.Body)
	if len(mine) < repeatMin {
		return board.MainMessage{}, false
	}
	refs := threadRefs.FindAllString(m.Body, -1)
	question := isQuestion(m.Body)
	for i := len(c.Messages) - 1; i >= 0; i-- {
		p := c.Messages[i]
		if p.ID >= m.ID || p.System || p.Agent || p.Quiet || p.Author != m.Author {
			continue
		}
		age := m.At.Sub(p.At)
		if age < repeatGap {
			continue
		}
		if age > repeatWindow {
			break
		}
		if jaccard(mine, tokens(p.Body)) >= repeatOverlap {
			return p, true
		}
		if question && isQuestion(p.Body) && len(refs) > 0 {
			for _, ref := range threadRefs.FindAllString(p.Body, -1) {
				if ref == refs[0] {
					return p, true
				}
			}
		}
	}
	return board.MainMessage{}, false
}

var threadRefs = regexp.MustCompile(`\b[A-Z][A-Z0-9]{0,5}-\d+\b`)

func isQuestion(s string) bool {
	return strings.ContainsAny(s, "?？") || strings.Contains(s, "吗") || strings.Contains(s, "怎么") || strings.Contains(s, "什么")
}

// tokens are a message's lower-cased words, and its CJK characters as
// overlapping pairs (Chinese has no spaces).
func tokens(s string) map[string]bool {
	out := map[string]bool{}
	var word []rune
	var han []rune
	flush := func() {
		if len(word) > 1 {
			out[string(word)] = true
		}
		word = word[:0]
		if len(han) == 1 {
			out[string(han)] = true
		}
		for i := 0; i+1 < len(han); i++ {
			out[string(han[i:i+2])] = true
		}
		han = han[:0]
	}
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.Is(unicode.Han, r):
			if len(word) > 0 {
				w := han
				han = nil
				flush()
				han = w
			}
			han = append(han, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if len(han) > 0 {
				w := word
				word = nil
				flush()
				word = w
			}
			word = append(word, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

func jaccard(a, b map[string]bool) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	both := 0
	for k := range a {
		if b[k] {
			both++
		}
	}
	return float64(both) / float64(len(a)+len(b)-both)
}

// reviewBody is the review's quiet wake: why now, each watcher with its
// ledger, and how the last reviews ended. Short: the instructions are in
// the system prompt, which is cached.
func reviewBody(taken []board.WatcherTrigger, statuses []ingestion.Status, ledger map[string]board.WatcherLedger, reviews []board.WatcherReview, now time.Time) string {
	var b strings.Builder
	b.WriteString("## Watcher review\n\nWhy now:\n")
	sort.SliceStable(taken, func(i, j int) bool { return taken[i].At.Before(taken[j].At) })
	for _, t := range taken {
		text := t.Text
		if text == "" {
			text = strings.TrimSpace(t.Watcher + " " + t.Ref)
		}
		fmt.Fprintf(&b, "- %s: %s\n", t.Kind, oneLine(text, 240))
	}
	b.WriteString("\nWatchers (fired = woke you; acted = you did something about it; proposals accepted/rejected; ignored = wakes in a row with nothing done):\n")
	names := map[string]bool{}
	for _, st := range statuses {
		names[st.Name] = true
		writeLedgerLine(&b, st.Name, st.Title, st.Cadence, string(st.Health), ledger[st.Name], now)
	}
	var gone []string
	for name := range ledger {
		if !names[name] {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	for _, name := range gone {
		writeLedgerLine(&b, name, "", 0, "retired", ledger[name], now)
	}
	var past []string
	for i := len(reviews) - 2; i >= 0 && len(past) < 3; i-- { // the last one is this review
		rv := reviews[i]
		past = append(past, fmt.Sprintf("%s %s (%s)", ago(now.Sub(rv.At)), rv.Outcome, strings.Join(rv.Triggers, ", ")))
	}
	if len(past) > 0 {
		fmt.Fprintf(&b, "\nEarlier reviews: %s ago.\n", strings.Join(past, "; "))
	}
	return b.String()
}

func writeLedgerLine(b *strings.Builder, name, title string, cadence time.Duration, health string, l board.WatcherLedger, now time.Time) {
	fmt.Fprintf(b, "- %s", name)
	if title != "" {
		fmt.Fprintf(b, " (%s", title)
		if cadence > 0 {
			fmt.Fprintf(b, ", every %s", shortDuration(cadence))
		}
		b.WriteString(")")
	}
	if health != "" && health != string(ingestion.OK) {
		fmt.Fprintf(b, " [%s]", health)
	}
	fmt.Fprintf(b, ": fired %d, acted %d, accepted %d, rejected %d, ignored %d", l.Fired, l.Acted, l.Accepted, l.Rejected, l.Ignored)
	if w := l.Weight; w > 0 && (w < 1 || l.Level != "" || len(l.Feedback) > 0) {
		fmt.Fprintf(b, ", weight %.0f%%", w*100)
		if l.Level != "" {
			fmt.Fprintf(b, " (%s", l.Level)
			if l.Held > 0 {
				fmt.Fprintf(b, ", %d wakes held", l.Held)
			}
			b.WriteString(")")
		}
		if n := len(l.Feedback); n > 0 {
			f := l.Feedback[n-1]
			fmt.Fprintf(b, ", last feedback %s %+.1f", f.Kind, f.Value)
		}
	}
	if !l.LastFired.IsZero() {
		fmt.Fprintf(b, ", last fired %s ago", ago(now.Sub(l.LastFired)))
	} else if !l.Since.IsZero() {
		fmt.Fprintf(b, ", never fired in %s", ago(now.Sub(l.Since)))
	}
	b.WriteString("\n")
}

func shortDuration(d time.Duration) string { return board.LogicSpan(d).String() }

// writeLedger is the ledger in the ingestion tool's status.
func writeLedger(b *strings.Builder, book board.WatcherBook, statuses []ingestion.Status, now time.Time) {
	if len(book.Ledger) == 0 {
		return
	}
	b.WriteString("## Ledger\n")
	for _, st := range statuses {
		if l := book.Ledger[st.Name]; l != nil {
			writeLedgerLine(b, st.Name, "", 0, "", *l, now)
		}
	}
	b.WriteString("\n")
}

// Credit is which watchers a run did something about (FEN-442).
type Credit struct {
	mu       sync.Mutex
	watchers map[string]bool
	trig     func(...board.WatcherTrigger)
}

func (r Runner) newCredit(project string) *Credit {
	return &Credit{watchers: map[string]bool{}, trig: func(ts ...board.WatcherTrigger) { r.trigger(project, ts...) }}
}

// give credits a watcher: the run did something about its wake.
func (c *Credit) give(watcher string) {
	if c == nil || watcher == "" {
		return
	}
	c.mu.Lock()
	c.watchers[watcher] = true
	c.mu.Unlock()
}

func (c *Credit) has(watcher string) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.watchers[watcher]
}

func (c *Credit) trigger(ts ...board.WatcherTrigger) {
	if c != nil && c.trig != nil {
		c.trig(ts...)
	}
}

// wakesOf are the watchers' wakes among messages.
func wakesOf(messages []board.MainMessage) []board.OwnerWake {
	var out []board.OwnerWake
	for _, m := range messages {
		if m.Quiet && m.Wake != nil && m.Wake.Ingestion != "" {
			out = append(out, *m.Wake)
		}
	}
	return out
}

// settleLedger records, at the end of a run, what it made of each watcher
// wake it was given: acted on or not. A wake counts as acted on when the
// run did something about it in particular (a thread action on the thread
// it found, a restart of the watcher), or when the run was woken by
// watchers alone and did anything at all. A watcher review is acted on
// when it changed anything (posted proposals); its outcome is recorded.
func (r Runner) settleLedger(project string, a *run, wakes []board.OwnerWake, onlyWatchers bool) {
	if len(wakes) == 0 {
		return
	}
	for _, w := range wakes {
		if w.Kind == "demand" {
			// FEN-451: how the demand review ended.
			if err := r.Store.FinishDemandRun(project, a.actions); err != nil {
				log.Printf("demand review %s: %v", project, err)
			}
			if _, err := r.Store.LedgerActed(project, w.Ingestion, len(a.actions) > 0, 0); err != nil {
				log.Printf("watcher ledger %s: %v", project, err)
			}
			continue
		}
		if w.Kind == "align" {
			// FEN-475: the ask is recorded when it starts; the card is
			// the outcome.
			continue
		}
		if w.Kind == "agenda" {
			// FEN-471: how the work session ended.
			if err := r.Store.FinishAgendaSession(project, a.actions); err != nil {
				log.Printf("work session %s: %v", project, err)
			}
			continue
		}
		if w.Kind == "review" {
			if err := r.Store.FinishWatcherReview(project, a.actions); err != nil {
				log.Printf("watcher review %s: %v", project, err)
			}
			if _, err := r.Store.LedgerActed(project, w.Ingestion, len(a.actions) > 0, 0); err != nil {
				log.Printf("watcher ledger %s: %v", project, err)
			}
			if len(a.actions) == 0 {
				log.Printf("watcher review %s: no conclusion; recorded in the ledger only", project)
			}
			continue
		}
		acted := a.tools.Credit.has(w.Ingestion) || (onlyWatchers && a.acted)
		raised, err := r.Store.LedgerActed(project, w.Ingestion, acted, r.Watch.streak())
		if err != nil {
			log.Printf("watcher ledger %s: %v", project, err)
		}
		if raised {
			r.review.poke(project)
		}
	}
}

// allQuiet reports whether messages are only watchers' wakes.
func allQuiet(messages []board.MainMessage) bool {
	for _, m := range messages {
		if !m.Quiet {
			return false
		}
	}
	return true
}

// actionName is a tool call as tool:action, e.g. "thread:follow_up".
func actionName(name string, raw []byte) string {
	var in struct{ Action string }
	if json.Unmarshal(raw, &in) == nil && in.Action != "" {
		return name + ":" + in.Action
	}
	return name
}

// outcomeSection is, for each watcher with versioned logic or outcomes,
// its logic in force, its outcomes per version and the latest clear ones
// with their context, for a diagnosis.
func outcomeSection(f board.WatcherLogicFile, now time.Time) string {
	watchers := map[string]bool{}
	for name := range f.Logic {
		watchers[name] = true
	}
	for _, o := range f.Outcomes {
		watchers[o.Watcher] = true
	}
	if len(watchers) == 0 {
		return ""
	}
	var names []string
	for n := range watchers {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("\nWhat the watchers' actions led to (outcomes judged from the sessions: positive = it really was stuck; negative = it interrupted work; unclear = can't tell, don't build on it):\n")
	for _, name := range names {
		active := 1
		desc := ""
		if h := f.Logic[name]; h != nil {
			active = h.Active
			if v, ok := h.ActiveLogic(); ok {
				var l board.PatrolLogic
				if json.Unmarshal(v.Logic, &l) == nil {
					desc = l.Describe()
				}
			}
		} else if name == "board-patrol" {
			desc = board.DefaultPatrolLogic.Describe()
		}
		fmt.Fprintf(&b, "- %s logic v%d", name, active)
		if desc != "" {
			fmt.Fprintf(&b, ": %s", desc)
		}
		b.WriteString("\n")
		tally := f.Tally(name)
		var versions []int
		for v := range tally {
			versions = append(versions, v)
		}
		sort.Ints(versions)
		for _, v := range versions {
			t := tally[v]
			fmt.Fprintf(&b, "  v%d: %d positive, %d negative, %d unclear, %d waiting\n", v, t.Positive, t.Negative, t.Unclear, t.Pending)
		}
		shown := 0
		for i := len(f.Outcomes) - 1; i >= 0 && shown < 6; i-- {
			o := f.Outcomes[i]
			if o.Watcher != name || (o.Verdict != board.OutcomePositive && o.Verdict != board.OutcomeNegative) {
				continue
			}
			shown++
			running := "nothing running"
			if o.Running != "" {
				running = "running " + oneLine(o.Running, 80)
			}
			fmt.Fprintf(&b, "  %s v%d %s %s (%s ago): %s %d min silent, %s, thread %q; %s\n", o.Verdict, o.Version, o.Ref, o.Verb,
				ago(now.Sub(o.At)), o.Kind, o.Gap, running, oneLine(o.Title, 60), oneLine(o.Why, 160))
		}
	}
	return b.String()
}

// onlyReview reports whether the quiet wakes among messages are all
// watcher reviews.
func onlyReview(messages []board.MainMessage) bool {
	n := 0
	for _, m := range messages {
		if m.Quiet && m.Wake != nil {
			if m.Wake.Kind != "review" && m.Wake.Kind != "demand" && m.Wake.Kind != "agenda" && m.Wake.Kind != "align" {
				return false
			}
			n++
		}
	}
	return n > 0
}

// reviewGuide is the system prompt's part on watcher reviews (FEN-442).
// Proposals go on FEN-441's cards through its watcher tool; a build
// without that tool asks for them in a post instead. Either way the text
// is the same for every run of a build, so the prompt's prefix stays
// cached.
const reviewGuide = `Watcher review: now and then the watcher review wakes you (a "## Watcher review" finding) with why it started (threads done, failed, sent back, stuck or nudged; a release; the person asking the same thing again or rejecting a proposal; a watcher ignored several times in a row, quiet for long, down or back; or the timer), each watcher's ledger (fired = woke you, acted = you did something about it, proposals accepted and rejected, ignored = wakes in a row with nothing done) and what its actions led to. From that evidence only, answer three questions:
- Add: what the person had to chase twice or more, or a done thread that needs a check later (e.g. idle CPU 24 h after a release): start a watcher (it needs no approval; the person can stop it).
- Adjust: a noisy watcher (fires much, rarely acted on, ignored in a row) or one that missed something. When a watcher's actions turned out negative (it interrupted work), find out why its judgment was wrong (ingestion action=outcomes: what was running, the thread, the gap, the agent's answer) and change its logic, not only a number: e.g. tell "a command is still running" from "nothing is running", or give threads with naturally long gaps (profiling, long builds) their own wait. Decide on several clear outcomes (at least 5), never on one, and never on unclear ones. Propose the new logic with the watcher tool (action=update with logic): the person approves it on a card, it becomes a new version and the old ones are kept, so going back is proposing an old version again. When the fix needs code the logic can't express, file a thread instead. Once a new version has its own outcomes, compare it with the one before and propose going back if it did worse.
- Make it standing: when a done thread fixed something that will happen again (a failing build or check, a crash, a slow or costly path, a full disk, a broken page), or the same kind of thread was filed twice or more, make the one-off request standing so the person never has to ask again: create a watcher with from (that thread) and fix (it files a thread to fix each new failure by itself, and skips a failure a thread already works on), its script the cheapest check that sees the failure and fires with what the fixing agent needs (links, failing names), keyed so one failure files once. Its why says, in the person's words, what it learned, e.g. "You had me fix the build (KEY-12): from now on, when it breaks I file the fix myself." Skip what can't recur (a one-time migration, a copy change).
- Retire: a watcher whose subject is gone, or that found nothing useful for long.
Weight: the person's reactions to what a watcher led to set its weight (shown in the ledger). Low weight makes it quiet (its wakes come hushed: post nothing about them yourself), then rare, then paused; resume it (ingestion action=resume) only when the person asks. A watcher the person keeps reacting badly to is a candidate to adjust or retire.
Write each lesson you draw with ingestion action=lesson and its evidence (e.g. "6 of the last 8 nudges interrupted a running build"). Never start or propose what the person stopped or rejected before (their reasons are in the project's knowledge). With no conclusion, end without posting and without changing anything: the review is only recorded in the ledger. Never show the person the ledger itself; a proposal card says why.
`

// reviewWithoutCards replaces the proposal steps when the watcher tool is
// missing.
var reviewWithoutCards = strings.NewReplacer(
	"start a watcher (it needs no approval; the person can stop it).", "say in one short post what watcher you would add and why.",
	"Propose the new logic with the watcher tool (action=update with logic): the person approves it on a card, it becomes a new version and the old ones are kept, so going back is proposing an old version again.", "Describe the new logic in one short post for the person to approve (proposal cards are not available in this build).",
	"propose going back if it did worse.", "say so if it did worse.",
)

// withReviewGuide puts the watcher review's part before the prompt's last
// paragraph.
func withReviewGuide(prompt string) string {
	guide := reviewGuide + demandGuide + agendaGuide + agendaAlignGuide
	if !hasTool("watcher") {
		guide = reviewWithoutCards.Replace(guide)
	}
	const before = "\nWhen the person answers a thread's question here"
	// FEN-484: the agenda's section titles and format rules are filled in
	// from one place (board.AgendaHeads, board.AgendaFormat).
	if i := strings.LastIndex(prompt, before); i >= 0 {
		return board.AgendaText(prompt[:i] + "\n" + guide + prompt[i:])
	}
	return board.AgendaText(prompt + "\n\n" + guide)
}

// hasTool reports whether the owner agent has a tool by that name.
func hasTool(name string) bool {
	for _, t := range ownerTools {
		if f, ok := t["function"].(map[string]any); ok && f["name"] == name {
			return true
		}
	}
	return false
}

// The person's feedback on watchers' work, as the weight counts it
// (FEN-442). All from what is already there: a reply quoting a message a
// watcher caused, the person moving on past one without a word, a thread a
// watcher nudged being sent back after review.

// noiseWords: the person calls what a watcher caused noise.
var noiseWords = regexp.MustCompile(`(?i)\b(noise|noisy|spam|useless|annoying|unnecessary|not needed|don't need|no need|stop (it|this|that|nudging|telling|pinging))\b|没用|别再|不用|不需要|烦|多余|噪音|别提醒|不要再|没必要`)

// feedbackFrom reads a person's message m for feedback about the watchers
// behind the owner agent's earlier posts: a quote reply to one is
// feedback on it (noise, or engaging with it); a reply posted after one
// without quoting it or naming its thread ignores it, a weak negative.
func (r Runner) feedbackFrom(project string, c board.MainChannel, m board.MainMessage) {
	byID := map[int]board.MainMessage{}
	prevPerson := 0
	for _, x := range c.Messages {
		byID[x.ID] = x
		if x.ID < m.ID && !x.Agent && !x.System && !x.Quiet {
			prevPerson = x.ID
		}
	}
	quoted := 0
	if m.Quote != nil {
		quoted = m.Quote.ID
		if q, ok := byID[quoted]; ok && q.Agent {
			for _, w := range q.Watchers {
				kind, value := "replied", 1.0
				if noiseWords.MatchString(m.Body) {
					kind, value = "said_noise", -1
				}
				r.feedback(project, w, kind, value, fmt.Sprintf("#%d on #%d: %s", m.ID, quoted, oneLine(m.Body, 120)))
			}
		}
	}
	refs := threadRefs.FindAllString(m.Body, -1)
	for _, x := range c.Messages {
		if x.ID <= prevPerson || x.ID >= m.ID || !x.Agent || len(x.Watchers) == 0 || x.ID == quoted {
			continue
		}
		named := false
		for _, ref := range threadRefs.FindAllString(x.Body, -1) {
			for _, mine := range refs {
				named = named || ref == mine
			}
		}
		for _, w := range x.Watchers {
			if named {
				r.feedback(project, w, "replied", 1, fmt.Sprintf("#%d answers #%d", m.ID, x.ID))
			} else {
				r.feedback(project, w, "ignored", -0.5, fmt.Sprintf("#%d went past #%d", m.ID, x.ID))
			}
		}
	}
}

// sentBack: a thread a watcher nudged in the last two days was sent back
// after review; that watcher's work counts against it.
func (r Runner) sentBack(project, ref string, number int) {
	f, err := r.Store.WatcherLogic(project)
	if err != nil {
		return
	}
	cut := r.now().Add(-48 * time.Hour)
	seen := map[string]bool{}
	for i := len(f.Outcomes) - 1; i >= 0; i-- {
		o := f.Outcomes[i]
		if o.Number == number && o.At.After(cut) && !seen[o.Watcher] {
			seen[o.Watcher] = true
			r.feedback(project, o.Watcher, "sent_back", -1, ref+" was sent back after it nudged it")
		}
	}
}

func (r Runner) feedback(project, watcher, kind string, value float64, detail string) {
	if _, err := r.Store.LedgerFeedback(project, watcher, kind, value, detail); err != nil {
		log.Printf("watcher ledger %s: %v", project, err)
	}
	r.review.poke(project)
}
