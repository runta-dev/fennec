package board

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Cross-run recovery memory (FEN-962). FEN-540 ended six times in 68 minutes
// with the same interactive-mode initialize 502, and every new run, nudge and
// retry started from nothing: nobody remembered that the same failure had
// already happened, nor what had been tried against it (FEN-591, section 4).
//
// A request now keeps one Recovery record: the normalized signature of its
// latest failure, how often it happened in a row, when, and the recovery
// actions taken since it first happened. It survives runs, nudges and
// retries, and is cleared by the first sign of real progress: a reply or a
// progress message from the agent. A different failure replaces it.
//
// The record goes to the worker in its next prompt (RecoveryNote), to the
// owner agent on the thread's event and the patrol's report, and once the
// same signature reaches RecoveryRepeatAt it is a repeated failure: the board
// patrol stops nudging it and a plain retry from the owner agent waits for
// RecoveryRetryAfter, doubling each further time.

// RecoveryRepeatAt is how many failures with the same signature, in a row and
// without progress, make a repeated failure. The first can be transient (an
// upstream 502 often is), and the second already had one recovery attempt
// behind it; a third identical failure means that attempt did not change
// anything, and the same attempt again will not either.
const RecoveryRepeatAt = 3

// RecoveryBackoff is the first wait before a plain retry of a repeated
// failure; it doubles for each further identical failure, up to
// recoveryBackoffMax. FEN-540's failures came 11 to 17 minutes apart, the
// length of one blind recovery cycle, so this allows at most one plain retry
// per cycle at first, then fewer; a failure that was transient after all
// still gets retried later without anyone stepping in.
var RecoveryBackoff = 15 * time.Minute

const recoveryBackoffMax = 2 * time.Hour

// maxRecoveryTried caps the recovery actions kept; the oldest go first.
const maxRecoveryTried = 6

// PatrolNudgeMarker is in every follow-up the board patrol types into a
// session, so the recovery record can name it as the patrol's nudge.
const PatrolNudgeMarker = "(noticed by the board patrol)"

// Recovery is a request's latest failure and what was tried since.
type Recovery struct {
	// Kind is where the failure was seen: a failure code, "stalled", or
	// the patrol's reason a turn ended (api_error, agent_error).
	Kind string `json:"kind"`
	// Signature is Kind plus the normalized failure text.
	Signature string `json:"signature"`
	// Sample is the failure as last seen, on one line and clipped.
	Sample string    `json:"sample,omitempty"`
	Count  int       `json:"count"`
	First  time.Time `json:"first"`
	Last   time.Time `json:"last"`
	// Run is the run the last failure was noted in.
	Run   string            `json:"run,omitempty"`
	Tried []RecoveryAttempt `json:"tried,omitempty"`
}

// RecoveryAttempt is one recovery action taken against the failure.
type RecoveryAttempt struct {
	Action string    `json:"action"`
	At     time.Time `json:"at"`
}

// Repeated reports a repeated failure (RecoveryRepeatAt in a row).
func (r *Recovery) Repeated() bool { return r != nil && r.Count >= RecoveryRepeatAt }

// RetryAfter is when a plain retry of a repeated failure may run again; zero
// when it may run now.
func (r *Recovery) RetryAfter() time.Time {
	if !r.Repeated() {
		return time.Time{}
	}
	d := RecoveryBackoff
	for i := RecoveryRepeatAt; i < r.Count && d < recoveryBackoffMax; i++ {
		d *= 2
	}
	if d > recoveryBackoffMax {
		d = recoveryBackoffMax
	}
	return r.Last.Add(d)
}

var (
	signatureVolatile = regexp.MustCompile(`\b(?:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}|[0-9a-f]{12,}|\d{5,}|pid\s+\d+|\d+(?:\.\d+)?(?:ms|s|m|h)|\d{1,2}:\d{2}(?::\d{2})?)\b`)
	signatureNoise    = regexp.MustCompile(`[─━═…⏸◐◑◒◓·•]+`)
)

// FailureSignature normalizes a failure so the same failure matches across
// runs although ids, pids, durations, times, whitespace or a truncated tail
// differ: "api_error: api error: 502 claude code: …".
func FailureSignature(kind, text string) string {
	s := strings.ToLower(text)
	s = signatureVolatile.ReplaceAllString(s, "#")
	s = signatureNoise.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	s = strings.TrimRight(s, " .")
	if s == "" {
		s = "(no message)"
	}
	return kind + ": " + s
}

// noteFailure records a failure seen at at. A repeat of the latest one (same
// signature, not newer) changes nothing, so a failure noticed twice counts
// once.
func noteFailure(r *Request, kind, text string, at time.Time) bool {
	sig := FailureSignature(kind, text)
	sample := oneLineText(text, 200)
	run := ""
	if n := len(r.Runs); n > 0 {
		run = r.Runs[n-1].ID
	}
	rec := r.Recovery
	if rec != nil && rec.Signature == sig {
		if !at.After(rec.Last) {
			return false
		}
		rec.Count++
		rec.Last, rec.Sample, rec.Run = at, sample, run
		return true
	}
	r.Recovery = &Recovery{Kind: kind, Signature: sig, Sample: sample, Count: 1, First: at, Last: at, Run: run}
	return true
}

// noteRunFailure records how the current run ended, unless a failure was
// already noted in it: a stall or an unconfirmed run that follows an error
// the patrol saw is that error's consequence, not another failure.
func noteRunFailure(r *Request, kind, text string, at time.Time) {
	if rec := r.Recovery; rec != nil && len(r.Runs) > 0 && rec.Run == r.Runs[len(r.Runs)-1].ID {
		return
	}
	noteFailure(r, kind, text, at)
}

// noteRecovery records a recovery action while a failure is on record.
func noteRecovery(r *Request, action string, at time.Time) {
	if r.Recovery == nil {
		return
	}
	r.Recovery.Tried = append(r.Recovery.Tried, RecoveryAttempt{Action: oneLineText(action, 120), At: at})
	if n := len(r.Recovery.Tried); n > maxRecoveryTried {
		r.Recovery.Tried = append([]RecoveryAttempt(nil), r.Recovery.Tried[n-maxRecoveryTried:]...)
	}
}

// followUpAction names a follow-up as a recovery action.
func followUpAction(author, body string) string {
	if strings.Contains(body, PatrolNudgeMarker) {
		return "board patrol nudge to carry on in the same session"
	}
	if strings.TrimSpace(body) == "" {
		return "new run from " + author + " without new input"
	}
	return "follow-up from " + author + ": " + oneLineText(body, 80)
}

// NoteFailure records a failure the board patrol saw in a run's session
// (a turn that ended on an error) at the time it happened.
func (s Store) NoteFailure(project string, n int, kind, text string, at time.Time) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if at.IsZero() {
		at = s.now()
	}
	if !noteFailure(&r, kind, text, at) {
		return r, nil
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// RecoveryLines describes the record for the owner agent and the patrol's
// report: how often, since when, what was tried, and what to do now.
func RecoveryLines(rec *Recovery, loc *time.Location) string {
	if rec == nil {
		return ""
	}
	var b strings.Builder
	if rec.Count > 1 {
		fmt.Fprintf(&b, "Same failure %d times in a row without progress (first %s, last %s): %s\n", rec.Count, LocalTime(rec.First, loc, "2006-01-02 15:04"), LocalTime(rec.Last, loc, "15:04"), rec.Sample)
	} else {
		fmt.Fprintf(&b, "Failed once so far (%s): %s\n", LocalTime(rec.Last, loc, "2006-01-02 15:04"), rec.Sample)
	}
	if t := triedText(rec, loc); t != "" {
		fmt.Fprintf(&b, "Already tried: %s\n", t)
	}
	if rec.Repeated() {
		fmt.Fprintf(&b, "Repeated failure: do not retry or nudge it the same way again. Find the root cause, change the approach (a fresh thread with the context and progress, another agent or execution path), or report it blocked with what only the person can give. A plain retry is held back until %s.\n", LocalTime(rec.RetryAfter(), loc, "15:04"))
	} else if rec.Count > 1 {
		b.WriteString("Do not send the same nudge or retry that already failed; change something first.\n")
	}
	return b.String()
}

func triedText(rec *Recovery, loc *time.Location) string {
	parts := make([]string, 0, len(rec.Tried))
	for _, a := range rec.Tried {
		parts = append(parts, fmt.Sprintf("%s (%s)", a.Action, a.At.In(loc).Format("15:04")))
	}
	return strings.Join(parts, "; ")
}

// RecoveryNote is the short context a worker gets with its next prompt while
// a failure is on record: what failed, how often, what was tried, and to
// change the approach instead of repeating it.
func RecoveryNote(p Project, r Request) string {
	rec := r.Recovery
	if rec == nil {
		return ""
	}
	loc := p.Location()
	var b strings.Builder
	b.WriteString("\n\nEarlier failures in this thread (kept across runs): ")
	if rec.Count > 1 {
		fmt.Fprintf(&b, "the same failure has happened %d times in a row, first %s, last %s: %q.", rec.Count, LocalTime(rec.First, loc, "2006-01-02 15:04"), LocalTime(rec.Last, loc, "15:04"), rec.Sample)
	} else {
		fmt.Fprintf(&b, "the last run failed at %s: %q.", LocalTime(rec.Last, loc, "2006-01-02 15:04"), rec.Sample)
	}
	if t := triedText(rec, loc); t != "" {
		fmt.Fprintf(&b, " Already tried: %s.", t)
	}
	if rec.Count > 1 {
		b.WriteString(" Do not repeat what was already tried: find out why it fails and change the approach, or, if it cannot get past it, report it blocked (reply failed) with the failure, what was tried and what is needed.")
	} else {
		b.WriteString(" Check what caused it before carrying on.")
	}
	b.WriteString("\n")
	return b.String()
}
