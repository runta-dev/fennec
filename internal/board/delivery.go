package board

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Push-then-deliver (FEN-878). A feature or bug-fix thread's agent pushes
// its commit to main and reports at once with `thread reply pushed <sha>`;
// its session ends there. It does not wait for CI or for the batch build:
//
//   - In a project with a delivery lane (Project.Delivery), the thread goes
//     to Delivering. The lane reports each installed build with `queue
//     delivered`; every Delivering thread whose commit the build contains
//     moves to Review then, and its run ends with that time, so the owner
//     agent gets the usual review event and only checks the version.
//   - A batch build that fails is reported with `thread build-failed`; only
//     the thread(s) whose commit caused it are woken, with the log.
//   - A project without a lane sends `pushed` straight to Review.
const (
	// Pushed is the reply outcome: code is on main, delivery pending.
	Pushed = "pushed"
	// Delivering is the status of a pushed thread waiting for its build.
	// It is neither running (no slot, no stall) nor waiting for the person.
	Delivering = "delivering"
	// DeliveryBatch is Project.Delivery for a shared main batch lane that
	// builds and installs main for the person.
	DeliveryBatch = "batch"
)

// Push is the commit a thread's agent pushed and what became of it.
type Push struct {
	Commit string    `json:"commit"`
	At     time.Time `json:"at"`
	// Delivered is the installed build that contains Commit.
	Delivered *Delivery `json:"delivered,omitempty"`
	// Failed is the batch build that failed on Commit and woke the thread;
	// the same failure never wakes it twice.
	Failed string `json:"failed,omitempty"`
}

// Delivery is one installed build, as the project's delivery lane reports it.
type Delivery struct {
	Installed string    `json:"installed"`
	Version   string    `json:"version,omitempty"`
	Build     string    `json:"build,omitempty"`
	At        time.Time `json:"at"`
}

var (
	commitSHA  = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	buildLabel = regexp.MustCompile(`^[A-Za-z0-9_.+-]{1,120}$`)
)

// ValidCommit reports a lowercase hex commit id of 7 to 40 characters.
func ValidCommit(sha string) bool { return commitSHA.MatchString(sha) }

// Delivering lists a project's threads waiting for delivery, with the
// commit each waits for.
func (s Store) Delivering(project string) (map[int]string, error) {
	list, err := s.requestEntries(project)
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, c := range list {
		if c.sum.Status != Delivering {
			continue
		}
		r, err := s.Request(project, c.sum.Number)
		if err != nil || r.Status != Delivering || r.Push == nil {
			continue
		}
		out[r.Number] = r.Push.Commit
	}
	return out, nil
}

// Delivered moves the given Delivering threads to Review: d is installed and
// contains their commits (the caller checked against the repository). A
// thread whose commit changed since (a newer push) or that left Delivering
// is skipped. It returns the threads moved.
func (s Store) Delivered(project string, contains map[int]string, d Delivery) ([]int, error) {
	if !ValidCommit(d.Installed) || (d.Version != "" && !buildLabel.MatchString(d.Version)) || (d.Build != "" && !buildLabel.MatchString(d.Build)) {
		return nil, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	if d.At.IsZero() {
		d.At = s.now()
	}
	var moved []int
	for n, commit := range contains {
		r, err := s.Request(project, n)
		if err != nil || r.Status != Delivering || r.Push == nil || r.Push.Commit != commit || len(r.Runs) == 0 || len(r.Messages) >= 2000 {
			continue
		}
		now := s.now()
		delivered := d
		r.Push.Delivered = &delivered
		body := "✓ Installed " + shortSHA(d.Installed)
		if d.Version != "" {
			body = "✓ Installed " + d.Version + " (" + shortSHA(d.Installed) + ")"
		}
		body += ", contains " + shortSHA(commit)
		run := r.Runs[len(r.Runs)-1]
		id := len(r.Messages) + 1
		r.Messages = append(r.Messages, Message{UID: randomID(), RunID: run.ID, ID: id, Author: "fennec", Body: body, At: now})
		if r.Delivered == id-1 {
			r.Delivered = id
		}
		// The run ends now, as resolved: the owner agent's review event
		// fires once, with the installed build in the thread.
		r.Status, r.Updated = Review, now
		recordRun(&r, Resolved, now)
		if err := s.commit(s.requestPath(project, n), r); err != nil {
			return moved, err
		}
		moved = append(moved, n)
	}
	return moved, nil
}

// BuildFailed wakes the Delivering threads the caller found to have broken
// the batch build failed (a build id or the failed commit): a new run of
// each starts with the failure and log, like the person's follow-up. Other
// Delivering threads stay as they are.
func (s Store) BuildFailed(project string, culprits map[int]string, failed, log string) ([]int, error) {
	if !buildLabel.MatchString(failed) {
		return nil, ErrInvalid
	}
	const maxLog = 12000
	if len(log) > maxLog {
		log = "…" + log[len(log)-maxLog:]
	}
	var woken []int
	for n, commit := range culprits {
		r, err := s.Request(project, n)
		if err != nil || r.Status != Delivering || r.Push == nil || r.Push.Commit != commit || r.Push.Failed == failed {
			continue
		}
		body := fmt.Sprintf("The shared batch build %s failed, and your commit %s is the likely cause. Fix it on main and report `thread reply pushed <sha>` again. Do not run the full build or tests yourself to confirm; the next batch build does that.", failed, shortSHA(commit))
		if strings.TrimSpace(log) != "" {
			body += "\n\nBuild log (end):\n```\n" + strings.TrimSpace(log) + "\n```"
		}
		if err := s.markFailed(project, n, commit, failed); err != nil {
			return woken, err
		}
		if _, err := s.followUp(project, n, "fennec", body, nil, nil); err != nil {
			return woken, err
		}
		woken = append(woken, n)
	}
	return woken, nil
}

func (s Store) markFailed(project string, n int, commit, failed string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return err
	}
	if r.Push == nil || r.Push.Commit != commit {
		return ErrConflict
	}
	r.Push.Failed = failed
	return s.commit(s.requestPath(project, n), r)
}

func shortSHA(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}
