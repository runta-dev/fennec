package board

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The watcher ledger counts, per watcher, how often it woke the owner agent,
// how often the owner agent did something about it, and how the person
// answered the proposals made about it.
//
// It lives in main/projects/<id>/watcher-ledger.json, beside the channel, with
// its own lock: the supervisor's status writes (ingestions.json) and the
// proposal cards' writes never touch the same file.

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

// WatcherBook is a project's watcher-ledger.json.
type WatcherBook struct {
	Ledger map[string]*WatcherLedger `json:"ledger"`
	// Demand is the demand review's state (FEN-451, demand.go).
	Demand *DemandBook `json:"demand,omitempty"`
	// Agenda is the owner agent's work sessions (FEN-471, agenda.go).
	Agenda *AgendaBook `json:"agenda,omitempty"`
}

func (s Store) ledgerPath(project string) string {
	return filepath.Join(s.MainDir(project), "watcher-ledger.json")
}

// WatcherBook reads a project's ledger state.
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
// or not.
func (s Store) LedgerActed(project, watcher string, acted bool) error {
	now := s.now()
	_, err := s.ChangeLedger(project, func(b *WatcherBook) error {
		l := b.entry(watcher, now)
		if acted {
			l.Acted++
			l.LastActed = now
			l.Ignored = 0
			return nil
		}
		l.Ignored++
		return nil
	})
	return err
}

// LedgerProposal records the person's answer to a proposal about a watcher
// (a new one, a change, a retirement): accepted or rejected.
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
		return nil
	})
	return err
}
