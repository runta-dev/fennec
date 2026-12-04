package threadscheduler

import (
	"context"
	"errors"
	"fennec/internal/audit"
	"fennec/internal/board"
	"fennec/internal/placement"
	r "fennec/internal/runtime"
	"fennec/internal/tailnet"
	"fmt"
	"log"
	"strings"
	"time"
)

// StartTimeout bounds one session start: creating or reusing the terminal,
// waiting for the agent to be ready and typing the prompt.
var StartTimeout = 2 * time.Minute

// StartWithin is how long a run routed to the Mac may stay "starting". The
// Mac starts it when the run reaches its replica; one that the Mac has not
// started by then (it is offline or asleep) fails, so the person sees it and
// can retry, instead of the request waiting for the Mac (FEN-332).
var StartWithin = 2 * time.Minute

// MissingImagesFailure: the request's images are not on the computer that
// runs it.
const MissingImagesFailure = "Its images did not reach the computer that runs it"

// MissingMessagesFailure: a run arrived by replication without its thread.
const MissingMessagesFailure = "Its messages did not reach the computer that runs it"

// ModelAgentFailure is shown on a thread that asks for a model of an agent
// that can't start here (FEN-743).
func ModelAgentFailure(agent, model, why string) string {
	return fmt.Sprintf("%s can't start (%s), and this thread asks for its model %s: retry once it can, or file it again without the model", agent, why, model)
}

// StartRun starts the agent session of a run that was just given out (state
// "starting") and records how it went: running, or failed for the person to
// retry. Its caller holds the run's start lock.
func StartRun(ctx context.Context, store board.Store, executor Executor, command string, p board.Project, request board.Request) (err error) {
	ctx, trace := withTrace(ctx)
	filed := time.Now()
	if len(request.Runs) > 0 {
		filed = request.Runs[len(request.Runs)-1].Started
		trace.last = filed
	}
	defer func() { trace.log(fmt.Sprintf("%s-%d", p.Key, request.Number), time.Since(filed), err) }()
	mark(ctx, "handoff")
	if len(request.Messages) == 0 {
		_, err := store.FailStart(p.ID, request.Number, request.Session, MissingMessagesFailure)
		return err
	}
	if !store.AttachmentsReady(request) {
		_, err := store.FailStart(p.ID, request.Number, request.Session, MissingImagesFailure)
		return err
	}
	if failure := readinessFailure(store.Home, request.Agent, request.RunLocation); failure != "" {
		if request.RunLocation == "local" {
			_, err := store.ReassignStart(p.ID, request.Number, request.Session, request.Agent, "cloud")
			return err
		}
		if request.Model != "" {
			// FEN-743: another agent can't run the model this thread asks
			// for; say so instead of quietly starting it on another model.
			_, err := store.FailStart(p.ID, request.Number, request.Session, ModelAgentFailure(request.Agent, request.Model, failure))
			return err
		}
		replacement := ""
		for _, agent := range p.Pool() {
			if agent != request.Agent && readinessFailure(store.Home, agent, "cloud") == "" {
				replacement = agent
				break
			}
		}
		if replacement == "" {
			_, err := store.FailStart(p.ID, request.Number, request.Session, failure)
			return err
		}
		request, err = store.ReassignStart(p.ID, request.Number, request.Session, replacement, "cloud")
		if err != nil {
			return err
		}
	}
	ref := fmt.Sprintf("%s-%d", p.Key, request.Number)
	cloud := request.RunLocation == "cloud" && store.Role != "local"
	if cloud {
		// build-exec names the request it builds for from this (FEN-771).
		_ = placement.SaveAssignment(store.Home, placement.Assignment{Session: request.Session, Ref: ref, At: time.Now()})
	}
	attempt, cancel := context.WithTimeout(ctx, StartTimeout)
	err = executor.Start(attempt, p, request, board.RunPrompts(p, request, command))
	cancel()
	if err != nil {
		log.Printf("thread execution: %s-%d did not start: %v", p.Key, request.Number, err)
		return startFailed(store, p.ID, request.Number, request.Session, err)
	}
	_, err = store.Reconcile(p.ID, request.Number, request.Session, "live")
	mark(ctx, "reconcile")
	if cloud {
		dispatchThread(ctx, store, request.Session, ref)
	}
	return err
}

// DispatchTimeout bounds sampling the worker computers after a run started.
var DispatchTimeout = 25 * time.Second

// dispatchThread records which worker computer a run's builds and tests
// prefer, chosen from every worker's state, platform and load (FEN-771). It
// runs after the session is up, so it never delays a start; without worker
// computers there is nothing to sample.
func dispatchThread(ctx context.Context, store board.Store, session, ref string) {
	device := store.Routing().Device
	if len(tailnet.Workers(store.Home)) == 0 && !tailnet.ThisMacWork(store.Home) {
		_ = placement.Append(store.Home, placement.Record{At: time.Now(), Kind: "thread", Session: session, Ref: ref, Destination: placement.Cloud, Reason: placement.ReasonThreadNoWorker})
		return
	}
	survey, cancel := context.WithTimeout(context.WithoutCancel(ctx), DispatchTimeout)
	defer cancel()
	record := placement.DispatchThread(survey, store.Home, device, session, ref, nil)
	if record.Destination != placement.Cloud {
		log.Printf("thread execution: %s builds on %s", ref, record.Destination)
	}
}

func startFailed(store board.Store, project string, number int, session string, err error) error {
	if errors.Is(err, ErrInputUnconfirmed) {
		_, err = store.FailInputWith(project, number, session, unsubmittedReason(err))
		return err
	}
	if errors.Is(err, r.ErrAgentExecutableMissing) {
		_, err = store.Reconcile(project, number, session, "not_started")
		return err
	}
	// The run stays Unknown (a lost receipt is never replayed), but the
	// request says why it did not start: the log of this process may be gone.
	_, err = store.FailWith(project, number, session, StartFailure(err))
	return err
}

// unsubmittedReason is why typed input was not confirmed, for the failure
// "queued, not submitted: <reason>": what follows the last ErrInputUnconfirmed
// in the error, on one line, credential-like text redacted, bounded like
// StartFailure. It is empty when the error gives no reason.
func unsubmittedReason(err error) string {
	if r.HerdrRefusalKind(err) == "finished" {
		return board.SessionFinishedFailure
	}
	text := err.Error()
	if i := strings.LastIndex(text, ErrInputUnconfirmed.Error()); i >= 0 {
		text = text[i+len(ErrInputUnconfirmed.Error()):]
	}
	reason := strings.TrimSpace(strings.TrimLeft(strings.Join(strings.Fields(audit.Redact(text, 4*StartFailureLimit)), " "), ": "))
	if runes := []rune(reason); len(runes) > StartFailureLimit {
		reason = string(runes[:StartFailureLimit]) + "…"
	}
	return reason
}

// StartFailureLimit bounds the start error shown on a request.
const StartFailureLimit = 300

// StartFailure is the failure shown on a request whose session could not
// start: the error on one line, credential-like text redacted, and at most
// StartFailureLimit characters.
func StartFailure(err error) string {
	const prefix = "The session could not start"
	if err == nil {
		return board.UnconfirmedFailure
	}
	reason := strings.Join(strings.Fields(audit.Redact(err.Error(), 4*StartFailureLimit)), " ")
	if reason == "" {
		return prefix
	}
	if runes := []rune(reason); len(runes) > StartFailureLimit {
		reason = string(runes[:StartFailureLimit]) + "…"
	}
	return prefix + ": " + reason
}

// CloudLauncher is board.Launcher on the cloud computer: the process that
// files a request (or a reply, or a retry) starts its agent's session itself.
func CloudLauncher(home, command string) func(board.Store, board.Project, board.Request) {
	return func(store board.Store, p board.Project, request board.Request) {
		executor := CloudExecutor{Runtime: r.NewLocalRuntime(home), Store: store}
		if err := StartRun(context.Background(), store, executor, command, p, request); err != nil && !errors.Is(err, board.ErrConflict) {
			log.Printf("thread execution: starting %s-%d: %v", p.Key, request.Number, err)
		}
	}
}

// pickUp handles a run in state "starting" that this computer runs. Normally
// the process that gave it out is starting it and holds its start lock, and
// this leaves it alone. With the lock free, that process ended first (or the
// run came from the cloud by replication, on the Mac): a session that is up
// is confirmed, otherwise this starts it.
func (s Scheduler) pickUp(ctx context.Context, project string, request board.Request, state string, control board.LocalControl) error {
	release, err := s.Store.TryStartLock(request.Session)
	if errors.Is(err, board.ErrStarting) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()
	if request, err = s.Store.Request(project, request.Number); err != nil || !request.Starting() || request.RunLocation != s.Store.Role {
		return err
	}
	if state == "live" {
		_, err = s.Store.Reconcile(project, request.Number, request.Session, "live")
		return err
	}
	if s.Store.Role == "local" {
		// The Mac starts what the cloud routed to it while it is the
		// cloud's connected peer, and leaves late runs to fail on the cloud.
		if !control.Primary || s.clock().Sub(request.Runs[len(request.Runs)-1].Started) >= StartWithin {
			return nil
		}
	}
	p, err := s.Store.Project(project)
	if err != nil {
		return err
	}
	if s.Store.Role != "local" {
		log.Printf("thread execution: %s-%d was given a run nobody started; starting it", p.Key, request.Number)
	}
	if err = StartRun(ctx, s.Store, s.Executor, s.Command, p, request); err != nil {
		return fmt.Errorf("starting %s-%d: %w", p.Key, request.Number, err)
	}
	return nil
}

func (s Scheduler) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}
