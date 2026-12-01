package board

import (
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Standing fixes (#546). The person asks once for something that will come
// back ("fix CI", "fix the crash", "bring idle CPU down", "free the disk");
// the owner agent makes it standing: a watcher (the sensor) with a Fix rule.
// When the watcher fires, the queue service files a thread to fix what it
// saw, without waking the owner agent and without asking the person. The
// channel hears nothing (#572): the filing is in the trigger's activity,
// the thread records the trigger (#570), and the owner agent closes it and
// sums the day up at most once. A failure that a thread of this watcher is
// still working on is not filed again; one that comes back after its
// thread was done is filed again, naming that thread; one fixed
// FixRootAfter times that comes back once more is raised as demand for a
// fix at the root instead (#574).
//
// The watcher's command prints one failure per line, then the count (as
// every command watcher does). A line may carry a link after a tab:
// "check-english: desktop/src/app/segment_slide.rs:14\thttps://…/runs/1".
// The part before the tab identifies the failure.

// FixRule makes a watcher a standing fix.
type FixRule struct {
	// Title of the threads it files, in the person's language, e.g.
	// "Fix CI on main".
	Title string `json:"title"`
	// Brief tells the fixing agent what to do, beyond the failures listed.
	Brief string `json:"brief,omitempty"`
	// Known are failures already known when it was made (e.g. reported by
	// agents in their threads): its first thread includes them.
	Known []string `json:"known,omitempty"`
}

func (f *FixRule) normalize() error {
	f.Title = strings.TrimSpace(f.Title)
	f.Brief = strings.TrimSpace(f.Brief)
	if f.Title == "" || utf8.RuneCountInString(f.Title) > 80 || strings.ContainsAny(f.Title, "\r\n") {
		return errors.New("fix.title: one short line, at most 80 characters")
	}
	if utf8.RuneCountInString(f.Brief) > 4000 {
		return errors.New("fix.brief: at most 4000 characters")
	}
	var known []string
	for _, k := range f.Known {
		if k = strings.TrimSpace(k); k != "" {
			known = append(known, oneLine(k, 300))
		}
	}
	if len(known) > 10 {
		return errors.New("fix.known: at most 10")
	}
	f.Known = known
	return nil
}

// FixRecord is a thread a fix watcher filed for one failure.
type FixRecord struct {
	// Sig identifies the failure (FixSignature of its line).
	Sig    string    `json:"sig"`
	Line   string    `json:"line"`
	Number int       `json:"number"`
	At     time.Time `json:"at"`
}

// FixFailure is one failure a fix watcher saw.
type FixFailure struct {
	Line string // as printed, without the link
	Link string
	Sig  string
	// Known: from FixRule.Known, not from the check.
	Known bool
}

// FixResult is what one firing did.
type FixResult struct {
	// Filed is the new thread (0: none).
	Filed int
	// New are the failures it was filed for; Covered, those a thread of
	// the watcher still works on (failure line → thread number).
	New     []FixFailure
	Covered map[string]int
	// Again: failures that came back after their thread was done (line →
	// that thread).
	Again map[string]int
	// Root: failures that keep coming back, raised as demand for a fix at
	// the root instead of another thread (#574).
	Root []FixFailure
}

// FixRootAfter: a failure fixed in this many threads that comes back again
// is raised as demand for a root-cause fix instead of being filed again.
const FixRootAfter = 2

// rootCause raises a failure that keeps coming back as a demand candidate
// (source recur) and asks for a demand review. It reports whether the
// failure is (still) waiting there; false when the person rejected the
// root-cause idea or it was dropped, so it is filed as before.
func (s Store) rootCause(project string, w Watcher, x FixFailure, numbers []int) bool {
	p, err := s.Project(project)
	if err != nil {
		return false
	}
	sum := FixSignature(x.Sig)
	if len(sum) > 60 {
		sum = sum[:60]
	}
	key := "root:" + w.Name + ":" + sum
	now := s.now()
	waiting := false
	_, err = s.ChangeDemand(project, func(d *DemandBook) error {
		if c := d.Candidates[key]; c != nil {
			switch c.State {
			case DemandRejected, DemandDropped:
				return nil
			case DemandAccepted:
				// Its root-cause thread: waiting while that is open.
				if n, ok := refNumberOf(strings.TrimPrefix(c.Note, "thread #"), ""); ok {
					if r, err := s.Request(project, n); err == nil && r.Status == Resolved {
						return nil
					}
				}
			}
			waiting = true
			return nil
		}
		c := &DemandCandidate{Key: key, Source: DemandRecur, Title: oneLine(x.Line, 80), First: now, Last: now,
			Terms: []string{strings.ToLower(w.Name)}}
		for _, n := range numbers {
			c.Evidence = append(c.Evidence, DemandEvidence{Ref: fmt.Sprintf("%s-%d", p.Key, n), At: now,
				Text: fmt.Sprintf("fixed here, then the trigger %s saw it again: %s", w.Name, oneLine(x.Line, 160))})
		}
		d.Candidates[key] = c
		d.Pending = append(d.Pending, WatcherTrigger{At: now, Kind: "fix_recurring", Watcher: w.Name, Text: oneLine(x.Line, 200)})
		waiting = true
		return nil
	})
	return err == nil && waiting
}

var (
	fixVolatile = regexp.MustCompile(`(?i)https?://\S+|\b[0-9a-f]{12,40}\b|\b\d{4}-\d\d-\d\dT[\d:.]+Z?\b|#\d+|\b\d+(\.\d+)?(ms|s)\b`)
	fixSpaces   = regexp.MustCompile(`\s+`)
)

// FixSignature is what identifies a failure across checks: its line
// without links, commit hashes, run numbers, times and durations.
func FixSignature(line string) string {
	s := fixVolatile.ReplaceAllString(line, "")
	return strings.ToLower(strings.TrimSpace(fixSpaces.ReplaceAllString(s, " ")))
}

// ParseFixOutput reads a fix watcher's output: one failure per line, the
// count last (dropped), blank lines ignored.
func ParseFixOutput(out string) []FixFailure {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if n := len(lines); n > 0 {
		last := strings.TrimSpace(lines[n-1])
		if _, err := strconv.Atoi(last); err == nil || strings.HasPrefix(last, "{") {
			lines = lines[:n-1]
		}
	}
	var list []FixFailure
	seen := map[string]bool{}
	for _, l := range lines {
		text, link, _ := strings.Cut(l, "\t")
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		sig := FixSignature(text)
		if sig == "" || seen[sig] {
			continue
		}
		seen[sig] = true
		list = append(list, FixFailure{Line: oneLine(text, 300), Link: strings.TrimSpace(link), Sig: sig})
	}
	return list
}

// FileFix is a fix watcher firing: it files one thread for the failures
// in out that no open thread of the watcher works on, records them, and
// says so in the channel. With nothing new it does nothing.
func (s Store) FileFix(project, name, out string) (FixResult, error) {
	return s.FileFixDetail(project, name, out, "")
}

// FileFixDetail is FileFix with what the trigger reported beyond the
// failures (FEN-458: a script's fire detail, e.g. the failed run's jobs and
// log lines), handed to the fixing agent as it is.
func (s Store) FileFixDetail(project, name, out, detail string) (FixResult, error) {
	res := FixResult{Covered: map[string]int{}, Again: map[string]int{}}
	f, err := s.Watchers(project)
	if err != nil {
		return res, err
	}
	w := f.Find(name)
	if w == nil || w.Fix == nil {
		return res, fmt.Errorf("%w: %q is not a fix watcher", ErrInvalid, name)
	}
	failures := ParseFixOutput(out)
	if len(w.Stats.Fixes) == 0 {
		// The first firing also takes what was known when it was made.
		have := map[string]bool{}
		for _, x := range failures {
			have[x.Sig] = true
		}
		for _, k := range w.Fix.Known {
			if sig := FixSignature(k); sig != "" && !have[sig] {
				have[sig] = true
				failures = append(failures, FixFailure{Line: k, Sig: sig, Known: true})
			}
		}
	}
	if len(failures) == 0 {
		return res, nil
	}
	latest := map[string]FixRecord{}
	threads := map[string][]int{} // sig → the threads filed for it
	for _, r := range w.Stats.Fixes {
		if old, ok := latest[r.Sig]; !ok || r.At.After(old.At) {
			latest[r.Sig] = r
		}
		if !slices.Contains(threads[r.Sig], r.Number) {
			threads[r.Sig] = append(threads[r.Sig], r.Number)
		}
	}
	// The one-off request it was learned from still being worked on covers
	// everything: the trigger takes over once that thread is done.
	if p, err := s.Project(project); err == nil && w.From != "" {
		n, ok := refNumberOf(w.From, p.Key)
		if req, err := s.Request(project, n); ok && err == nil && req.Status != Resolved {
			for _, x := range failures {
				res.Covered[x.Line] = n
			}
			return res, nil
		}
	}
	for _, x := range failures {
		r, ok := latest[x.Sig]
		if ok {
			req, err := s.Request(project, r.Number)
			switch {
			case err == nil && req.Status != Resolved:
				res.Covered[x.Line] = r.Number
				continue
			case err == nil && len(threads[x.Sig]) >= FixRootAfter:
				// #574: fixed again and again: not another report but
				// demand to fix it at the root.
				if s.rootCause(project, *w, x, threads[x.Sig]) {
					res.Root = append(res.Root, x)
					continue
				}
				res.Again[x.Line] = r.Number
			case err == nil:
				res.Again[x.Line] = r.Number
			}
		}
		res.New = append(res.New, x)
	}
	if len(res.New) == 0 {
		return res, nil
	}
	// FEN-442's weight: a fix watcher the person keeps reacting badly to
	// files less, then nothing (held, like a wake).
	if deliver, _ := s.wakeGate(project, name); !deliver {
		res.New = nil
		return res, nil
	}
	p, err := s.Project(project)
	if err != nil {
		return res, err
	}
	title := w.Fix.Title
	if len(res.New) == 1 {
		title = oneLine(title+": "+res.New[0].Line, maxTitle)
	}
	req, err := s.CreateRequest(project, s.fixAuthor(project, w.From, p.Key), title, fixBody(*w, res, p.Key, s.now(), detail))
	if err != nil {
		return res, fmt.Errorf("file the fix: %w", err)
	}
	res.Filed = req.Number
	if err := s.SetRequestTrigger(project, req.Number, name); err != nil {
		log.Printf("fix watcher %s/%s: trigger: %v", project, name, err)
	}
	now := s.now()
	if _, err := s.changeWatchers(project, func(f *WatcherFile) error {
		cur := f.Find(name)
		if cur == nil {
			return nil
		}
		for _, x := range res.New {
			cur.Stats.Fixes = append(cur.Stats.Fixes, FixRecord{Sig: x.Sig, Line: x.Line, Number: req.Number, At: now})
		}
		if n := len(cur.Stats.Fixes); n > 100 {
			cur.Stats.Fixes = cur.Stats.Fixes[n-100:]
		}
		return nil
	}); err != nil {
		log.Printf("fix watcher %s/%s: record: %v", project, name, err)
	}
	// #572: nothing in the channel; the trigger's activity has it, and the
	// owner agent's daily summary (demand review) mentions it if worth it.
	ref := fmt.Sprintf("%s-%d", p.Key, req.Number)
	// The ledger: it fired, and the firing was acted on (a thread filed).
	if err := s.LedgerFired(project, name); err != nil {
		log.Printf("watcher ledger %s: %v", project, err)
	}
	if _, err := s.LedgerActed(project, name, true, 0); err != nil {
		log.Printf("watcher ledger %s: %v", project, err)
	}
	s.AddIngestionEvent(project, IngestionEvent{Ingestion: name, Kind: IngestionFinding, Ref: ref, Number: req.Number,
		Text: w.Title + ": " + ref, Code: "fix", Detail: oneLine(res.New[0].Line, 160)})
	return res, nil
}

// fixBody is the fixing agent's brief: what the person wants, each
// failure with its link, and where it was learned.
func fixBody(w Watcher, res FixResult, key string, now time.Time, detail string) string {
	var b strings.Builder
	if w.Fix.Brief != "" {
		b.WriteString(w.Fix.Brief)
		b.WriteString("\n\n")
	}
	fmt.Fprintf(&b, "Failures the watcher \"%s\" saw (%s):\n", w.Title, now.UTC().Format("2006-01-02 15:04 UTC"))
	for _, x := range res.New {
		fmt.Fprintf(&b, "- %s", x.Line)
		if x.Link != "" {
			fmt.Fprintf(&b, " (%s)", x.Link)
		}
		if n := res.Again[x.Line]; n > 0 {
			fmt.Fprintf(&b, " (back again after %s-%d)", key, n)
		}
		if x.Known {
			b.WriteString(" (reported earlier)")
		}
		b.WriteString("\n")
	}
	if detail = strings.TrimSpace(detail); detail != "" {
		if r := []rune(detail); len(r) > 6000 {
			detail = string(r[:6000]) + "…"
		}
		b.WriteString("\nWhat it reported:\n")
		b.WriteString(detail)
		b.WriteString("\n")
	}
	if len(res.Covered) > 0 {
		b.WriteString("\nAlready being fixed in other threads, leave them out:\n")
		for line, n := range res.Covered {
			fmt.Fprintf(&b, "- %s (%s-%d)\n", line, key, n)
		}
	}
	fmt.Fprintf(&b, "\nIt checks: %s.", w.WatchLine())
	if w.From != "" {
		fmt.Fprintf(&b, " Learned from %s.", w.From)
	}
	b.WriteString(" Fix the cause, verify the check passes, and push.")
	return b.String()
}

// fixAuthor is who a fix thread is filed for: the author of the thread it
// was learned from, else the person last seen in the channel.
func (s Store) fixAuthor(project, from, key string) string {
	if n, ok := refNumberOf(from, key); ok {
		if r, err := s.Request(project, n); err == nil && r.Author != "" {
			return r.Author
		}
	}
	if c, err := s.Main(project); err == nil {
		for i := len(c.Messages) - 1; i >= 0; i-- {
			if m := c.Messages[i]; !m.Agent && !m.System && m.Author != "" {
				return m.Author
			}
		}
	}
	return "you"
}

// refNumberOf reads "FEN-12" (or "#12", "12") as 12.
func refNumberOf(ref, key string) (int, bool) {
	ref = strings.TrimSpace(ref)
	if key != "" && len(ref) > len(key)+1 && strings.EqualFold(ref[:len(key)+1], key+"-") {
		ref = ref[len(key)+1:]
	}
	n, err := strconv.Atoi(strings.TrimPrefix(ref, "#"))
	return n, err == nil && n > 0
}
