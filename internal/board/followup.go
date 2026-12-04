package board

// Message UIDs survive concurrent replica merges, unlike display row numbers.
func (r Request) HasPendingFollowUp() bool {
	return len(r.PendingFollowUps()) > 0
}

// LegacyQueued is the status older builds filed requests with. A board can
// still hold it: requests that were waiting when Fennec was updated, and ones
// an older Mac writes into its replica (FEN-332).
const LegacyQueued = "queued"

// StartLeftovers starts the requests that need a run but did not get one in
// the write that asked for it: "queued" ones from older builds, and finished
// ones whose follow-up arrived by replication from an older Mac (its client
// wrote the reply into the Mac's board, not through this computer). Each
// gets its run and session now; nothing waits.
func (s Store) StartLeftovers() (int, error) {
	unlock, err := s.lock()
	if err != nil {
		return 0, err
	}
	type begun struct {
		p       Project
		r       Request
		release func()
	}
	var started []begun
	defer func() {
		unlock()
		for _, b := range started {
			s.launch(b.p, b.r, b.release)
		}
	}()
	projects, err := s.Projects()
	if err != nil {
		return 0, err
	}
	for _, p := range projects {
		if p.Archived {
			continue
		}
		list, err := s.requestEntries(p.ID)
		if err != nil {
			return len(started), err
		}
		for _, c := range list {
			item := c.sum
			switch item.Status {
			case LegacyQueued:
			case NeedsYou, Review, Delivering, Failed, Resolved:
				// The cached summary says whether a follow-up is pending, so
				// only those requests are read in full (FEN-275).
				if !c.followUp {
					continue
				}
			default:
				continue
			}
			r, err := s.Request(p.ID, item.Number)
			if err != nil {
				return len(started), err
			}
			if r.Status != LegacyQueued && !r.HasPendingFollowUp() {
				continue
			}
			s.begin(p, &r, s.now())
			release := s.holdStart(r)
			if err = s.commit(s.requestPath(p.ID, r.Number), r); err != nil {
				if release != nil {
					release()
				}
				return len(started), err
			}
			started = append(started, begun{p, r, release})
		}
	}
	return len(started), nil
}

// PendingFollowUps are the person's messages that no run has been given yet.
func (r Request) PendingFollowUps() []Message {
	seen := map[string]bool{}
	for _, run := range r.Runs {
		for _, id := range run.InputUIDs {
			seen[id] = true
		}
	}
	out := []Message{}
	for _, m := range r.Messages {
		if m.FollowUp && !seen[m.UID] {
			out = append(out, m)
		}
	}
	return out
}

// Steer records that messages the person sent while the agent was working
// were typed into its running session (FEN-169), so they belong to the
// current run: its reply answers them and they don't start another run.
func (s Store) Steer(project string, n int, session string, uids []string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Status != Working || r.Session != session || len(r.Runs) == 0 || r.Runs[len(r.Runs)-1].State != "running" {
		return r, ErrConflict
	}
	run := &r.Runs[len(r.Runs)-1]
	given := map[string]bool{}
	for _, id := range run.InputUIDs {
		given[id] = true
	}
	want := map[string]bool{}
	for _, id := range uids {
		want[id] = true
		if !given[id] {
			run.InputUIDs = append(run.InputUIDs, id)
			given[id] = true
		}
	}
	for _, m := range r.Messages {
		if want[m.UID] && m.ID > r.Delivered {
			r.Delivered = m.ID
		}
	}
	r.Updated = s.now()
	return r, s.commit(s.requestPath(project, n), r)
}
