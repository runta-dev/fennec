package threadscheduler

import (
	"context"
	"time"

	"fennec/internal/board"
)

// Ender ends a terminal. Executors that can end their sessions reclaim the
// sessions of requests a person marked done.
type Ender interface {
	End(ctx context.Context, address string) error
}

// reclaim ends idle sessions of done, deleted or long-idle review requests, including sessions
// that reappeared after the one-shot board.Request.Reclaim flag was cleared.
// It only touches sessions this scheduler's location runs, never one an
// active request still uses, and never an agent in the middle of a turn
// (Session.Busy): that session is ended after its turn. Open background shells
// alone don't count as a turn. Once every session is gone the flag clears,
// but only on the side that ran the request last (Request.RunLocation): both
// schedulers see the flag, and the other side has nothing of its own to end.
//
// It also ends superseded sessions: a request that moved to a new session (a
// local run retried in the cloud, or the other way round) keeps the earlier
// terminal open, so the sidebar shows more sessions than the project has threads.
// Only the session of a request's latest run is kept.
// reclaim also reports whether a live terminal here belongs to a run on this
// computer (true when it can't tell): only those can need it later.
func (s Scheduler) reclaim(ctx context.Context, listed []Session) (hereLive bool) {
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	ender, ok := s.Executor.(Ender)
	if !ok {
		return false
	}
	projects, err := s.Store.Projects()
	if err != nil {
		s.report(err)
		return true
	}
	type item struct {
		project string
		request board.Summary
	}
	inUse := map[string]bool{}
	current := map[string]bool{}
	pending := []item{}
	stops := []item{}
	all := []board.Summary{}
	for _, p := range projects {
		// Read only: every 2 s, so the summaries aren't copied (FEN-468).
		list, err := s.Store.RequestsReadOnly(p.ID)
		if err != nil {
			s.report(err)
			return true
		}
		for _, r := range list {
			all = append(all, r)
			if r.Stop != nil {
				stops = append(stops, item{p.ID, r})
			}
			current[r.ExecutionSession()] = true
			if r.Status == board.Resolved || idleReview(r.Request, now) {
				pending = append(pending, item{p.ID, r})
				continue
			}
			inUse[r.Session] = true
			for _, run := range r.Runs {
				inUse[run.Session] = true
			}
		}
	}
	live := map[string][]Session{}
	for _, v := range listed {
		if v.State == "live" && v.ID != "" {
			live[v.ID] = append(live[v.ID], v)
		}
	}
	gone := map[string]bool{}
	end := func(t Session) bool {
		if gone[t.Address] {
			return true
		}
		attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := ender.End(attempt, t.Address)
		cancel()
		if err != nil {
			s.report(err)
			return false
		}
		gone[t.Address] = true
		return true
	}
	for _, r := range all {
		for _, run := range r.Runs {
			if run.Location == s.Store.Role && run.Session != "" && len(live[run.Session]) > 0 {
				hereLive = true
			}
		}
	}
	// A stop someone asked for (FEN-615) ends its session now, even in
	// the middle of a turn: that is what stopping means.
	for _, r := range stops {
		if !s.stop(r.project, r.request, listed, end) {
			hereLive = true
		}
	}
	ended := map[string]bool{}
	for _, terminal := range listed {
		if terminal.State != "live" || terminal.ID == "" || terminal.Address == "" || terminal.Project == "" || terminal.Request < 1 || terminal.Busy() || inUse[terminal.ID] {
			continue
		}
		deleted, err := s.Store.DeletedSession(terminal.Project, terminal.Request, terminal.ID, s.Store.Role)
		if err != nil {
			s.report(err)
			continue
		}
		if deleted {
			end(terminal)
		}
	}
	for _, r := range all {
		for _, run := range r.Runs {
			if run.Location != s.Store.Role || run.Session == "" || current[run.Session] || ended[run.Session] {
				continue
			}
			ended[run.Session] = true
			for _, t := range live[run.Session] {
				if !t.Busy() && t.Address != "" {
					end(t)
				}
			}
		}
	}
	if len(pending) == 0 {
		return hereLive
	}
	for _, it := range pending {
		done := true
		seen := map[string]bool{}
		for _, run := range it.request.Runs {
			if run.Location != s.Store.Role || run.Session == "" || seen[run.Session] || inUse[run.Session] {
				continue
			}
			seen[run.Session] = true
			for _, t := range live[run.Session] {
				if it.request.Status == board.Review && !idleReviewTerminal(t, it.project, it.request.Number, now) {
					done = false
					continue
				}
				if t.Busy() || t.Address == "" {
					done = false
					continue
				}
				if it.request.Status == board.Review && !s.reviewStillIdle(ctx, t, it.project, it.request.Number, now) {
					done = false
					continue
				}
				latest, err := s.Store.Request(it.project, it.request.Number)
				if err != nil || (latest.Status != board.Resolved && !(idleReview(latest, now) && latest.ExecutionSession() == t.ID && idleReviewTerminal(t, it.project, it.request.Number, now))) {
					done = false
					continue
				}
				if !end(t) {
					done = false
				}
			}
		}
		owner := it.request.RunLocation
		if done && it.request.Reclaim && (owner == "" || owner == s.Store.Role) {
			s.report(s.Store.Reclaimed(it.project, it.request.Number))
		}
	}
	return hereLive
}

const reviewIdleGrace = 30 * time.Minute

func idleReview(request board.Request, now time.Time) bool {
	if request.Status != board.Review || request.Stop != nil || len(request.Runs) == 0 || request.Updated.IsZero() || now.Sub(request.Updated) < reviewIdleGrace {
		return false
	}
	run := request.Runs[len(request.Runs)-1]
	return (run.Agent == "claude" || run.Agent == "codex") && run.State == board.Resolved && run.Finished != nil && !run.Finished.IsZero() && now.Sub(*run.Finished) >= reviewIdleGrace
}

func idleReviewTerminal(terminal Session, project string, number int, now time.Time) bool {
	return terminal.Project == project && terminal.Request == number && terminal.Status == "done" && !terminal.Background && !terminal.StatusAt.IsZero() && now.Sub(terminal.StatusAt) >= reviewIdleGrace
}

func (s Scheduler) reviewStillIdle(ctx context.Context, terminal Session, project string, number int, now time.Time) bool {
	listed, err := s.Executor.List(ctx)
	if err != nil {
		s.report(err)
		return false
	}
	for _, current := range listed {
		if current.Address == terminal.Address && current.ID == terminal.ID && current.State == "live" {
			return idleReviewTerminal(current, project, number, now)
		}
	}
	return false
}

// stop carries out request r's pending stop on this computer: it ends every
// live terminal of the stopped session, or labelled with the request, busy
// or not, then records it (board.Store.Stopped). Only the computer that runs
// the request acts. It reports false when a terminal could not be ended.
func (s Scheduler) stop(project string, r board.Summary, listed []Session, end func(Session) bool) bool {
	if r.RunLocation != "" && r.RunLocation != s.Store.Role {
		return true
	}
	session := r.Stop.Session
	ok := true
	for _, t := range listed {
		if t.State != "live" || t.Address == "" {
			continue
		}
		if t.ID != session && !(t.ID != "" && t.ID == r.ExecutionSession()) && !(t.Project == project && t.Request == r.Number) {
			continue
		}
		if !end(t) {
			ok = false
		}
	}
	if ok {
		_, err := s.Store.Stopped(project, r.Number, session)
		s.report(err)
	}
	return ok
}
