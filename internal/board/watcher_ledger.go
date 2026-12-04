package board

import (
	"errors"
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
		l = &WatcherLedger{Since: now}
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
