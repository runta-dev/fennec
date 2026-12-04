package board

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ledgerStore(t *testing.T) (Store, Project, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	s := Store{Home: t.TempDir(), Role: "cloud", Now: func() time.Time { return now }}
	p, err := s.CreateProject(Project{Name: "Nebula Run", Key: "NR", Color: "#6b7cff"})
	if err != nil {
		t.Fatal(err)
	}
	return s, p, &now
}

func TestPatrolIgnoredNeverSuppressesOwnerWake(t *testing.T) {
	s, project, now := ledgerStore(t)
	for attempt := 0; attempt < 30; attempt++ {
		if _, err := s.LedgerActed(project.ID, "board-patrol", false, 3); err != nil {
			t.Fatal(err)
		}
		if paused, err := s.LedgerFeedback(project.ID, "board-patrol", "ignored", -0.5, "owner did not act"); err != nil || paused {
			t.Fatalf("paused=%v err=%v", paused, err)
		}
		message, err := s.WakeOwner(project.ID, OwnerWake{Ingestion: "board-patrol", Kind: "stuck"}, "Check the stalled task")
		if err != nil || message.ID == 0 || !message.Quiet || message.Wake == nil || message.Wake.Hush {
			t.Fatalf("wake=%+v err=%v", message, err)
		}
		*now = now.Add(5 * time.Minute)
	}
	book, err := s.WatcherBook(project.ID)
	if err != nil {
		t.Fatal(err)
	}
	ledger := book.Ledger["board-patrol"]
	if ledger.Weight != 1 || ledger.Level != WeightNormal || ledger.Held != 0 || ledger.Fired != 30 || ledger.Ignored != 30 || ledger.Negative != 0 {
		t.Fatalf("ledger=%+v", ledger)
	}
	channel, err := s.Main(project.ID)
	if err != nil || len(s.VisibleMain(project.ID, channel).Messages) != 0 {
		t.Fatalf("visible patrol output: %+v err=%v", channel.Visible(), err)
	}
}

func TestPatrolLegacyWeightMigration(t *testing.T) {
	for _, level := range []string{WeightQuiet, WeightRare, WeightPaused} {
		t.Run(level, func(t *testing.T) {
			s, project, now := ledgerStore(t)
			legacy := WatcherBook{Ledger: map[string]*WatcherLedger{
				"board-patrol": {Weight: 0.17, Level: level, Held: 82, PausedAt: *now, Fired: 12, Negative: 10,
					Feedback: []WatcherFeedback{{At: *now, Kind: "ignored", Value: -0.5}}},
				"custom": {Weight: 0.17, Level: WeightPaused, Held: 7},
			}}
			if err := writeJSON(s.ledgerPath(project.ID), legacy); err != nil {
				t.Fatal(err)
			}
			book, err := s.WatcherBook(project.ID)
			if err != nil || book.Ledger["board-patrol"].Weight != 1 || book.Ledger["board-patrol"].Level != WeightNormal {
				t.Fatalf("migration=%+v err=%v", book, err)
			}
			message, err := s.WakeOwner(project.ID, OwnerWake{Ingestion: "board-patrol", Kind: "stuck"}, "Check again")
			if err != nil || message.ID == 0 || message.Wake.Hush {
				t.Fatalf("wake=%+v err=%v", message, err)
			}
			var saved WatcherBook
			if err := readJSON(s.ledgerPath(project.ID), &saved); err != nil {
				t.Fatal(err)
			}
			ledger := saved.Ledger["board-patrol"]
			if ledger.Weight != 1 || ledger.Level != WeightNormal || ledger.Held != 0 || !ledger.PausedAt.IsZero() || ledger.Fired != 13 || len(ledger.Feedback) != 1 {
				t.Fatalf("saved=%+v", ledger)
			}
			if saved.Ledger["custom"].Level != WeightPaused || saved.Ledger["custom"].Held != 7 {
				t.Fatalf("custom monitor changed: %+v", saved.Ledger["custom"])
			}
		})
	}
}

// FEN-442: every wake counts as fired; the run's verdict counts as acted
// or ignored; ignored N times in a row raises one review trigger per
// streak; the person's answers to proposals count, and a rejection asks
// for a review.
func TestWatcherLedgerCounts(t *testing.T) {
	s, p, now := ledgerStore(t)
	for i := 0; i < 4; i++ {
		if _, err := s.WakeOwner(p.ID, OwnerWake{Ingestion: "board-patrol", Kind: "stuck", Finding: "stuck 20 min"}, "body"); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Minute)
	}
	if raised, _ := s.LedgerActed(p.ID, "board-patrol", true, 3); raised {
		t.Fatal("an acted wake raised a trigger")
	}
	for i, want := range []bool{false, false, true} {
		raised, err := s.LedgerActed(p.ID, "board-patrol", false, 3)
		if err != nil || raised != want {
			t.Fatalf("ignored wake %d: raised %v, want %v (%v)", i+1, raised, want, err)
		}
	}
	// A fourth ignored wake in the same streak doesn't raise it again.
	if raised, _ := s.LedgerActed(p.ID, "board-patrol", false, 3); raised {
		t.Fatal("raised twice in one streak")
	}
	if err := s.LedgerProposal(p.ID, "board-patrol", true, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.LedgerProposal(p.ID, "fen-12-recheck", false, "I check releases myself"); err != nil {
		t.Fatal(err)
	}
	b, _ := s.WatcherBook(p.ID)
	l := b.Ledger["board-patrol"]
	if l.Fired != 4 || l.Acted != 1 || l.Ignored != 4 || l.Accepted != 1 || l.Rejected != 0 {
		t.Fatalf("board-patrol ledger %+v", *l)
	}
	if r := b.Ledger["fen-12-recheck"]; r.Rejected != 1 || r.Fired != 0 {
		t.Fatalf("rejected watcher %+v", *r)
	}
	kinds := WatcherTriggerKinds(b.Pending)
	if strings.Join(kinds, ",") != "ignored_streak,proposal_rejected" {
		t.Fatalf("pending triggers %v", kinds)
	}
	if !strings.Contains(b.Pending[1].Text, "I check releases myself") {
		t.Fatalf("the reason is lost: %+v", b.Pending[1])
	}
	// An acted wake ends the streak, so the next one can be raised again.
	s.LedgerActed(p.ID, "board-patrol", true, 3)
	b, _ = s.WatcherBook(p.ID)
	if b.Ledger["board-patrol"].Ignored != 0 || b.Signals["ignored:board-patrol"] != (time.Time{}) {
		t.Fatalf("streak not reset: %+v %v", *b.Ledger["board-patrol"], b.Signals)
	}
	// The list API carries the ledger for the cards.
	list := IngestionList{Ingestions: nil}.WithLedger(b)
	if list.Ledger != nil {
		t.Fatal("ledger for watchers not listed")
	}
}

// Triggers of the same kind about the same thing wait as one.
func TestWatcherTriggersMerge(t *testing.T) {
	s, p, _ := ledgerStore(t)
	s.AddWatcherTriggers(p.ID, WatcherTrigger{Kind: "thread_done", Ref: "NR-1"}, WatcherTrigger{Kind: "thread_done", Ref: "NR-2"})
	s.AddWatcherTriggers(p.ID, WatcherTrigger{Kind: "thread_done", Ref: "NR-1", Text: "again"})
	b, _ := s.WatcherBook(p.ID)
	if len(b.Pending) != 2 || b.Pending[0].Text != "again" {
		t.Fatalf("pending %+v", b.Pending)
	}
}

// The patrol's stuck logic is versioned: v1 is the built-in rule, an
// approved change is a new version, a rollback is a newer version with the
// old logic, and the lessons concept lists them.
func TestPatrolLogicVersions(t *testing.T) {
	s, p, _ := ledgerStore(t)
	l, v := s.PatrolLogicOf(p.ID)
	if v != 1 || l.StuckAfter("Fix the menu", false) != 20*time.Minute || l.StuckAfter("x", true) != 20*time.Minute {
		t.Fatalf("v1 = %d %+v", v, l)
	}
	next := json.RawMessage(`{"stuck":{"after":"20m","command_running":"longer","command_after":"90m","slow":[{"words":["CPU","profil"],"after":"1h","why":"profiling is silent"}]}}`)
	if v, err := s.ApplyWatcherLogic(p.ID, "board-patrol", next, 42, "shiqimei", "6 of 8 nudges interrupted a running build"); err != nil || v != 2 {
		t.Fatal(v, err)
	}
	l, v = s.PatrolLogicOf(p.ID)
	switch {
	case v != 2:
		t.Fatalf("version %d", v)
	case l.StuckAfter("Fix the menu", false) != 20*time.Minute:
		t.Fatal("plain thread")
	case l.StuckAfter("Fix the menu", true) != 90*time.Minute:
		t.Fatal("a running command waits longer")
	case l.StuckAfter("继续压低空闲 CPU", false) != time.Hour:
		t.Fatal("a slow kind of thread waits longer")
	}
	if _, err := s.ApplyWatcherLogic(p.ID, "board-patrol", json.RawMessage(`{"stuck":{"after":"1m"}}`), 0, "x", ""); err == nil {
		t.Fatal("accepted a 1 min stuck rule")
	}
	if _, err := s.ApplyWatcherLogic(p.ID, "fen-12-recheck", next, 0, "x", ""); err != ErrNoLogic {
		t.Fatalf("logic for a watcher without versioned logic: %v", err)
	}
	if v, err := s.RollbackWatcherLogic(p.ID, "board-patrol", 1, "shiqimei", "v2 missed dead threads"); err != nil || v != 3 {
		t.Fatal(v, err)
	}
	l, v = s.PatrolLogicOf(p.ID)
	if v != 3 || l.StuckAfter("Fix the menu", true) != 20*time.Minute {
		t.Fatalf("rollback: v%d %+v", v, l)
	}
	f, _ := s.WatcherLogic(p.ID)
	if h := f.Logic["board-patrol"]; len(h.Versions) != 3 || h.Versions[1].Proposal != 42 || h.Versions[2].From != 2 {
		t.Fatalf("history %+v", h)
	}
	data, err := os.ReadFile(filepath.Join(s.KnowledgePath(p.ID), "watcher-lessons.md"))
	if err != nil || !strings.Contains(string(data), "v3 (in force)") || !strings.Contains(string(data), "rollback to v1") {
		t.Fatalf("knowledge: %v\n%s", err, data)
	}
}

// Outcomes count per version; enough clear negatives ask for a review of
// the version's logic once, and a new version with enough outcomes asks
// for a comparison.
func TestWatcherOutcomesPerVersion(t *testing.T) {
	s, p, _ := ledgerStore(t)
	judge := func(version int, verdicts ...string) {
		for _, v := range verdicts {
			o, err := s.AddWatcherOutcome(p.ID, WatcherOutcome{Watcher: "board-patrol", Version: version, Ref: "NR-1", Number: 1, Kind: "stuck", Verb: "follow_up", Gap: 22, Running: "Bash: cargo build --release"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.JudgeWatcherOutcome(p.ID, o.ID, v, "why", "still building"); err != nil {
				t.Fatal(err)
			}
		}
	}
	judge(1, OutcomeNegative, OutcomePositive, OutcomeUnclear, OutcomeNegative)
	b, _ := s.WatcherBook(p.ID)
	if len(b.Pending) != 0 {
		t.Fatalf("a review asked for on %d clear outcomes", 3)
	}
	judge(1, OutcomeNegative, OutcomeUnclear, OutcomePositive)
	b, _ = s.WatcherBook(p.ID)
	if len(b.Pending) != 1 || b.Pending[0].Kind != "outcomes_negative" || !strings.Contains(b.Pending[0].Text, "3 of its last 5") {
		t.Fatalf("pending %+v", b.Pending)
	}
	judge(1, OutcomeNegative)
	if b, _ = s.WatcherBook(p.ID); len(b.Pending) != 1 {
		t.Fatal("raised twice for one version")
	}
	judge(2, OutcomePositive, OutcomePositive, OutcomePositive, OutcomePositive, OutcomePositive)
	b, _ = s.WatcherBook(p.ID)
	if len(b.Pending) != 2 || b.Pending[1].Kind != "version_result" {
		t.Fatalf("pending %+v", b.Pending)
	}
	f, _ := s.WatcherLogic(p.ID)
	tally := f.Tally("board-patrol")
	if t1 := tally[1]; t1.Negative != 4 || t1.Positive != 2 || t1.Unclear != 2 {
		t.Fatalf("v1 %+v", t1)
	}
	if t2 := tally[2]; t2.Positive != 5 {
		t.Fatalf("v2 %+v", t2)
	}
	if err := s.AddWatcherLesson(p.ID, WatcherLesson{Watcher: "board-patrol", Version: 1, Lesson: "A running build is not stuck.", Evidence: "4 of 6 nudges interrupted a running build"}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWatcherLesson(p.ID, WatcherLesson{Watcher: "board-patrol", Lesson: "no evidence"}); err == nil {
		t.Fatal("a lesson without evidence")
	}
	data, _ := os.ReadFile(filepath.Join(s.KnowledgePath(p.ID), "watcher-lessons.md"))
	if !strings.Contains(string(data), "Evidence: 4 of 6 nudges interrupted a running build") {
		t.Fatalf("knowledge:\n%s", data)
	}
}

// FEN-442 on FEN-441's cards: a logic change is a proposal card; approving
// it makes a new version, and every answer counts in the ledger.
func TestLogicProposalCards(t *testing.T) {
	s, p, _ := ledgerStore(t)
	logic := json.RawMessage(`{"stuck":{"after":"20m","command_running":"skip"}}`)
	if _, err := s.ProposeWatcherLogic(p.ID, "board-patrol", json.RawMessage(`{"stuck":{"after":"20m"}}`), "same as now", 0); err == nil {
		t.Fatal("proposed the logic already in force")
	}
	m, err := s.ProposeWatcherLogic(p.ID, "board-patrol", logic, "6 of the last 8 nudges interrupted a running build.", 0)
	if err != nil || m.Proposal.Action != ProposeLogic || m.Proposal.Logic.From != 1 {
		t.Fatal(m, err)
	}
	// A newer card supersedes it.
	m2, err := s.ProposeWatcherLogic(p.ID, "board-patrol", json.RawMessage(`{"stuck":{"after":"30m","command_running":"skip"}}`), "Also wait longer.", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideWatcher(p.ID, m.ID, DecideApprove, "shiqimei", ""); err == nil {
		t.Fatal("approved a superseded card")
	}
	out, err := s.DecideWatcher(p.ID, m2.ID, DecideApprove, "shiqimei", "")
	if err != nil || out.Proposal.State != ProposalApproved || out.Proposal.Logic.Version != 2 {
		t.Fatal(out.Proposal, err)
	}
	l, v := s.PatrolLogicOf(p.ID)
	if v != 2 || l.StuckAfter("x", true) != 0 || l.StuckAfter("x", false) != 30*time.Minute {
		t.Fatalf("v%d %+v", v, l)
	}
	m3, _ := s.ProposeWatcherLogic(p.ID, "board-patrol", json.RawMessage(`{"stuck":{"after":"1h"}}`), "Slower.", 0)
	if _, err := s.DecideWatcher(p.ID, m3.ID, DecideReject, "shiqimei", "too slow for dead threads"); err != nil {
		t.Fatal(err)
	}
	// A reason given after the click is not a second answer.
	if _, err := s.DecideWatcher(p.ID, m3.ID, DecideReject, "shiqimei", "really too slow"); err != nil {
		t.Fatal(err)
	}
	b, _ := s.WatcherBook(p.ID)
	if l := b.Ledger["board-patrol"]; l.Accepted != 1 || l.Rejected != 1 {
		t.Fatalf("ledger %+v", *l)
	}
	if len(b.Pending) != 1 || b.Pending[0].Kind != "proposal_rejected" || !strings.Contains(b.Pending[0].Text, "too slow") {
		t.Fatalf("pending %+v", b.Pending)
	}
	if _, v := s.PatrolLogicOf(p.ID); v != 2 {
		t.Fatal("a rejected card changed the logic")
	}
}

// FEN-442, weight: the person's negative feedback makes a watcher quiet,
// then rare, then paused (with one notice for the person), never on one
// piece of feedback; positive feedback brings it back; resume clears it.
func TestWatcherWeight(t *testing.T) {
	s, p, now := ledgerStore(t)
	wake := func() MainMessage {
		m, err := s.WakeOwner(p.ID, OwnerWake{Ingestion: "custom-monitor", Kind: "stuck", Finding: "stuck 20 min"}, "body")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	level := func() *WatcherLedger { b, _ := s.WatcherBook(p.ID); return b.Ledger["custom-monitor"] }
	neg := func(n int) {
		for i := 0; i < n; i++ {
			if _, err := s.LedgerFeedback(p.ID, "custom-monitor", "said_noise", -1, "noise"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if m := wake(); m.ID == 0 || m.Wake.Hush {
		t.Fatal("a fresh watcher is held or hushed")
	}
	neg(2)
	if l := level(); l.Level != WeightNormal || l.Weight != 0.5 {
		t.Fatalf("two negatives moved it: %+v", *l)
	}
	neg(1)
	if l := level(); l.Level != WeightQuiet {
		t.Fatalf("three negatives: %+v", *l)
	}
	if m := wake(); m.ID == 0 || !m.Wake.Hush {
		t.Fatal("a quiet watcher's wake is not hushed")
	}
	// Positive feedback brings it back.
	s.LedgerFeedback(p.ID, "custom-monitor", "replied", 1, "")
	if l := level(); l.Level != WeightNormal {
		t.Fatalf("after a positive: %+v", *l)
	}
	neg(3)
	if l := level(); l.Level != WeightRare {
		t.Fatalf("rare: %+v", *l)
	}
	// At most one an hour, counting the last one delivered.
	if m := wake(); m.ID != 0 {
		t.Fatal("a rare watcher woke again within the hour")
	}
	*now = now.Add(61 * time.Minute)
	if m := wake(); m.ID == 0 || !m.Wake.Hush {
		t.Fatal("a rare watcher's wake after an hour is held or not hushed")
	}
	if m := wake(); m.ID != 0 {
		t.Fatal("a second wake within the hour went through")
	}
	*now = now.Add(61 * time.Minute)
	if m := wake(); m.ID == 0 {
		t.Fatal("held after an hour")
	}
	neg(4) // 10 negatives, 1 positive: weight 3/13
	l := level()
	if l.Level != WeightPaused || l.Held != 2 {
		t.Fatalf("paused: %+v", *l)
	}
	c, _ := s.Main(p.ID)
	notice := c.Messages[len(c.Messages)-1]
	if notice.Wake == nil || notice.Wake.Kind != "paused" || !strings.Contains(notice.Body, "Tell the person once") {
		t.Fatalf("no notice: %+v", notice)
	}
	if m := wake(); m.ID != 0 {
		t.Fatal("a paused watcher woke the owner agent")
	}
	s.LedgerFeedback(p.ID, "custom-monitor", "replied", 1, "")
	if level().Level != WeightPaused {
		t.Fatal("paused lifted without resume")
	}
	// Health trouble and the review always go through.
	if m, _ := s.WakeOwner(p.ID, OwnerWake{Ingestion: "custom-monitor", Kind: "health", Finding: "down"}, "down"); m.ID == 0 {
		t.Fatal("health wake held")
	}
	if err := s.ResumeWatcher(p.ID, "custom-monitor"); err != nil {
		t.Fatal(err)
	}
	if l := level(); l.Level != WeightNormal || l.Weight != 1 {
		t.Fatalf("resume: %+v", *l)
	}
	if m := wake(); m.ID == 0 || m.Wake.Hush {
		t.Fatal("resumed but still held")
	}
	b, _ := s.WatcherBook(p.ID)
	kinds := strings.Join(WatcherTriggerKinds(b.Pending), ",")
	for _, k := range []string{"weight_quiet", "weight_rare", "weight_paused", "weight_normal"} {
		if !strings.Contains(kinds, k) {
			t.Fatalf("no %s trigger in %s", k, kinds)
		}
	}
}
