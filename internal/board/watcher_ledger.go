package board

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The watcher ledger and the watcher review (FEN-442). Watchers are the
// project's ingestions (people see them as Watchers). The ledger
// counts, per watcher, how often it woke the owner agent, how often the
// owner agent did something about it, and how the person answered the
// proposals made about it. The watcher review (the meta-watcher) reads the
// ledger and the project's events and wakes the owner agent now and then
// to ask: which watcher should be added, adjusted or retired?
//
// Both live in main/projects/<id>/watcher-ledger.json, beside the channel, with
// their own lock: the supervisor's status writes (ingestions.json) and the
// proposal cards' writes never touch the same file.

// WatcherReviewName is the meta-watcher's name among the watchers.
const WatcherReviewName = "watcher-review"

// WatcherLedger is one watcher's counts.
type WatcherLedger struct {
	// Fired: how many times it woke the owner agent.
	Fired int `json:"fired"`
	// Acted: how many of those wakes the owner agent did something about
	// (a follow-up, a retry, a restart, a note, a reply, a proposal).
	Acted int `json:"acted"`
	// Accepted and Rejected: the person's answers to proposals about it.
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
	// Ignored is how many wakes in a row nothing was done about (reset by
	// an acted one).
	Ignored int `json:"ignored"`
	// Since is when the ledger first saw it.
	Since     time.Time `json:"since"`
	LastFired time.Time `json:"last_fired,omitzero"`
	LastActed time.Time `json:"last_acted,omitzero"`
	// LastAnswer is the person's last answer to a proposal about it.
	LastAnswer time.Time `json:"last_answer,omitzero"`
	// Weight (FEN-442): the person's feedback about its work, its weight
	// (1 = trusted) and level ("", quiet, rare, paused), wakes held back,
	// and the resume that cleared the slate.
	Feedback      []WatcherFeedback `json:"feedback,omitempty"`
	Positive      float64           `json:"positive,omitempty"`
	Negative      float64           `json:"negative,omitempty"`
	Weight        float64           `json:"weight"`
	Level         string            `json:"level,omitempty"`
	Held          int               `json:"held,omitempty"`
	LastDelivered time.Time         `json:"last_delivered,omitzero"`
	PausedAt      time.Time         `json:"paused_at,omitzero"`
	Resumed       time.Time         `json:"resumed,omitzero"`
}

// WatcherTrigger is something that may call for a watcher review.
type WatcherTrigger struct {
	At time.Time `json:"at"`
	// Kind: thread_done, thread_failed, thread_sent_back, thread_stuck,
	// thread_nudged, thread_stalled, release, repeat_question,
	// proposal_rejected, ignored_streak, quiet_long, watcher_down,
	// watcher_up, manual, timer.
	Kind    string `json:"kind"`
	Watcher string `json:"watcher,omitempty"`
	Ref     string `json:"ref,omitempty"`
	// Text is a short account for the owner agent.
	Text string `json:"text,omitempty"`
}

// WatcherReview is one review as the ledger remembers it.
type WatcherReview struct {
	At time.Time `json:"at"`
	// Triggers are the kinds that started it, e.g. ["thread_done","timer"].
	Triggers []string `json:"triggers"`
	// Outcome: "pending" (the owner agent has it), "silent" (no
	// conclusion: nothing posted), "proposed" (it acted: proposal cards or
	// other changes), "skipped" (the timer found nothing new; the model was
	// not called).
	Outcome string `json:"outcome"`
	// Done is when the owner agent finished it.
	Done time.Time `json:"done,omitzero"`
	// Actions are the owner agent's tool calls that changed something.
	Actions []string `json:"actions,omitempty"`
}

// WatcherBook is a project's watcher-ledger.json.
type WatcherBook struct {
	Ledger map[string]*WatcherLedger `json:"ledger"`
	// Pending triggers wait for the next review.
	Pending []WatcherTrigger `json:"pending,omitempty"`
	// LastReview is when the last review was started (or skipped).
	LastReview time.Time `json:"last_review,omitzero"`
	// Reviews are the latest reviews, oldest first.
	Reviews []WatcherReview `json:"reviews,omitempty"`
	// Signals remembers the ledger signals already raised (key → when), so
	// "ignored N times in a row" or "quiet for long" is raised once per
	// episode, not at every check.
	Signals map[string]time.Time `json:"signals,omitempty"`
	// Demand is the demand review's state (FEN-451, demand.go).
	Demand *DemandBook `json:"demand,omitempty"`
	// Agenda is the owner agent's work sessions (FEN-471, agenda.go).
	Agenda *AgendaBook `json:"agenda,omitempty"`
}

// watcherReviewsKept and watcherPendingKept bound the file.
const (
	watcherReviewsKept = 50
	watcherPendingKept = 100
)

func (s Store) ledgerPath(project string) string {
	return filepath.Join(s.MainDir(project), "watcher-ledger.json")
}

// LedgerFile is the path of a project's watcher-ledger.json, for a stat.
func (s Store) LedgerFile(project string) string { return s.ledgerPath(project) }

// WatcherBook reads a project's ledger and review state.
func (s Store) WatcherBook(project string) (WatcherBook, error) {
	var b WatcherBook
	if err := checkMainProject(project); err != nil {
		return b, err
	}
	err := readJSON(s.ledgerPath(project), &b)
	if errors.Is(err, ErrNotFound) {
		err = nil
	}
	if b.Ledger == nil {
		b.Ledger = map[string]*WatcherLedger{}
	}
	for name, l := range b.Ledger {
		if name == "board-patrol" {
			l.Weight, l.Level, l.PausedAt, l.Held = 1, WeightNormal, time.Time{}, 0
		}
		if l.Weight == 0 && len(l.Feedback) == 0 {
			l.Weight = 1 // written before FEN-442's weight
		}
	}
	return b, err
}

// ChangeLedger changes a project's watcher-ledger.json under its lock.
func (s Store) ChangeLedger(project string, change func(*WatcherBook) error) (WatcherBook, error) {
	if err := checkMainProject(project); err != nil {
		return WatcherBook{}, err
	}
	dir := s.MainDir(project)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return WatcherBook{}, err
	}
	file, err := os.OpenFile(filepath.Join(dir, ".watcher-ledger.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return WatcherBook{}, err
	}
	defer file.Close()
	if err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		return WatcherBook{}, err
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	b, err := s.WatcherBook(project)
	if err != nil {
		return b, err
	}
	if err = change(&b); err != nil {
		return b, err
	}
	if n := len(b.Reviews); n > watcherReviewsKept {
		b.Reviews = append([]WatcherReview(nil), b.Reviews[n-watcherReviewsKept:]...)
	}
	if n := len(b.Pending); n > watcherPendingKept {
		b.Pending = append([]WatcherTrigger(nil), b.Pending[n-watcherPendingKept:]...)
	}
	if err = writeJSON(s.ledgerPath(project), b); err != nil {
		return b, err
	}
	notifyChanged()
	return b, nil
}

// entry is a watcher's ledger, created on first use.
func (b *WatcherBook) entry(name string, now time.Time) *WatcherLedger {
	if b.Ledger == nil {
		b.Ledger = map[string]*WatcherLedger{}
	}
	l := b.Ledger[name]
	if l == nil {
		l = &WatcherLedger{Since: now, Weight: 1}
		b.Ledger[name] = l
	}
	return l
}

// LedgerFired counts a wake of the owner agent by a watcher.
func (s Store) LedgerFired(project, watcher string) error {
	if strings.TrimSpace(watcher) == "" {
		return ErrInvalid
	}
	now := s.now()
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		l := b.entry(watcher, now)
		l.Fired++
		l.LastFired = now
		return nil
	})
	return err
}

// LedgerActed records what the owner agent made of a watcher's wake: acted
// or not. A wake that nothing was done about adds to Ignored; when Ignored
// reaches streak (> 0), a review is asked for, once per streak. It reports
// whether it did.
func (s Store) LedgerActed(project, watcher string, acted bool, streak int) (bool, error) {
	now := s.now()
	raised := false
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		l := b.entry(watcher, now)
		key := "ignored:" + watcher
		if acted {
			l.Acted++
			l.LastActed = now
			l.Ignored = 0
			delete(b.Signals, key)
			return nil
		}
		l.Ignored++
		if streak > 0 && l.Ignored >= streak && watcher != WatcherReviewName {
			if _, done := b.Signals[key]; !done {
				b.signal(key, now)
				b.Pending = append(b.Pending, WatcherTrigger{At: now, Kind: "ignored_streak", Watcher: watcher,
					Text: strings.Join([]string{watcher, "woke you", strconv.Itoa(l.Ignored), "times in a row and nothing was done about it"}, " ")})
				raised = true
			}
		}
		return nil
	})
	return raised, err
}

// LedgerProposal records the person's answer to a proposal about a watcher
// (a new one, a change, a retirement): accepted or rejected, with their
// reason. A rejection asks for a review, so the owner agent learns from it.
func (s Store) LedgerProposal(project, watcher string, accepted bool, reason string) error {
	if strings.TrimSpace(watcher) == "" {
		return ErrInvalid
	}
	now := s.now()
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		l := b.entry(watcher, now)
		l.LastAnswer = now
		if accepted {
			l.Accepted++
			return nil
		}
		l.Rejected++
		text := "the person rejected a proposal about " + watcher
		if r := strings.TrimSpace(reason); r != "" {
			text += ": " + oneLineText(r, 300)
		}
		b.Pending = append(b.Pending, WatcherTrigger{At: now, Kind: "proposal_rejected", Watcher: watcher, Text: text})
		return nil
	})
	if err == nil {
		kind, value := "proposal_rejected", -1.0
		if accepted {
			kind, value = "proposal_accepted", 1.0
		}
		_, err = s.LedgerFeedback(project, watcher, kind, value, reason)
	}
	return err
}

// AddWatcherTriggers queues triggers for the next review. Triggers with the
// same kind, watcher and ref as one already waiting are merged into it.
func (s Store) AddWatcherTriggers(project string, triggers ...WatcherTrigger) error {
	if len(triggers) == 0 {
		return nil
	}
	now := s.now()
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
	next:
		for _, t := range triggers {
			if t.At.IsZero() {
				t.At = now
			}
			for i, p := range b.Pending {
				if p.Kind == t.Kind && p.Watcher == t.Watcher && p.Ref == t.Ref {
					b.Pending[i].At, b.Pending[i].Text = t.At, t.Text
					continue next
				}
			}
			b.Pending = append(b.Pending, t)
		}
		return nil
	})
	return err
}

// signal marks a ledger signal raised.
func (b *WatcherBook) signal(key string, now time.Time) {
	if b.Signals == nil {
		b.Signals = map[string]time.Time{}
	}
	b.Signals[key] = now
}

// RaiseSignal raises a ledger signal once per episode: it adds t to the
// pending triggers unless key was raised already. ClearSignal ends the
// episode.
func (b *WatcherBook) RaiseSignal(key string, t WatcherTrigger) bool {
	if _, done := b.Signals[key]; done {
		return false
	}
	b.signal(key, t.At)
	b.Pending = append(b.Pending, t)
	return true
}

// ClearSignal forgets a raised signal, so it can be raised again.
func (b *WatcherBook) ClearSignal(key string) {
	delete(b.Signals, key)
	if len(b.Signals) == 0 {
		b.Signals = nil
	}
}

// FinishWatcherReview records how the latest pending review ended.
func (s Store) FinishWatcherReview(project string, actions []string) error {
	now := s.now()
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		for i := len(b.Reviews) - 1; i >= 0; i-- {
			r := &b.Reviews[i]
			if r.Outcome != "pending" {
				continue
			}
			r.Done, r.Actions = now, actions
			r.Outcome = "silent"
			if len(actions) > 0 {
				r.Outcome = "proposed"
			}
			return nil
		}
		return nil
	})
	return err
}

// WatcherTriggerKinds are a review's trigger kinds, each once, in order.
func WatcherTriggerKinds(ts []WatcherTrigger) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range ts {
		if !seen[t.Kind] {
			seen[t.Kind] = true
			out = append(out, t.Kind)
		}
	}
	sort.Strings(out)
	return out
}

// Weight (FEN-442, third part). The user: creating a watcher needs no
// approval, but when the person keeps reacting badly to what a watcher's
// events led to, the watcher is down-weighted. Each piece of feedback the
// person gives about a watcher's work (a rejected proposal, a thread it
// nudged sent back, calling it noise, ignoring its reports; or accepting,
// replying, the nudged thread moving on) is recorded here, the one place,
// and the weight is
//
//	weight = (2 + positives) / (2 + positives + negatives)
//
// over its last feedbackWindow pieces (a fresh watcher is at 1). The level
// follows the weight, and never moves on fewer than 3 negatives:
//
//   - quiet (≥ 3 negatives, weight < 0.5): its wakes are hushed: the owner
//     agent acts but posts no reply of its own about them; the watcher
//     review sums them up;
//   - rare (≥ 5, < 0.35): at most one wake an hour, the others held;
//   - paused (≥ 7, < 0.25): no wakes; the owner agent tells the person
//     once, and resume (the person, or the owner agent when asked) turns
//     it back on with a clean slate.
//
// Positive feedback raises the weight again; quiet and rare lift as it
// does. A paused watcher stays paused until resumed: it wakes nobody, so
// it can't earn feedback.

// Weight levels.
const (
	WeightNormal = ""
	WeightQuiet  = "quiet"
	WeightRare   = "rare"
	WeightPaused = "paused"
)

// WatcherFeedback is one piece of the person's feedback about a watcher.
type WatcherFeedback struct {
	At time.Time `json:"at"`
	// Kind: proposal_rejected, proposal_accepted, sent_back, said_noise,
	// ignored, replied, outcome_positive, outcome_negative...
	Kind string `json:"kind"`
	// Value: +1 or −1, ±0.5 for a weak signal.
	Value  float64 `json:"value"`
	Detail string  `json:"detail,omitempty"`
}

const (
	feedbackWindow = 12
	feedbackKept   = 30
	// rareEvery is how often a rare watcher may wake the owner agent.
	rareEvery = time.Hour
)

// weigh is the weight and the negatives over the window, from feedback
// since the last resume.
func (l *WatcherLedger) weigh() (weight float64, negatives float64) {
	var pos, neg float64
	n := 0
	for i := len(l.Feedback) - 1; i >= 0 && n < feedbackWindow; i-- {
		f := l.Feedback[i]
		if !l.Resumed.IsZero() && !f.At.After(l.Resumed) {
			break
		}
		n++
		if f.Value > 0 {
			pos += f.Value
		} else {
			neg -= f.Value
		}
	}
	return (2 + pos) / (2 + pos + neg), neg
}

// levelFor is the level a weight and its negatives call for.
func levelFor(weight, negatives float64) string {
	switch {
	case negatives >= 7 && weight < 0.25:
		return WeightPaused
	case negatives >= 5 && weight < 0.35:
		return WeightRare
	case negatives >= 3 && weight < 0.5:
		return WeightQuiet
	}
	return WeightNormal
}

// LedgerFeedback records the person's feedback about a watcher's work and
// moves its weight and level. It reports the level when it just turned
// paused, so the caller can have the person told.
func (s Store) LedgerFeedback(project, watcher, kind string, value float64, detail string) (paused bool, err error) {
	if strings.TrimSpace(watcher) == "" || value == 0 {
		return false, ErrInvalid
	}
	now := s.now()
	_, err = s.ChangeLedger(project, func(b *WatcherBook) error {
		l := b.entry(watcher, now)
		if watcher == "board-patrol" && kind == "ignored" {
			return nil
		}
		l.Feedback = append(l.Feedback, WatcherFeedback{At: now, Kind: kind, Value: value, Detail: oneLineText(detail, 200)})
		if n := len(l.Feedback); n > feedbackKept {
			l.Feedback = append([]WatcherFeedback(nil), l.Feedback[n-feedbackKept:]...)
		}
		if value > 0 {
			l.Positive += value
		} else {
			l.Negative -= value
		}
		if watcher == "board-patrol" {
			return nil
		}
		w, neg := l.weigh()
		l.Weight = w
		level := levelFor(w, neg)
		if l.Level == WeightPaused {
			return nil // until resumed
		}
		if level != l.Level {
			b.Pending = append(b.Pending, WatcherTrigger{At: now, Kind: "weight_" + orNormal(level), Watcher: watcher,
				Text: fmt.Sprintf("%s's weight is %.0f%% after the person's feedback (%s): now %s", watcher, w*100, kind, orNormal(level))})
		}
		paused = level == WeightPaused
		if paused {
			l.PausedAt = now
		}
		l.Level = level
		return nil
	})
	if err == nil && paused {
		b, _ := s.WatcherBook(project)
		l := b.Ledger[watcher]
		body := fmt.Sprintf("## Watcher %s paused\n\n%s was paused: the person's feedback on what it led to has been negative (%.0f negative, %.0f positive lately; weight %.0f%%; last: %s). It wakes nobody now. Tell the person once, in one short line in their language, that you paused it and that they can turn it back on (by saying so here, or Resume in its details). Don't argue for it.\n",
			watcher, watcher, l.Negative, l.Positive, l.Weight*100, kind)
		if _, e := s.WakeOwner(project, OwnerWake{Ingestion: watcher, Kind: "paused", Finding: watcher + " paused"}, body); e != nil {
			log.Printf("watcher ledger %s: %v", project, e)
		}
	}
	return paused, err
}

func orNormal(level string) string {
	if level == "" {
		return "normal"
	}
	return level
}

// ResumeWatcher turns a down-weighted watcher back on with a clean slate:
// feedback before now no longer counts.
func (s Store) ResumeWatcher(project, watcher string) error {
	now := s.now()
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		l := b.Ledger[watcher]
		if l == nil {
			return ErrNotFound
		}
		l.Level, l.Weight, l.Resumed, l.PausedAt, l.Held = WeightNormal, 1, now, time.Time{}, 0
		return nil
	})
	return err
}

// WakeGate says what a watcher's level does to a wake: deliver it (hushed
// or not), or hold it. It counts held wakes and remembers delivered ones.
func (s Store) wakeGate(project, watcher string) (deliver, hush bool) {
	now := s.now()
	deliver = true
	s.ChangeLedger(project, func(b *WatcherBook) error {
		l := b.Ledger[watcher]
		if l == nil {
			return nil
		}
		switch l.Level {
		case WeightQuiet:
			hush = true
		case WeightRare:
			hush = true
			if !l.LastDelivered.IsZero() && now.Sub(l.LastDelivered) < rareEvery {
				deliver = false
			}
		case WeightPaused:
			deliver = false
		}
		if deliver {
			l.LastDelivered = now
		} else {
			l.Held++
		}
		return nil
	})
	return deliver, hush
}

// Weighed reports whether wakes of this kind follow the watcher's weight:
// the review itself, a watcher's own health trouble and the notice that
// one was paused always go through.
func weighed(w OwnerWake) bool {
	return w.Ingestion != WatcherReviewName && w.Kind != "health" && w.Kind != "paused"
}
