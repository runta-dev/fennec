package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Watcher logic, outcomes and lessons (FEN-442, second part). The user:
// the owner agent should not tune numbers but improve a watcher's logic
// from feedback. So:
//
//   - every action a watcher's finding led to (a nudge, a retry) gets an
//     outcome, judged later from what can be observed: positive (it really
//     was stuck), negative (it interrupted progress) or unclear;
//   - a watcher's judgment is a versioned declaration (WatcherLogic). The
//     board patrol's stuck check is the first: version 1 is the rule it was
//     built with (no output for 20 min, whatever is running);
//   - outcomes count per version, so a review can tell whether a new
//     version helped; a change of logic goes through a proposal card
//     (FEN-441) and keeps the history, so it can be rolled back;
//   - what a review learns is written to the project's knowledge with its
//     evidence.

// StuckLogic is how the board patrol decides that a running thread is
// stuck.
type StuckLogic struct {
	// After: a working agent with no output for this long is stuck.
	After LogicSpan `json:"after"`
	// CommandRunning is what a command still running (a tool call with no
	// result yet: a build, a test, a profile) changes: "same" (nothing),
	// "longer" (stuck only after CommandAfter) or "skip" (never stuck while
	// it runs).
	CommandRunning string    `json:"command_running"`
	CommandAfter   LogicSpan `json:"command_after,omitempty"`
	// Slow are kinds of threads with naturally long gaps, by words in their
	// title (any of Words, case-insensitive), and how long they may be
	// silent.
	Slow []SlowThreads `json:"slow,omitempty"`
}

// SlowThreads is a kind of thread that may stay silent longer.
type SlowThreads struct {
	Words []string  `json:"words"`
	After LogicSpan `json:"after"`
	// Why, in a few words, e.g. "profiling runs are silent for long".
	Why string `json:"why,omitempty"`
}

// PatrolLogic is the board patrol's versioned logic.
type PatrolLogic struct {
	Stuck StuckLogic `json:"stuck"`
}

// DefaultPatrolLogic is version 1: the rule FEN-334 shipped with.
var DefaultPatrolLogic = PatrolLogic{Stuck: StuckLogic{After: LogicSpan(20 * time.Minute), CommandRunning: "same"}}

// Normalize checks a logic declaration.
func (l *PatrolLogic) Normalize() error {
	s := &l.Stuck
	s.CommandRunning = strings.ToLower(strings.TrimSpace(s.CommandRunning))
	if s.CommandRunning == "" {
		s.CommandRunning = "same"
	}
	switch {
	case s.After.D() < 5*time.Minute || s.After.D() > 24*time.Hour:
		return errors.New("stuck.after: between 5m and 24h")
	case s.CommandRunning != "same" && s.CommandRunning != "longer" && s.CommandRunning != "skip":
		return errors.New("stuck.command_running is same, longer or skip")
	case s.CommandRunning == "longer" && (s.CommandAfter <= s.After || s.CommandAfter.D() > 24*time.Hour):
		return errors.New("stuck.command_after: longer than stuck.after, at most 24h")
	case len(s.Slow) > 10:
		return errors.New("stuck.slow: at most 10 kinds")
	}
	if s.CommandRunning != "longer" {
		s.CommandAfter = 0
	}
	for i := range s.Slow {
		k := &s.Slow[i]
		var words []string
		for _, w := range k.Words {
			if w = strings.TrimSpace(w); w != "" {
				words = append(words, w)
			}
		}
		k.Words = words
		if len(k.Words) == 0 || k.After <= s.After || k.After.D() > 48*time.Hour {
			return errors.New("stuck.slow: each needs words and an after longer than stuck.after (at most 48h)")
		}
	}
	return nil
}

// StuckAfter is how long a thread may be silent under this logic, given
// its title and whether a command is still running; zero: never stuck.
func (l PatrolLogic) StuckAfter(title string, commandRunning bool) time.Duration {
	s := l.Stuck
	after := s.After.D()
	lower := strings.ToLower(title)
	for _, k := range s.Slow {
		for _, w := range k.Words {
			if strings.Contains(lower, strings.ToLower(w)) && k.After.D() > after {
				after = k.After.D()
			}
		}
	}
	if commandRunning {
		switch s.CommandRunning {
		case "skip":
			return 0
		case "longer":
			after = max(after, s.CommandAfter.D())
		}
	}
	return after
}

// Describe says the logic in one line, for the owner agent and people.
func (l PatrolLogic) Describe() string {
	s := l.Stuck
	out := fmt.Sprintf("stuck after %s without output", s.After)
	switch s.CommandRunning {
	case "skip":
		out += "; silence alone does not flag a running command"
	case "longer":
		out += fmt.Sprintf("; %s while a command is still running", s.CommandAfter)
	default:
		out += "; a running command makes no difference"
	}
	for _, k := range s.Slow {
		out += fmt.Sprintf("; %s for threads titled %s", k.After, strings.Join(k.Words, "/"))
	}
	out += "; commands running for 1h always wake the owner for inspection"
	return out
}

// LogicVersion is one version of a watcher's logic.
type LogicVersion struct {
	V     int             `json:"v"`
	Logic json.RawMessage `json:"logic"`
	At    time.Time       `json:"at"`
	// By: "built-in", or the person who approved it.
	By  string `json:"by,omitempty"`
	Why string `json:"why,omitempty"`
	// Proposal is the card it was approved on.
	Proposal int `json:"proposal,omitempty"`
	// From is the version it replaced (a rollback names the version it
	// went back to in Why).
	From int `json:"from,omitempty"`
}

// WatcherLogicHistory is a watcher's versions and the one in force.
type WatcherLogicHistory struct {
	Active   int            `json:"active"`
	Versions []LogicVersion `json:"versions"`
}

// WatcherOutcome is what came of one action a watcher's finding led to.
type WatcherOutcome struct {
	ID      int    `json:"id"`
	Watcher string `json:"watcher"`
	// Version of the watcher's logic that made the finding.
	Version int    `json:"version"`
	Ref     string `json:"ref"`
	Number  int    `json:"number"`
	// Kind is the finding (stuck, gone, looping...); Verb what was done
	// (follow_up, retry...).
	Kind string `json:"kind"`
	Verb string `json:"verb"`
	// Context at the time of the action, for a diagnosis later.
	At    time.Time `json:"at"`
	Title string    `json:"title,omitempty"`
	// Gap: minutes without output when found.
	Gap int `json:"gap,omitempty"`
	// Running is the command still running when found ("" when none).
	Running string `json:"running,omitempty"`
	// Verdict: "pending", "positive", "negative" or "unclear"; Why the
	// evidence, Reply the agent's answer (start of it).
	Verdict string    `json:"verdict"`
	Why     string    `json:"why,omitempty"`
	Reply   string    `json:"reply,omitempty"`
	Judged  time.Time `json:"judged,omitzero"`
}

// Verdicts.
const (
	OutcomePending  = "pending"
	OutcomePositive = "positive"
	OutcomeNegative = "negative"
	OutcomeUnclear  = "unclear"
)

// VersionTally counts a logic version's judged outcomes.
type VersionTally struct {
	Positive int `json:"positive"`
	Negative int `json:"negative"`
	Unclear  int `json:"unclear"`
	Pending  int `json:"pending"`
}

// Judged is how many outcomes gave a clear verdict.
func (t VersionTally) Judged() int { return t.Positive + t.Negative }

// WatcherLesson is something a review learned, with its evidence.
type WatcherLesson struct {
	At       time.Time `json:"at"`
	Watcher  string    `json:"watcher"`
	Version  int       `json:"version,omitempty"`
	Lesson   string    `json:"lesson"`
	Evidence string    `json:"evidence"`
}

// WatcherLogicFile is a project's watcher-logic.json.
type WatcherLogicFile struct {
	Logic    map[string]*WatcherLogicHistory `json:"logic"`
	Outcomes []WatcherOutcome                `json:"outcomes,omitempty"`
	Next     int                             `json:"next"`
	Lessons  []WatcherLesson                 `json:"lessons,omitempty"`
}

const (
	outcomesKept = 300
	lessonsKept  = 100
)

func (s Store) logicPath(project string) string {
	return filepath.Join(s.MainDir(project), "watcher-logic.json")
}

// WatcherLogic reads a project's watcher-logic.json.
func (s Store) WatcherLogic(project string) (WatcherLogicFile, error) {
	var f WatcherLogicFile
	if err := checkMainProject(project); err != nil {
		return f, err
	}
	err := readJSON(s.logicPath(project), &f)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	if f.Logic == nil {
		f.Logic = map[string]*WatcherLogicHistory{}
	}
	if f.Next < 1 {
		f.Next = 1
	}
	return f, err
}

func (s Store) changeLogic(project string, change func(*WatcherLogicFile) error) (WatcherLogicFile, error) {
	if err := checkMainProject(project); err != nil {
		return WatcherLogicFile{}, err
	}
	dir := s.MainDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return WatcherLogicFile{}, err
	}
	file, err := os.OpenFile(filepath.Join(dir, ".watcher-logic.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return WatcherLogicFile{}, err
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return WatcherLogicFile{}, err
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	f, err := s.WatcherLogic(project)
	if err != nil {
		return f, err
	}
	if err = change(&f); err != nil {
		return f, err
	}
	if n := len(f.Outcomes); n > outcomesKept {
		f.Outcomes = append([]WatcherOutcome(nil), f.Outcomes[n-outcomesKept:]...)
	}
	if n := len(f.Lessons); n > lessonsKept {
		f.Lessons = append([]WatcherLesson(nil), f.Lessons[n-lessonsKept:]...)
	}
	if err = writeJSON(s.logicPath(project), f); err != nil {
		return f, err
	}
	notifyChanged()
	return f, nil
}

// history is a watcher's logic history, with version 1 (its built-in
// logic) when it has none yet.
func (f *WatcherLogicFile) history(watcher string, builtin any, at time.Time) *WatcherLogicHistory {
	h := f.Logic[watcher]
	if h == nil {
		raw, _ := json.Marshal(builtin)
		h = &WatcherLogicHistory{Active: 1, Versions: []LogicVersion{{V: 1, Logic: raw, At: at, By: "built-in", Why: "the rule the watcher was built with"}}}
		f.Logic[watcher] = h
	}
	return h
}

// ActiveLogic is a watcher's logic in force and its version.
func (h WatcherLogicHistory) ActiveLogic() (LogicVersion, bool) {
	for _, v := range h.Versions {
		if v.V == h.Active {
			return v, true
		}
	}
	return LogicVersion{}, false
}

// PatrolLogicOf is the board patrol's logic in force and its version.
func (s Store) PatrolLogicOf(project string) (PatrolLogic, int) {
	f, err := s.WatcherLogic(project)
	if err != nil {
		return DefaultPatrolLogic, 1
	}
	h := f.Logic["board-patrol"]
	if h == nil {
		return DefaultPatrolLogic, 1
	}
	v, ok := h.ActiveLogic()
	if !ok {
		return DefaultPatrolLogic, 1
	}
	var l PatrolLogic
	if json.Unmarshal(v.Logic, &l) != nil || l.Normalize() != nil {
		return DefaultPatrolLogic, v.V
	}
	return l, v.V
}

// ErrNoLogic: the watcher has no versioned logic (only the board patrol
// has, for now).
var ErrNoLogic = errors.New("only the board patrol's logic is versioned so far; other changes need a coding thread")

// CheckWatcherLogic checks a proposed logic for a watcher, normalized.
func CheckWatcherLogic(watcher string, raw json.RawMessage) (json.RawMessage, string, error) {
	if watcher != "board-patrol" {
		return nil, "", ErrNoLogic
	}
	var l PatrolLogic
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&l); err != nil {
		return nil, "", fmt.Errorf("logic: %v (fields: stuck.after, stuck.command_running same|longer|skip, stuck.command_after, stuck.slow[{words, after, why}])", err)
	}
	if err := l.Normalize(); err != nil {
		return nil, "", err
	}
	out, _ := json.Marshal(l)
	return out, l.Describe(), nil
}

// ApplyWatcherLogic makes logic the watcher's new version: the person
// approved it on proposal card proposal. It returns the version.
func (s Store) ApplyWatcherLogic(project, watcher string, logic json.RawMessage, proposal int, by, why string) (int, error) {
	norm, _, err := CheckWatcherLogic(watcher, logic)
	if err != nil {
		return 0, err
	}
	v := 0
	_, err = s.changeLogic(project, func(f *WatcherLogicFile) error {
		h := f.history(watcher, DefaultPatrolLogic, s.now())
		v = h.Versions[len(h.Versions)-1].V + 1
		h.Versions = append(h.Versions, LogicVersion{V: v, Logic: norm, At: s.now(), By: by, Why: oneLineText(why, 400), Proposal: proposal, From: h.Active})
		h.Active = v
		return nil
	})
	s.refreshLessons(project)
	return v, err
}

// refreshLessons rewrites the lessons concept after the logic changed.
func (s Store) refreshLessons(project string) {
	if f, err := s.WatcherLogic(project); err == nil {
		if err := s.writeLessonKnowledge(project, f); err != nil {
			log.Printf("watcher lessons %s: %v", project, err)
		}
	}
}

// RollbackWatcherLogic puts an earlier version back in force, as a new
// version (so the history only grows).
func (s Store) RollbackWatcherLogic(project, watcher string, to int, by, why string) (int, error) {
	if watcher != "board-patrol" {
		return 0, ErrNoLogic
	}
	v := 0
	_, err := s.changeLogic(project, func(f *WatcherLogicFile) error {
		h := f.history(watcher, DefaultPatrolLogic, s.now())
		var old *LogicVersion
		for i := range h.Versions {
			if h.Versions[i].V == to {
				old = &h.Versions[i]
			}
		}
		if old == nil {
			return ErrNotFound
		}
		v = h.Versions[len(h.Versions)-1].V + 1
		h.Versions = append(h.Versions, LogicVersion{V: v, Logic: old.Logic, At: s.now(), By: by,
			Why: oneLineText(fmt.Sprintf("rollback to v%d: %s", to, why), 400), From: h.Active})
		h.Active = v
		return nil
	})
	s.refreshLessons(project)
	return v, err
}

// AddWatcherOutcome records an action a finding led to, to be judged.
func (s Store) AddWatcherOutcome(project string, o WatcherOutcome) (WatcherOutcome, error) {
	_, err := s.changeLogic(project, func(f *WatcherLogicFile) error {
		o.ID = f.Next
		f.Next++
		if o.At.IsZero() {
			o.At = s.now()
		}
		o.Verdict = OutcomePending
		f.Outcomes = append(f.Outcomes, o)
		return nil
	})
	return o, err
}

// PendingOutcomes are the outcomes not judged yet.
func (f WatcherLogicFile) PendingOutcomes() []WatcherOutcome {
	var out []WatcherOutcome
	for _, o := range f.Outcomes {
		if o.Verdict == OutcomePending {
			out = append(out, o)
		}
	}
	return out
}

// JudgeWatcherOutcome stores an outcome's verdict.
func (s Store) JudgeWatcherOutcome(project string, id int, verdict, why, reply string) (WatcherOutcome, error) {
	var out WatcherOutcome
	_, err := s.changeLogic(project, func(f *WatcherLogicFile) error {
		for i := range f.Outcomes {
			o := &f.Outcomes[i]
			if o.ID == id && o.Verdict == OutcomePending {
				o.Verdict, o.Why, o.Reply, o.Judged = verdict, oneLineText(why, 300), oneLineText(reply, 300), s.now()
				out = *o
				return nil
			}
		}
		return ErrNotFound
	})
	if err == nil {
		s.outcomeSignals(project, out.Watcher, out.Version)
		// FEN-442: the thread moving on after a nudge counts for the
		// watcher's weight; interrupting work counts against it, both weakly.
		switch verdict {
		case OutcomePositive:
			s.LedgerFeedback(project, out.Watcher, "outcome_positive", 0.5, out.Ref+": "+why)
		case OutcomeNegative:
			s.LedgerFeedback(project, out.Watcher, "outcome_negative", -0.5, out.Ref+": "+why)
		}
	}
	return out, err
}

// OutcomeMin is how many clear verdicts a logic version needs before its
// outcomes ask for a review: one bad nudge is no reason to change a rule.
var OutcomeMin = 5

// OutcomeBadShare: this share of negatives among a version's clear
// verdicts (at least OutcomeMin) asks for a review of its logic.
const OutcomeBadShare = 0.4

// outcomeSignals asks for a review once a logic version has enough clear
// verdicts: when too many of them were negative, and for a new version
// so it can be compared with the one before.
func (s Store) outcomeSignals(project, watcher string, version int) {
	f, err := s.WatcherLogic(project)
	if err != nil {
		return
	}
	t := f.Tally(watcher)[version]
	if t.Judged() < OutcomeMin {
		return
	}
	now := s.now()
	_, err = s.ChangeLedger(project, func(b *WatcherBook) error {
		if float64(t.Negative)/float64(t.Judged()) >= OutcomeBadShare {
			b.RaiseSignal(fmt.Sprintf("misjudging:%s:v%d", watcher, version), WatcherTrigger{At: now, Kind: "outcomes_negative", Watcher: watcher,
				Text: fmt.Sprintf("%s v%d: %d of its last %d clear outcomes were negative (the action interrupted work)", watcher, version, t.Negative, t.Judged())})
		}
		if version > 1 {
			b.RaiseSignal(fmt.Sprintf("version:%s:v%d", watcher, version), WatcherTrigger{At: now, Kind: "version_result", Watcher: watcher,
				Text: fmt.Sprintf("%s v%d has %d clear outcomes: compare it with v%d", watcher, version, t.Judged(), version-1)})
		}
		return nil
	})
	if err != nil {
		log.Printf("watcher ledger %s: %v", project, err)
	}
}

// Tally counts a watcher's outcomes per version.
func (f WatcherLogicFile) Tally(watcher string) map[int]VersionTally {
	out := map[int]VersionTally{}
	for _, o := range f.Outcomes {
		if o.Watcher != watcher {
			continue
		}
		t := out[o.Version]
		switch o.Verdict {
		case OutcomePositive:
			t.Positive++
		case OutcomeNegative:
			t.Negative++
		case OutcomeUnclear:
			t.Unclear++
		default:
			t.Pending++
		}
		out[o.Version] = t
	}
	return out
}

// AddWatcherLesson records what a review learned and rewrites the
// project's knowledge concept of watcher lessons.
func (s Store) AddWatcherLesson(project string, l WatcherLesson) error {
	l.Lesson, l.Evidence = strings.TrimSpace(l.Lesson), strings.TrimSpace(l.Evidence)
	if l.Lesson == "" || l.Evidence == "" || l.Watcher == "" {
		return errors.New("a lesson needs watcher, lesson and evidence")
	}
	if l.At.IsZero() {
		l.At = s.now()
	}
	f, err := s.changeLogic(project, func(f *WatcherLogicFile) error {
		f.Lessons = append(f.Lessons, l)
		return nil
	})
	if err != nil {
		return err
	}
	return s.writeLessonKnowledge(project, f)
}

// lessonConcept is the knowledge concept watcher lessons are written to.
const lessonConcept = "watcher-lessons"

var conceptUnsafe = regexp.MustCompile(`[\r\n]+`)

func (s Store) writeLessonKnowledge(project string, f WatcherLogicFile) error {
	dir := s.knowledgeDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("---\ntype: Decision\ntitle: What the triggers' outcomes taught\n")
	b.WriteString("description: Lessons the owner agent drew in watcher reviews from what watchers' actions led to (did a nudge help or interrupt work?), each with its evidence, and the logic versions they led to. Written by Fennec (FEN-442).\n")
	b.WriteString("tags: [owner-agent, watchers]\nsources: [FEN-442]\ngenerated_by: fennec\n---\n\n")
	b.WriteString("# What the triggers' outcomes taught\n\nNewest first.\n\n")
	for i := len(f.Lessons) - 1; i >= 0; i-- {
		l := f.Lessons[i]
		v := ""
		if l.Version > 0 {
			v = fmt.Sprintf(" v%d", l.Version)
		}
		fmt.Fprintf(&b, "- %s · %s%s: %s Evidence: %s\n", l.At.UTC().Format("2006-01-02"), l.Watcher, v,
			conceptUnsafe.ReplaceAllString(oneLineText(l.Lesson, 600), " "), conceptUnsafe.ReplaceAllString(oneLineText(l.Evidence, 600), " "))
	}
	if h := f.Logic["board-patrol"]; h != nil {
		b.WriteString("\n## Board patrol logic versions\n\n")
		for _, v := range h.Versions {
			var l PatrolLogic
			desc := string(v.Logic)
			if json.Unmarshal(v.Logic, &l) == nil {
				desc = l.Describe()
			}
			mark := ""
			if v.V == h.Active {
				mark = " (in force)"
			}
			fmt.Fprintf(&b, "- v%d%s, %s by %s: %s. %s\n", v.V, mark, v.At.UTC().Format("2006-01-02"), v.By, desc, v.Why)
		}
	}
	path := filepath.Join(dir, lessonConcept+".md")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// LogicSpan is a duration in a logic declaration, written "20m", "1h30m"
// or "2d".
type LogicSpan time.Duration

func (d LogicSpan) D() time.Duration { return time.Duration(d) }

func (d LogicSpan) String() string {
	t := time.Duration(d)
	if t > 0 && t%(24*time.Hour) == 0 {
		return fmt.Sprintf("%dd", t/(24*time.Hour))
	}
	out := t.String() // e.g. 1h30m0s, 20m0s, 2h0m0s
	if strings.HasSuffix(out, "m0s") {
		out = strings.TrimSuffix(out, "0s")
	}
	if strings.HasSuffix(out, "h0m") {
		out = strings.TrimSuffix(out, "0m")
	}
	return out
}

func (d LogicSpan) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

func (d *LogicSpan) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	s = strings.TrimSpace(strings.ToLower(s))
	if days, ok := strings.CutSuffix(s, "d"); ok {
		var n int
		if _, err := fmt.Sscanf(days, "%d", &n); err != nil || n < 0 {
			return fmt.Errorf("%q is not a duration like 20m, 1h or 2d", s)
		}
		*d = LogicSpan(time.Duration(n) * 24 * time.Hour)
		return nil
	}
	v, err := time.ParseDuration(s)
	if err != nil || v < 0 {
		return fmt.Errorf("%q is not a duration like 20m, 1h or 2d", s)
	}
	*d = LogicSpan(v)
	return nil
}

// LogicChange is what a logic proposal card proposes: the new logic, the
// version it replaces, and, once approved, the version it became.
type LogicChange struct {
	From    int             `json:"from"`
	Logic   json.RawMessage `json:"logic"`
	Version int             `json:"version,omitempty"`
}

// ProposeWatcherLogic posts a card proposing a new version of a watcher's
// logic; the person approves it with one click (DecideWatcher applies it).
// body is why, in the person's language. An older pending logic card for
// the same watcher is superseded.
func (s Store) ProposeWatcherLogic(project, watcher string, logic json.RawMessage, body string, seen int) (MainMessage, error) {
	body = strings.TrimSpace(body)
	if body == "" || len(body) > MainMaxBody {
		return MainMessage{}, fmt.Errorf("%w: the card needs why, in the person's language", ErrInvalid)
	}
	norm, _, err := CheckWatcherLogic(watcher, logic)
	if err != nil {
		return MainMessage{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	f, err := s.WatcherLogic(project)
	if err != nil {
		return MainMessage{}, err
	}
	from := 1
	current, _ := json.Marshal(DefaultPatrolLogic)
	if h := f.Logic[watcher]; h != nil {
		if v, ok := h.ActiveLogic(); ok {
			from, current = v.V, v.Logic
		}
	}
	var a, b PatrolLogic
	if json.Unmarshal(current, &a) == nil && json.Unmarshal(norm, &b) == nil && a.Describe() == b.Describe() {
		return MainMessage{}, fmt.Errorf("%w: that is the logic already in force (v%d)", ErrInvalid, from)
	}
	title := map[string]string{"board-patrol": "Task recovery"}[watcher]
	p := &WatcherProposal{Action: ProposeLogic, Watcher: Watcher{Name: watcher, Title: title}, State: ProposalPending,
		Logic: &LogicChange{From: from, Logic: norm}}
	m, err := s.postProposal(project, body, p, seen)
	if err != nil {
		return m, err
	}
	s.changeMain(project, func(c *MainChannel) error {
		for i := range c.Messages {
			q := c.Messages[i].Proposal
			if c.Messages[i].ID != m.ID && q != nil && q.State == ProposalPending && q.Action == ProposeLogic && q.Watcher.Name == watcher {
				q.State = ProposalSuperseded
			}
		}
		return nil
	})
	return m, nil
}
