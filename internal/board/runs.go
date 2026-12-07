package board

import (
	"fennec/internal/preview"
	"os"
	"sort"
	"strings"
	"time"
)

type Run struct {
	Principal string `json:"principal,omitempty"`
	Epoch     uint64 `json:"epoch,omitempty"`
	ID        string `json:"id"`
	Agent     string `json:"agent,omitempty"`
	// Model is what the agent started on (FEN-743): the thread's own
	// model, else the agent's default when it could be read.
	Model      string     `json:"model,omitempty"`
	InputAfter int        `json:"input_after,omitempty"`
	InputUIDs  []string   `json:"input_uids,omitempty"`
	Session    string     `json:"session"`
	Location   string     `json:"location"`
	State      string     `json:"state"`
	Started    time.Time  `json:"started"`
	Finished   *time.Time `json:"finished,omitempty"`
}

// ExecutionSession is independent of the run token used to fence late replies.
func (r Request) ExecutionSession() string {
	if len(r.Runs) > 0 {
		return r.Runs[len(r.Runs)-1].Session
	}
	return r.Session
}

func (s Store) BindSession(project string, n int, run, session string) error {
	return s.BindRun(project, n, run, session, "")
}

// BindRun is BindSession that also records the model the run's agent
// started on (FEN-743), so the thread shows what it really runs; "" keeps
// what is recorded.
func (s Store) BindRun(project string, n int, run, session, model string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return err
	}
	if !sessionRef.MatchString(session) {
		return ErrInvalid
	}
	if r.Session != run || len(r.Runs) == 0 {
		return ErrConflict
	}
	last := &r.Runs[len(r.Runs)-1]
	if model != "" && !modelPattern.MatchString(model) {
		model = ""
	}
	if last.Session == session && (model == "" || last.Model == model) {
		return nil
	}
	last.Session = session
	if model != "" {
		last.Model = model
	}
	r.Updated = s.now()
	return s.commit(s.requestPath(project, n), r)
}

func recordRun(r *Request, state string, now time.Time) {
	if len(r.Runs) == 0 {
		return
	}
	run := &r.Runs[len(r.Runs)-1]
	run.State = state
	if state == Resolved || state == Failed || state == NeedsYou {
		run.Finished = &now
	}
}

func sortRequests(list []Summary) {
	sort.SliceStable(list, func(i, j int) bool { return requestBefore(list[i], list[j]) })
}

// requestBefore is the list order: needs you, failed, review, working, the
// rest; newest first within a group, then by number. FEN-693: Running is
// newest filed first: a running request's Updated moves with each bit of
// output, and ordering by it swapped the running rows every few seconds.
func requestBefore(a, b Summary) bool {
	return headBefore(headOf(a), headOf(b))
}

func headBefore(a, b summaryHead) bool {
	group := func(status string) int {
		switch status {
		case NeedsYou:
			return 0
		case Failed:
			return 1
		case Review:
			return 2
		case Working:
			return 3
		default:
			return 4
		}
	}
	if group(a.Status) != group(b.Status) {
		return group(a.Status) < group(b.Status)
	}
	if a.Status == Working && b.Status == Working && !a.Created.Equal(b.Created) {
		return a.Created.After(b.Created)
	}
	if !a.Updated.Equal(b.Updated) {
		return a.Updated.After(b.Updated)
	}
	return a.Number < b.Number
}

// Continue retains the CLI's explicit empty-retry operation. The forum uses
// FollowUp with text and/or images.
func (s Store) Continue(project string, n int, author, body string) (Request, error) {
	return s.FollowUp(project, n, author, body, nil)
}

// Retry is the explicit retry an unconfirmed, failed or needs-you request
// waits for: Fennec never relaunches those by itself (see Fail and
// Reconcile). The request starts a new run at once, without new input; a
// late reply from the old session no longer matches the request and is
// refused (see Complete). Requests that are running, awaiting review or done
// are left alone.
func (s Store) Retry(project string, n int) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Status != Unknown && r.Status != Failed && r.Status != NeedsYou {
		return r, ErrConflict
	}
	p, err := s.Project(project)
	if err != nil {
		return r, err
	}
	noteRecovery(&r, "retry: a new run of the same request", s.now())
	return s.commitBegun(p, r)
}

// commitBegun gives r a new run, saves it and starts its session. It runs
// under the board lock (see launch).
func (s Store) commitBegun(p Project, r Request) (Request, error) {
	s.begin(p, &r, s.now())
	release := s.holdStart(r)
	if err := s.commit(s.requestPath(p.ID, r.Number), r); err != nil {
		if release != nil {
			release()
		}
		return r, err
	}
	s.launch(p, r, release)
	return r, nil
}

// FollowUp adds the person's message. While a run is going it is typed into
// that run's session (FEN-169); otherwise the request starts a new run at
// once (FEN-332).
func (s Store) FollowUp(project string, n int, author, body string, attachments []Attachment) (Request, error) {
	return s.followUp(project, n, author, body, attachments, nil)
}

// FeedbackFollowUp is a follow-up from an external user, such as a message
// in the Discord thread a Feedback request came from (FEN-226). Like a
// person's reply, it is typed into the running agent's session or starts a
// new run.
func (s Store) FeedbackFollowUp(project string, n int, from External, body string) (Request, error) {
	if !from.Valid() || body == "" {
		return Request{}, ErrInvalid
	}
	return s.followUp(project, n, from.Name, body, nil, &from)
}

func (s Store) followUp(project string, n int, author, body string, attachments []Attachment, from *External) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Status == Unknown && body == "" && len(attachments) == 0 {
		return r, ErrConflict
	}
	if !validText(author, 80) || (body != "" && !validText(body, maxBody)) || len(r.Messages) >= 2000 {
		return r, ErrInvalid
	}
	images, err := s.validateAttachments(attachments)
	if err != nil {
		return r, err
	}
	now := s.now()
	if body != "" || len(images) > 0 {
		id := len(r.Messages) + 1
		r.Messages = append(r.Messages, Message{UID: randomID(), FollowUp: true, ID: id, Author: author, External: from, Body: body, Attachments: images, At: now})
	}
	noteRecovery(&r, followUpAction(author, body), now)
	if r.Status == Working || r.Status == Unknown {
		r.Updated = now
		return r, s.commit(s.requestPath(project, n), r)
	}
	p, err := s.Project(project)
	if err != nil {
		return r, err
	}
	return s.commitBegun(p, r)
}

// Complete fences late replies against the currently assigned session.
func (s Store) Complete(project string, n int, session, agent, body, outcome string) (Request, error) {
	if outcome == Done {
		// Closing needs a reason; that goes through Close.
		return Request{}, ErrInvalid
	}
	return s.complete(project, n, session, agent, body, outcome, "", "")
}

// CompleteWithKey is Complete for one `thread reply` command: a retry with
// the same idempotency key changes nothing, while the same words in a new
// command are a new message (FEN-937).
func (s Store) CompleteWithKey(project string, n int, session, agent, body, outcome, key string) (Request, error) {
	if outcome == Done {
		return Request{}, ErrInvalid
	}
	return s.complete(project, n, session, agent, body, outcome, "", key)
}

// IdempotencyKey is a new key for one agent command (FEN-937), unless the
// caller set FENNEC_IDEMPOTENCY_KEY to retry an earlier one.
func IdempotencyKey() string {
	if key := strings.TrimSpace(os.Getenv("FENNEC_IDEMPOTENCY_KEY")); key != "" && validText(key, 128) {
		return key
	}
	return randomID()
}

// hasKey reports whether a run already posted a message with this
// idempotency key.
func (r Request) hasKey(session, key string) bool {
	if key == "" {
		return false
	}
	for _, m := range r.Messages {
		if m.RunID == session && m.Key == key {
			return true
		}
	}
	return false
}

// Close is an agent marking its request done itself, which it may do only
// when the request needed no code change: already fixed, a duplicate, spam,
// not a bug (FEN-220). Work that changed code goes to Review through
// Complete, for the owner to check. The reason is required; the thread ends
// with who closed the request, when and why. Body, if any, is the agent's
// last message before that.
func (s Store) Close(project string, n int, session, agent, body, reason string) (Request, error) {
	reason = strings.TrimSpace(reason)
	if !validText(reason, maxReason) {
		return Request{}, ErrInvalid
	}
	return s.complete(project, n, session, agent, strings.TrimSpace(body), Done, reason, "")
}

// CloseWithKey is Close for one `thread reply … done` command (see
// CompleteWithKey).
func (s Store) CloseWithKey(project string, n int, session, agent, body, reason, key string) (Request, error) {
	reason = strings.TrimSpace(reason)
	if !validText(reason, maxReason) {
		return Request{}, ErrInvalid
	}
	return s.complete(project, n, session, agent, strings.TrimSpace(body), Done, reason, key)
}

func (s Store) complete(project string, n int, session, agent, body, outcome, reason, key string) (Request, error) {
	body, previews, decodeErr := preview.DecodeReply(body)
	if decodeErr != nil {
		return Request{}, ErrInvalid
	}
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	// A run someone stopped no longer reports (FEN-615): its session is
	// being ended, and the thread already shows what the stop decided.
	if r.Session != session || r.Agent != agent || r.Stop != nil && r.Stop.Session == r.ExecutionSession() {
		return r, ErrConflict
	}
	// An agent cannot mark a request done; its finished work awaits review.
	status := outcome
	switch outcome {
	case Resolved:
		status = Review
	case Done:
		status = Resolved
		// Only requests from a channel may be closed by their agent (FEN-255).
		if !r.FromChannel() {
			return r, ErrOwnerRequest
		}
		// A repeated close (a retried command) changes nothing.
		if c := r.Closed; r.Status == Resolved && c != nil && c.By == agent && c.Run == session && c.Reason == reason {
			return r, nil
		}
	}
	previews = s.enrichPreviews(previews)
	// A retried command (same idempotency key) changes nothing. The same
	// words in a new command are a new message: matching by text swallowed a
	// repeated "still waiting on CI" (FEN-937).
	if r.hasKey(session, key) {
		return r, nil
	}
	// The run that just reported may add to its reply while no newer run has
	// taken the request (FEN-263): a message the person typed into its
	// session near the end counts as delivered to this run, so the answer to
	// it can only come from this run, after its first reply.
	if outcome != Done && r.reportedBy(session) {
		return s.addReply(project, n, r, agent, body, outcome, key, previews...)
	}
	// A stalled run's agent may still answer late (e.g. after a background
	// build it was waiting on); its reply supersedes the stall.
	if r.Status != Working && r.Status != Unknown && !r.Stalled() {
		return r, ErrConflict
	}
	if outcome != NeedsYou && outcome != Resolved && outcome != Failed && outcome != Done {
		return r, ErrInvalid
	}
	// Only handing over for review waits on the release and replies; a
	// close with a reason (Done) does not (FEN-230).
	if outcome == Resolved && FeedbackMissing(r) != "" {
		return r, ErrFeedbackPending
	}
	if (outcome != Done || body != "") && !validText(body, maxBody) || len(r.Messages) >= 2000 {
		return r, ErrInvalid
	}
	now := s.now()
	pending := r.HasPendingFollowUp()
	if outcome == Done && pending {
		// The person wrote while the agent was closing: the request goes
		// back to the agent instead, so the reason stays in the thread as
		// part of its message.
		body = strings.TrimSpace(body + "\n\n" + reason)
	}
	id := r.Delivered
	if body != "" {
		id = len(r.Messages) + 1
		r.Messages = append(r.Messages, Message{UID: randomID(), RunID: session, ID: id, Author: agent, Agent: agent, Body: body, At: now, Previews: previews, Key: key, Trace: r.replyTrace(session)})
	}
	// The agent's reply proves the run started; an unconfirmed-input note is stale.
	r.Status, r.Updated, r.Failure, r.FailureCode = status, now, "", ""
	// A reply is progress: the failure on record is over (FEN-962).
	r.Recovery = nil
	clearQuestion(&r)
	if !pending {
		r.Delivered = id
	}
	if outcome == Done {
		recordRun(&r, Resolved, now)
	} else {
		recordRun(&r, outcome, now)
	}
	if pending {
		// The person wrote after this run took its input: the next run
		// starts now with what they wrote.
		p, err := s.Project(project)
		if err != nil {
			return r, err
		}
		return s.commitBegun(p, r)
	}
	if outcome == Done {
		// Like a person's Mark done: the run's session ends once its agent stops.
		r.Closed = &Closure{By: agent, Run: session, Reason: reason, At: now}
		r.DoneAt = &now
		r.Reclaim = true
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// Structured failure_code values returned alongside human-readable Failure text (FEN-938).
const (
	FailureCodeStalled         = "stalled"
	FailureCodeAsking          = "asking"
	FailureCodeStopped         = "stopped"
	FailureCodeSessionEnded    = "session_ended"
	FailureCodeCouldNotStart   = "could_not_start"
	FailureCodeUnconfirmed     = "unconfirmed"
	FailureCodeNotSubmitted    = "not_submitted"
	FailureCodeNoAgent         = "no_agent"
	FailureCodeImagesMissing   = "images_missing"
	FailureCodeMessagesMissing = "messages_missing"
	FailureCodeAgentSignIn     = "agent_sign_in"
	FailureCodeOther           = "other"
)

// Fail retains the session identity after an uncertain mutation. Only an
// explicit retry may inspect and reuse it; a lost receipt never auto-launches.
func (s Store) Fail(project string, n int, session string) (Request, error) {
	return s.fail(project, n, session, false, FailureCodeUnconfirmed, "")
}

// FailWith is Fail with the reason the run could not start, shown on the
// request instead of the generic failure. The status and the retained session
// are the same as Fail's, so retrying works the same way.
func (s Store) FailWith(project string, n int, session, failure string) (Request, error) {
	return s.fail(project, n, session, false, FailureCodeOther, failure)
}

// FailWithCode is FailWith with a structured failure_code (FEN-938).
func (s Store) FailWithCode(project string, n int, session, code, failure string) (Request, error) {
	return s.fail(project, n, session, false, code, failure)
}

func (s Store) FailInput(project string, n int, session string) (Request, error) {
	return s.fail(project, n, session, true, FailureCodeUnconfirmed, "")
}

// NotSubmittedPrefix starts the failure of a run whose typed input Cursor
// never submitted or ingested: the text may sit in its input box or follow-ups
// queue, so it is not delivered. `fen session steer` reports the same words.
const NotSubmittedPrefix = "queued, not submitted: "

// SessionFinishedFailure is the reason when the agent's run has already ended,
// so no input can reach it.
const SessionFinishedFailure = "session is finished; start a new one with fen session create"

// FailInputWith is FailInput with the reason the input was not confirmed,
// shown on the request as "queued, not submitted: <reason>".
func (s Store) FailInputWith(project string, n int, session, reason string) (Request, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return s.FailInput(project, n, session)
	}
	return s.fail(project, n, session, true, FailureCodeNotSubmitted, NotSubmittedPrefix+reason)
}

// UnconfirmedFailure is shown on a run whose outcome is not known.
const UnconfirmedFailure = "Execution could not be confirmed"

func (s Store) fail(project string, n int, session string, input bool, code, failure string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Session != session || (r.Status != Working && !(input && r.Asking() && r.Answer != nil && r.Answer.Sent)) {
		return r, ErrConflict
	}
	if failure == "" {
		failure = UnconfirmedFailure
		code = FailureCodeUnconfirmed
	} else if code == "" {
		code = FailureCodeOther
	}
	r.Status, r.Failure, r.FailureCode, r.Updated = Unknown, failure, code, s.now()
	noteRunFailure(&r, code, failure, r.Updated)
	recordRun(&r, Unknown, r.Updated)
	// Only an attempted input delivery is uncertain. A launch that failed
	// before any input was sent is not, even when the thread has images
	// (FEN-11: such a run waited for a confirmation that could never come).
	if input {
		recordRun(&r, "input_unknown", r.Updated)
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// StalledFailure is shown on a request whose agent stopped without replying.
const StalledFailure = "The agent stopped without reporting back"

// AskingFailure is shown on a request whose agent is waiting for an answer in
// its own session (Claude Code's AskUserQuestion, a permission prompt).
const AskingFailure = "The agent is asking a question in its session"

// Stalled reports a run the scheduler stopped counting as running: its agent
// went idle without calling `thread reply` ("stalled"), or it is waiting for an
// answer in its session ("asking"). Either way a resumed agent runs again.
func (r Request) Stalled() bool {
	if r.Status != NeedsYou || len(r.Runs) == 0 {
		return false
	}
	state := r.Runs[len(r.Runs)-1].State
	return state == "stalled" || state == "asking"
}

// Asking reports a run whose agent is waiting for an answer in its session.
func (r Request) Asking() bool {
	return r.Stalled() && r.Runs[len(r.Runs)-1].State == "asking"
}

// Stall moves a running request whose agent has stopped without replying to
// needs-you, so it stops showing as running. The session is kept: a late reply
// still lands (see Complete) and a resumed agent puts it back to running (see
// ConfirmStarted). An asking run whose agent then stops (the question was
// dismissed) is stalled too.
func (s Store) Stall(project string, n int, session string) (Request, error) {
	return s.pause(project, n, session, "stalled", StalledFailure)
}

func (s Store) StallWithReason(project string, n int, session, reason string) (Request, error) {
	return s.pause(project, n, session, "stalled", reason)
}

func (s Store) StallWithReport(project string, n int, session, reason, report string) (Request, error) {
	return s.pauseWithReport(project, n, session, "stalled", reason, report)
}

// Ask moves a running request whose agent is waiting for an answer in its
// session to needs-you (THI-163). It stays there until the agent works again
// (see ConfirmStarted) or replies.
func (s Store) Ask(project string, n int, session string) (Request, error) {
	return s.pause(project, n, session, "asking", AskingFailure)
}

func (s Store) pause(project string, n int, session, state, failure string) (Request, error) {
	return s.pauseWithReport(project, n, session, state, failure, "")
}

func (s Store) pauseWithReport(project string, n int, session, state, failure, report string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	running := r.Status == Working && len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == "running"
	if r.Session != session || !running && !(state == "stalled" && r.Asking()) {
		return r, ErrConflict
	}
	now := s.now()
	code := FailureCodeStalled
	if state == "asking" {
		code = FailureCodeAsking
	}
	r.Status, r.Failure, r.FailureCode, r.Updated = NeedsYou, failure, code, now
	if state == "stalled" {
		noteRunFailure(&r, FailureCodeStalled, failure, now)
	}
	run := &r.Runs[len(r.Runs)-1]
	run.State, run.Finished = state, &now
	if report != "" && len(r.Messages) < 2000 {
		body := "Recovered from the agent session: this response was not submitted to the thread, and completion has not been confirmed.\n\n" + report
		if len(body) > maxBody {
			body = strings.ToValidUTF8(body[:maxBody-3], "") + "..."
		}
		id := 1
		if len(r.Messages) > 0 {
			id = r.Messages[len(r.Messages)-1].ID + 1
		}
		duplicate := false
		for _, message := range r.Messages {
			if message.RunID == session && message.Body == body {
				duplicate = true
				break
			}
		}
		if !duplicate {
			pending := r.HasPendingFollowUp()
			r.Messages = append(r.Messages, Message{UID: randomID(), RunID: session, ID: id, Author: r.Agent, Agent: r.Agent, Body: body, At: now, Trace: r.replyTrace(session)})
			if !pending {
				r.Delivered = id
			}
		}
	}
	if state != "asking" {
		clearQuestion(&r)
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// ConfirmStarted resolves an unconfirmed input delivery once the agent is seen
// working in the run's session. A thread session starts a turn only from input,
// so working after the delivery attempt proves the input arrived; a merely
// live session proves nothing and stays unknown (see Reconcile). It also puts
// a stalled run back to running when its agent resumes on its own.
func (s Store) ConfirmStarted(project string, n int, session string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	unconfirmed := r.Status == Unknown && len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == "input_unknown"
	if r.Session != session || !unconfirmed && !r.Stalled() {
		return r, ErrConflict
	}
	now := s.now()
	r.Status, r.Failure, r.FailureCode, r.Updated = Working, "", "", now
	clearQuestion(&r)
	run := &r.Runs[len(r.Runs)-1]
	run.State, run.Finished = "running", nil
	return r, s.commit(s.requestPath(project, n), r)
}

// Progress records what the current run is waiting on without ending it.
// Resource and verification waits stay working; the agent remains responsible
// for a native background completion or scheduled wakeup that resumes it.
func (s Store) Progress(project string, n int, session, agent, body string) (Request, error) {
	return s.ProgressWithKey(project, n, session, agent, body, "")
}

// ProgressWithKey is Progress for one `thread progress` command: a retry
// with the same idempotency key adds nothing, while a repeated update (the
// same "still waiting on CI" an hour later) is a new message (FEN-937).
func (s Store) ProgressWithKey(project string, n int, session, agent, body, key string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	if r.Session != session || r.Agent != agent || r.Status != Working || len(r.Runs) == 0 || r.Runs[len(r.Runs)-1].State != "running" || r.Stop != nil && r.Stop.Session == r.ExecutionSession() {
		return r, ErrConflict
	}
	if !validText(body, maxBody) || len(r.Messages) >= 2000 {
		return r, ErrInvalid
	}
	if r.hasKey(session, key) {
		return r, nil
	}
	now := s.now()
	id := r.Messages[len(r.Messages)-1].ID + 1
	r.Messages = append(r.Messages, Message{UID: randomID(), RunID: session, ID: id, Author: agent, Agent: agent, Body: body, At: now, Key: key})
	r.Updated = now
	r.Recovery = nil // progress (FEN-962)
	if r.Delivered == id-1 {
		r.Delivered = id
	}
	return r, s.commit(s.requestPath(project, n), r)
}

// ActivityEvery is how often a running request's agent at work in its live
// session moves the request's Updated time on: often enough that lists show
// it active between messages, rarely enough not to rewrite the request and
// wake every board watcher on each scheduler step.
var ActivityEvery = 30 * time.Second

// Touch records that a running request's agent is still at work in its live
// session: Updated moves to now, at most once every ActivityEvery. Its status
// and runs stay as they are.
func (s Store) Touch(project string, n int, session string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	running := r.Status == Working && len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == "running"
	if r.Session != session || !running {
		return r, ErrConflict
	}
	now := s.now()
	if now.Sub(r.Updated) < ActivityEvery {
		return r, nil
	}
	r.Updated = now
	return r, s.commit(s.requestPath(project, n), r)
}

// Reconcile accepts only a positive observation of the same session. Missing
// sessions and network failures remain unknown, never automatic retries.
func (s Store) Reconcile(project string, n int, session, state string) (Request, error) {
	unlock, err := s.lock()
	if err != nil {
		return Request{}, err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return r, err
	}
	// An asking run's terminal can end too (THI-176): its question goes with it.
	if r.Session != session || (r.Status != Working && r.Status != Unknown && !(state == "finished" && r.Asking())) {
		return r, ErrConflict
	}
	clearQuestion(&r)
	switch state {
	case "not_started":
		// Only a pre-launch rejection proves this. An absent session in a
		// listing or a lost spawn receipt must never use this transition.
		r.Status = Failed
		r.Failure = "The agent could not start"
		r.FailureCode = FailureCodeCouldNotStart
		recordRun(&r, Failed, s.now())
		if len(r.Runs) > 0 {
			r.Runs[len(r.Runs)-1].State = "not_started"
		}
	case "live":
		if len(r.Runs) > 0 && r.Runs[len(r.Runs)-1].State == "input_unknown" {
			return r, ErrConflict
		}
		r.Status = Working
		r.Failure = ""
		r.FailureCode = ""
		recordRun(&r, "running", s.now())
	case "finished":
		r.Status = Failed
		r.Failure = "The session ended without a result"
		r.FailureCode = FailureCodeSessionEnded
		recordRun(&r, Failed, s.now())
	default:
		return r, ErrInvalid
	}
	r.Updated = s.now()
	return r, s.commit(s.requestPath(project, n), r)
}

// Reclaimed records that a done request's sessions have been ended.
func (s Store) Reclaimed(project string, n int) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	r, err := s.Request(project, n)
	if err != nil {
		return err
	}
	if !r.Reclaim {
		return nil
	}
	r.Reclaim = false
	return s.commit(s.requestPath(project, n), r)
}

// reportedBy reports whether run session is the latest run and has already
// replied (resolved, failed or needs-you), with the request still waiting on
// the person, so nothing else owns it yet.
func (r Request) reportedBy(session string) bool {
	if len(r.Runs) == 0 {
		return false
	}
	last := r.Runs[len(r.Runs)-1]
	if last.ID != session || last.Finished == nil {
		return false
	}
	switch last.State {
	case Resolved, Failed, NeedsYou:
	default:
		return false
	}
	switch r.Status {
	case Review, NeedsYou, Failed:
		return true
	}
	return false
}

// addReply appends another reply from the run that already reported. Its
// outcome replaces the earlier one.
func (s Store) addReply(project string, n int, r Request, agent, body, outcome, key string, previews ...PreviewReference) (Request, error) {
	if outcome != NeedsYou && outcome != Resolved && outcome != Failed {
		return r, ErrInvalid
	}
	if !validText(body, maxBody) || len(r.Messages) >= 2000 {
		return r, ErrInvalid
	}
	if outcome == Resolved && FeedbackMissing(r) != "" {
		return r, ErrFeedbackPending
	}
	now := s.now()
	id := len(r.Messages) + 1
	session := r.Runs[len(r.Runs)-1].ID
	previews = s.enrichPreviews(previews)
	r.Messages = append(r.Messages, Message{UID: randomID(), RunID: session, ID: id, Author: agent, Agent: agent, Body: body, At: now, Previews: previews, Key: key, Trace: r.replyTrace(session)})
	r.Updated = now
	status := outcome
	if outcome == Resolved {
		status = Review
	}
	r.Status, r.Failure, r.FailureCode, r.Delivered = status, "", "", id
	r.Recovery = nil
	clearQuestion(&r)
	recordRun(&r, outcome, now)
	return r, s.commit(s.requestPath(project, n), r)
}
